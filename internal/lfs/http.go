package lfs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// batchSize is the number of objects in one batch request.
const batchSize = 100

// downloadWorkers is the number of downloads that run at the same time.
const downloadWorkers = 4

const mediaType = "application/vnd.git-lfs+json"

// Endpoint is an LFS server URL and the headers for the batch API.
type Endpoint struct {
	URL    string // for example https://host/owner/repo.git/info/lfs
	Header http.Header
}

// HTTPSource gets objects with the batch API.
type HTTPSource struct {
	// Endpoint returns the LFS server and its credentials. For SSH, it runs
	// git-lfs-authenticate (LFS-4).
	Endpoint func(ctx context.Context) (Endpoint, error)
	// Client is the HTTP client. Nil: a client with a timeout.
	Client *http.Client
}

// DefaultEndpoint returns the LFS server URL for an https repository URL,
// with the rule of the Git LFS specification (LFS-3).
func DefaultEndpoint(repoURL string) string {
	u := strings.TrimSuffix(repoURL, "/")
	if strings.HasSuffix(u, ".git") {
		return u + "/info/lfs"
	}
	return u + ".git/info/lfs"
}

// BasicEndpoint returns an Endpoint function with HTTP basic authentication.
// No token: no authentication.
func BasicEndpoint(lfsURL, username, token string) func(context.Context) (Endpoint, error) {
	return func(context.Context) (Endpoint, error) {
		h := http.Header{}
		if token != "" {
			req, _ := http.NewRequest("GET", "https://x/", nil)
			req.SetBasicAuth(username, token)
			h.Set("Authorization", req.Header.Get("Authorization"))
		}
		return Endpoint{URL: lfsURL, Header: h}, nil
	}
}

type batchRequest struct {
	Operation string        `json:"operation"`
	Transfers []string      `json:"transfers"`
	Objects   []batchObject `json:"objects"`
	HashAlgo  string        `json:"hash_algo"`
}

type batchObject struct {
	OID  string `json:"oid"`
	Size int64  `json:"size"`
}

