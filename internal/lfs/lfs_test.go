package lfs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func ptr(data []byte) Pointer {
	s := sha256.Sum256(data)
	return Pointer{OID: hex.EncodeToString(s[:]), Size: int64(len(data))}
}

func TestParsePointer(t *testing.T) {
	oid := strings.Repeat("ab", 32)
	good := "version https://git-lfs.github.com/spec/v1\noid sha256:" + oid + "\nsize 12345\n"
	p, ok := ParsePointer([]byte(good))
	if !ok || p.OID != oid || p.Size != 12345 {
		t.Fatalf("got %v %v", p, ok)
	}
	for _, bad := range []string{
		"version https://git-lfs.github.com/spec/v1\noid sha256:" + oid + "\n",
		"version https://git-lfs.github.com/spec/v1\noid sha256:xyz\nsize 1\n",
		"version https://git-lfs.github.com/spec/v1\noid md5:" + oid + "\nsize 1\n",
		"version https://git-lfs.github.com/spec/v1\noid sha256:" + oid + "\nsize -1\n",
		"hello",
	} {
		if _, ok := ParsePointer([]byte(bad)); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestStorePut(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	data := []byte("object")
	p := ptr(data)
	if _, err := s.Put(p, strings.NewReader("other!")); err != ErrMismatch {
		t.Fatalf("mismatch: %v", err)
	}
	if _, ok := s.Lookup(p); ok {
		t.Fatal("the store keeps a bad object")
	}
	if _, err := s.Put(p, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Lookup(p); !ok {
		t.Fatal("no object")
	}
	if n, _ := s.Prune(map[string]bool{}); n != 1 {
		t.Fatalf("prune: %d", n)
	}
}

// TestHTTPSource checks LFS-5, LFS-6, LFS-7, and LFS-10 with a batch
// server and a download server on a second host.
func TestHTTPSource(t *testing.T) {
	objects := map[string][]byte{}
	add := func(s string) Pointer {
		p := ptr([]byte(s))
		objects[p.OID] = []byte(s)
		return p
	}
	good := add("good object")
	corrupt := ptr([]byte("expected"))
	objects[corrupt.OID] = []byte("different")
	missing := ptr([]byte("never pushed"))
	insecure := add("insecure")

	var mu sync.Mutex
	var dlAuth []string
	dl := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		dlAuth = append(dlAuth, r.Header.Get("Authorization")+"|"+r.Header.Get("X-Action"))
		mu.Unlock()
		oid := strings.TrimPrefix(r.URL.Path, "/obj/")
		data, ok := objects[oid]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(data)
	}))
	defer dl.Close()

	status := http.StatusOK
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repo.git/info/lfs/objects/batch" || r.Method != "POST" {
			http.NotFound(w, r)
			return
		}
		if u, p, ok := r.BasicAuth(); !ok || u != "git" || p != "secret-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		var req batchRequest
		json.NewDecoder(r.Body).Decode(&req)
		var objs []map[string]any
		for _, o := range req.Objects {
			e := map[string]any{"oid": o.OID, "size": o.Size}
			switch {
			case o.OID == missing.OID:
				e["error"] = map[string]any{"code": 404, "message": "not found"}
			case o.OID == insecure.OID:
				e["actions"] = map[string]any{"download": map[string]any{"href": "http://example.invalid/x"}}
			default:
				e["actions"] = map[string]any{"download": map[string]any{
					"href": dl.URL + "/obj/" + o.OID, "header": map[string]string{"X-Action": "a"}}}
			}
			objs = append(objs, e)
		}
		w.Header().Set("Content-Type", mediaType)
		json.NewEncoder(w).Encode(map[string]any{"transfer": "basic", "objects": objs})
	}))
	defer api.Close()

	// One client that trusts both test servers.
	client := api.Client()
	client.Transport.(*http.Transport).TLSClientConfig.RootCAs.AddCert(dl.Certificate())

	src := &HTTPSource{Endpoint: BasicEndpoint(DefaultEndpoint(api.URL+"/repo"), "git", "secret-token"), Client: client}
	f := &Fetcher{Store: &Store{Dir: t.TempDir()}, Source: src}
	res, err := f.Get(context.Background(), []Pointer{good, corrupt, missing, insecure})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.Paths[good.OID]; !ok || res.Downloaded != 1 {
		t.Errorf("good object: %+v", res)
	}
	for _, p := range []Pointer{corrupt, missing, insecure} {
		if res.Problems[p.OID] == "" {
			t.Errorf("no problem for %s: %+v", p.OID[:8], res)
		}
	}
	for _, a := range dlAuth {
		if strings.HasPrefix(a, "Basic") || a != "|a" {
			t.Errorf("download server got %q: only the action headers are permitted (LFS-5)", a)
		}
	}

	status = http.StatusServiceUnavailable
	f = &Fetcher{Store: &Store{Dir: t.TempDir()}, Source: src}
	if _, err := f.Get(context.Background(), []Pointer{good}); err == nil {
		t.Error("a 503 is not an error (LFS-10)")
	}
	status = http.StatusOK
	src.Endpoint = BasicEndpoint(DefaultEndpoint(api.URL+"/repo"), "git", "wrong")
	if _, err := f.Get(context.Background(), []Pointer{good}); err == nil || !strings.Contains(err.Error(), "authentication") {
		t.Errorf("wrong token: %v", err)
	}
	src.Endpoint = BasicEndpoint("http://"+strings.TrimPrefix(api.URL, "https://")+"/repo.git/info/lfs", "git", "secret-token")
	if _, err := f.Get(context.Background(), []Pointer{good}); err == nil {
		t.Error("an http LFS server is accepted (LFS-6)")
	}
}

func TestDefaultEndpoint(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/o/r.git":  "https://github.com/o/r.git/info/lfs",
		"https://github.com/o/r":      "https://github.com/o/r.git/info/lfs",
		"https://github.com/o/r.git/": "https://github.com/o/r.git/info/lfs",
	} {
		if got := DefaultEndpoint(in); got != want {
			t.Errorf("%s: got %s", in, got)
		}
	}
}
