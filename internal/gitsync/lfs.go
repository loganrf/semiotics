package gitsync

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing/transport"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"golang.org/x/crypto/ssh"

	"github.com/loganrf/semiotics/internal/lfs"
)

// LFSSource returns the source of the Git LFS objects of the repository
// (section 7.5). override is SEMIOTICS_LFS_URL, or empty.
func LFSSource(o Options, override string) (lfs.Source, error) {
	switch {
	case strings.HasPrefix(o.URL, "file://"):
		return lfs.LocalSourceFor(strings.TrimPrefix(o.URL, "file://")), nil
	case isSSH(o.URL):
		return &lfs.HTTPSource{Endpoint: func(ctx context.Context) (lfs.Endpoint, error) {
			ep, err := sshAuthenticate(ctx, o)
			if err != nil {
				return lfs.Endpoint{}, err
			}
			if override != "" {
				ep.URL = override
			}
			return ep, nil
		}}, nil
	case strings.HasPrefix(o.URL, "https://"):
		u := override
		if u == "" {
			u = lfs.DefaultEndpoint(o.URL)
		}
		return &lfs.HTTPSource{Endpoint: lfs.BasicEndpoint(u, o.Username, o.Token)}, nil
	default:
		return nil, fmt.Errorf("Git LFS needs an https, SSH, or file repository URL")
	}
}

// sshAuthenticate runs git-lfs-authenticate on the Git host (LFS-4). It uses
// the same key and the same host key check as the sync (SYNC-4).
func sshAuthenticate(ctx context.Context, o Options) (lfs.Endpoint, error) {
	auth, err := o.auth()
	if err != nil {
		return lfs.Endpoint{}, err
	}
	pk, ok := auth.(*gitssh.PublicKeys)
	if !ok {
		return lfs.Endpoint{}, fmt.Errorf("no SSH key")
	}
	ep, err := transport.NewEndpoint(o.URL)
	if err != nil {
		return lfs.Endpoint{}, err
	}
	if strings.ContainsAny(ep.Path, "'\n\x00") {
		return lfs.Endpoint{}, fmt.Errorf("the repository path has characters that are not permitted")
	}
	cfg, err := pk.ClientConfig()
	if err != nil {
		return lfs.Endpoint{}, err
	}
	cfg.Timeout = 30 * time.Second
	port := ep.Port
	if port == 0 {
		port = 22
	}
	addr := net.JoinHostPort(ep.Host, fmt.Sprint(port))
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return lfs.Endpoint{}, explain("LFS authentication", err)
	}
	sc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		conn.Close()
		return lfs.Endpoint{}, fmt.Errorf("LFS authentication: %w", err)
	}
	client := ssh.NewClient(sc, chans, reqs)
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { client.Close() })
	defer stop()
	sess, err := client.NewSession()
	if err != nil {
		return lfs.Endpoint{}, fmt.Errorf("LFS authentication: %w", err)
	}
	defer sess.Close()
	out, err := sess.Output("git-lfs-authenticate '" + ep.Path + "' download")
	if err != nil {
		return lfs.Endpoint{}, fmt.Errorf("LFS authentication: git-lfs-authenticate failed on the Git host: %w", err)
	}
	var r struct {
		Href   string            `json:"href"`
		Header map[string]string `json:"header"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return lfs.Endpoint{}, fmt.Errorf("LFS authentication: the response is not valid JSON")
	}
	res := lfs.Endpoint{URL: strings.TrimSuffix(r.Href, "/"), Header: http.Header{}}
	for k, v := range r.Header {
		res.Header.Set(k, v)
	}
	if res.URL == "" {
		res.URL = lfs.DefaultEndpoint("https://" + ep.Host + "/" + strings.TrimPrefix(ep.Path, "/"))
	}
	return res, nil
}