type batchResponse struct {
	Transfer string `json:"transfer"`
	Objects  []struct {
		OID     string `json:"oid"`
		Size    int64  `json:"size"`
		Actions struct {
			Download *struct {
				Href   string            `json:"href"`
				Header map[string]string `json:"header"`
			} `json:"download"`
		} `json:"actions"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	} `json:"objects"`
	Message string `json:"message"`
}

func (s *HTTPSource) client() *http.Client {
	c := s.Client
	if c == nil {
		c = &http.Client{Timeout: 10 * time.Minute}
	}
	// LFS-6: refuse a redirect to a URL that is not https. Go removes the
	// Authorization header on a redirect to a different host (LFS-5).
	cc := *c
	cc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return fmt.Errorf("redirect to a URL that is not https (LFS-6)")
		}
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	}
	return &cc
}

// Download gets the objects.
func (s *HTTPSource) Download(ctx context.Context, ptrs []Pointer, put func(Pointer, io.Reader) error) (map[string]string, error) {
	ep, err := s.Endpoint(ctx)
	if err != nil {
		return nil, err
	}
	if err := httpsOnly(ep.URL); err != nil {
		return nil, fmt.Errorf("LFS server: %w", err)
	}
	c := s.client()
	problems := map[string]string{}
	type job struct {
		p      Pointer
		href   string
		header map[string]string
	}
	var jobs []job
	for start := 0; start < len(ptrs); start += batchSize {
		part := ptrs[start:min(start+batchSize, len(ptrs))]
		resp, err := s.batch(ctx, c, ep, part)
		if err != nil {
			return nil, err
		}
		byOID := map[string]Pointer{}
		for _, p := range part {
			byOID[p.OID] = p
		}
		for _, o := range resp.Objects {
			p, ok := byOID[o.OID]
			if !ok {
				continue
			}
			delete(byOID, o.OID)
			switch {
			case o.Error != nil && (o.Error.Code == 404 || o.Error.Code == 410):
				problems[p.OID] = "the LFS object does not exist on the LFS server"
			case o.Error != nil:
				return nil, fmt.Errorf("LFS server: object %s: %d %s", short(p.OID), o.Error.Code, o.Error.Message)
			case o.Actions.Download == nil:
				problems[p.OID] = "the LFS server gave no download URL for the object"
			case httpsOnly(o.Actions.Download.Href) != nil:
				problems[p.OID] = "the LFS server gave a download URL that is not https (LFS-6)"
			default:
				jobs = append(jobs, job{p: p, href: o.Actions.Download.Href, header: o.Actions.Download.Header})
			}
		}
		for oid := range byOID {
			problems[oid] = "the LFS server did not return the object"
		}
	}

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
		next     = make(chan job)
	)
	for w := 0; w < min(downloadWorkers, len(jobs)); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range next {
				msg, err := s.get(ctx, c, j.p, j.href, j.header, put)
				mu.Lock()
				if err != nil && firstErr == nil {
					firstErr = err
				}
				if msg != "" {
					problems[j.p.OID] = msg
				}
				mu.Unlock()
			}
		}()
	}
	for _, j := range jobs {
		mu.Lock()
		stop := firstErr != nil
		mu.Unlock()
		if stop || ctx.Err() != nil {
			break
		}
		next <- j
	}
	close(next)
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return problems, nil
}

func (s *HTTPSource) batch(ctx context.Context, c *http.Client, ep Endpoint, part []Pointer) (*batchResponse, error) {
	br := batchRequest{Operation: "download", Transfers: []string{"basic"}, HashAlgo: "sha256"}
	for _, p := range part {
		br.Objects = append(br.Objects, batchObject{OID: p.OID, Size: p.Size})
	}
	body, _ := json.Marshal(br)
	req, err := http.NewRequestWithContext(ctx, "POST", ep.URL+"/objects/batch", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, vs := range ep.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	req.Header.Set("Accept", mediaType)
	req.Header.Set("Content-Type", mediaType)
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("LFS server: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, fmt.Errorf("LFS server: %w", err)
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("LFS server: authentication failed (status %d): check the SSH key or the token", resp.StatusCode)
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("LFS server: %s not found (status 404): set SEMIOTICS_LFS_URL", ep.URL)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("LFS server: status %d", resp.StatusCode)
	}
	var out batchResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("LFS server: the batch response is not valid JSON: %w", err)
	}
	if out.Transfer != "" && out.Transfer != "basic" {
		return nil, fmt.Errorf("LFS server: transfer %q is not supported", out.Transfer)
	}
	return &out, nil
}

// get downloads one object. It sends only the headers of the action, never
// the repository credentials (LFS-5).
func (s *HTTPSource) get(ctx context.Context, c *http.Client, p Pointer, href string, header map[string]string, put func(Pointer, io.Reader) error) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", href, nil)
	if err != nil {
		return "the download URL is not valid", nil
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("LFS download of %s: %w", short(p.OID), err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return "the LFS object does not exist on the LFS server", nil
	case resp.StatusCode != http.StatusOK:
		return "", fmt.Errorf("LFS download of %s: status %d", short(p.OID), resp.StatusCode)
	}
	if err := put(p, resp.Body); err != nil {
		if errors.Is(err, ErrMismatch) {
			return err.Error(), nil
		}
		return "", fmt.Errorf("LFS download of %s: %w", short(p.OID), err)
	}
	return "", nil
}

func httpsOnly(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%q is not a valid URL", raw)
	}
	if u.Scheme != "https" {
		return fmt.Errorf("the URL must use https (LFS-6)")
	}
	return nil
}

func short(oid string) string {
	if len(oid) > 12 {
		return oid[:12]
	}
	return oid
}
