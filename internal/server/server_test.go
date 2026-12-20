package server

import (
	"bytes"
	"compress/gzip"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loganrf/semiotics/internal/build"
	"github.com/loganrf/semiotics/internal/config"
)

// makeBuild writes a build output with the given site files.
func makeBuild(t *testing.T, root, id string, files map[string]string, gz map[string]bool) *Live {
	t.Helper()
	dir := filepath.Join(root, id)
	m := &build.Manifest{BuildID: id, BuildKey: id, CSP: "default-src 'self'",
		Redirects: map[string]string{"/home/": "/", "/old-name/": "/notes/a/"},
		Files:     map[string]build.FileInfo{}}
	for p, body := range files {
		fp := filepath.Join(dir, build.SiteDir, filepath.FromSlash(strings.TrimPrefix(p, "/")))
		os.MkdirAll(filepath.Dir(fp), 0o755)
		if err := os.WriteFile(fp, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(body))
		fi := build.FileInfo{Hash: hex.EncodeToString(sum[:8]), Size: int64(len(body))}
		if gz[p] {
			cp := filepath.Join(dir, build.CompressedDir, filepath.FromSlash(strings.TrimPrefix(p, "/")))
			os.MkdirAll(filepath.Dir(cp), 0o755)
			var buf bytes.Buffer
			zw := gzip.NewWriter(&buf)
			zw.Write([]byte(body))
			zw.Close()
			os.WriteFile(cp+".gz", buf.Bytes(), 0o644)
			fi.Gzip = true
		}
		m.Files[p] = fi
	}
	data, _ := json.Marshal(m)
	os.WriteFile(filepath.Join(dir, build.ManifestFile), data, 0o644)
	return &Live{ID: id, Dir: dir, Manifest: m}
}

func newServer(t *testing.T) (*Server, string) {
	root := t.TempDir()
	st, err := build.NewStore(root, 3)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{
		Env:   &config.Env{WebhookSecret: "s3cret", AdminToken: "admintoken"},
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Store: st,
	}
	return s, root
}

func do(s *Server, method, target string, hdr map[string]string, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestNoLiveBuild(t *testing.T) {
	s, _ := newServer(t)
	w := do(s, "GET", "/", nil, "")
	if w.Code != 503 || w.Header().Get("Retry-After") != "10" {
		t.Fatalf("GET / without a build = %d %v", w.Code, w.Header())
	}
	if w := do(s, "GET", "/_semiotics/ready", nil, ""); w.Code != 503 {
		t.Fatalf("ready = %d", w.Code)
	}
	if w := do(s, "GET", "/_semiotics/health", nil, ""); w.Code != 200 || w.Body.String() != "ok\n" {
		t.Fatalf("health = %d %q", w.Code, w.Body.String())
	}
}

func TestContent(t *testing.T) {
	s, root := newServer(t)
	big := strings.Repeat("<p>note A</p>", 200)
	live := makeBuild(t, root, "b2", map[string]string{
		"/index.html":          "<h1>home</h1>",
		"/notes/a/index.html":  big,
		"/404.html":            "<h1>not found</h1>",
		"/img/x.svg":           "<svg/>",
		"/media/v.mp4":         "0123456789",
		"/feed.xml":            "<feed/>",
		"/_theme/app.1234.css": "body{}",
	}, map[string]bool{"/notes/a/index.html": true})
	s.SetLive(live)

	w := do(s, "GET", "/", nil, "")
	if w.Code != 200 || w.Body.String() != "<h1>home</h1>" {
		t.Fatalf("GET / = %d %q", w.Code, w.Body.String())
	}
	h := w.Header()
	for k, v := range map[string]string{
		"Content-Type":            "text/html; charset=utf-8",
		"Cache-Control":           "no-cache",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "strict-origin-when-cross-origin",
		"X-Frame-Options":         "SAMEORIGIN",
		"Content-Security-Policy": "default-src 'self'",
	} {
		if h.Get(k) != v {
			t.Errorf("GET / header %s = %q, want %q", k, h.Get(k), v)
		}
	}

	// URL-6
	w = do(s, "GET", "/notes/a?x=1", nil, "")
	if w.Code != 301 || w.Header().Get("Location") != "/notes/a/?x=1" {
		t.Fatalf("GET /notes/a = %d %q", w.Code, w.Header().Get("Location"))
	}
	// URL-7
	if w := do(s, "GET", "/home/", nil, ""); w.Code != 301 || w.Header().Get("Location") != "/" {
		t.Fatalf("GET /home/ = %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := do(s, "GET", "/old-name", nil, ""); w.Code != 301 || w.Header().Get("Location") != "/notes/a/" {
		t.Fatalf("GET /old-name = %d %q", w.Code, w.Header().Get("Location"))
	}
	// HTTP-4
	for _, p := range []string{"/notes/../index.html", "/a/%2e%2e/b", "/x%00"} {
		if w := do(s, "GET", p, nil, ""); w.Code != 400 {
			t.Errorf("GET %s = %d, want 400", p, w.Code)
		}
	}
	if w := do(s, "GET", "//notes//a/", nil, ""); w.Code != 301 || w.Header().Get("Location") != "/notes/a/" {
		t.Errorf("GET //notes//a/ = %d %q", w.Code, w.Header().Get("Location"))
	}
	// HTTP-3
	if w := do(s, "PUT", "/", nil, ""); w.Code != 405 {
		t.Errorf("PUT / = %d", w.Code)
	}
	if w := do(s, "POST", "/", nil, ""); w.Code != 405 {
		t.Errorf("POST / = %d", w.Code)
	}
	// HEAD
	if w := do(s, "HEAD", "/", nil, ""); w.Code != 200 || w.Body.Len() != 0 {
		t.Errorf("HEAD / = %d, body %d bytes", w.Code, w.Body.Len())
	}

	// HTTP-6: gzip copy
	w = do(s, "GET", "/notes/a/", map[string]string{"Accept-Encoding": "gzip, br"}, "")
	if w.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(w.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("gzip response headers = %v", w.Header())
	}
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(zr); string(b) != big {
		t.Fatalf("gzip body does not agree")
	}
	gzTag := w.Header().Get("ETag")
	w = do(s, "GET", "/notes/a/", nil, "")
	if w.Header().Get("Content-Encoding") != "" || w.Body.String() != big {
		t.Fatalf("response without Accept-Encoding is compressed")
	}
	if w.Header().Get("ETag") == gzTag {
		t.Fatalf("the ETag of the gzip copy and the file are the same")
	}

	// HTTP-7
	etag := w.Header().Get("ETag")
	if w := do(s, "GET", "/notes/a/", map[string]string{"If-None-Match": etag}, ""); w.Code != 304 {
		t.Fatalf("conditional GET = %d", w.Code)
	}

	// HTTP-5
	w = do(s, "GET", "/media/v.mp4", map[string]string{"Range": "bytes=2-4"}, "")
	if w.Code != 206 || w.Body.String() != "234" || w.Header().Get("Content-Type") != "video/mp4" {
		t.Fatalf("range = %d %q %q", w.Code, w.Body.String(), w.Header().Get("Content-Type"))
	}
	if w.Header().Get("Cache-Control") != "public, max-age=3600" {
		t.Fatalf("attachment Cache-Control = %q", w.Header().Get("Cache-Control"))
	}

	// HTTP-9
	w = do(s, "GET", "/img/x.svg", nil, "")
	csps := w.Header().Values("Content-Security-Policy")
	if len(csps) != 2 || csps[1] != "script-src 'none'" {
		t.Fatalf("SVG CSP = %v", csps)
	}

	// Theme files
	w = do(s, "GET", "/_theme/app.1234.css", nil, "")
	if w.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		!strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("theme headers = %v", w.Header())
	}
	if w := do(s, "GET", "/feed.xml", nil, ""); !strings.HasPrefix(w.Header().Get("Content-Type"), "application/atom+xml") {
		t.Fatalf("feed Content-Type = %q", w.Header().Get("Content-Type"))
	}

	// 404 page
	w = do(s, "GET", "/nothing/", nil, "")
	if w.Code != 404 || w.Body.String() != "<h1>not found</h1>" {
		t.Fatalf("404 = %d %q", w.Code, w.Body.String())
	}
	// BLD-2: the manifest is never served.
	if w := do(s, "GET", "/manifest.json", nil, ""); w.Code != 404 {
		t.Fatalf("GET /manifest.json = %d", w.Code)
	}
	if w := do(s, "GET", "/../manifest.json", nil, ""); w.Code != 400 {
		t.Fatalf("GET /../manifest.json = %d", w.Code)
	}

	// BLD-6: a theme file of the previous build.
	makeBuild(t, root, "b1", map[string]string{"/_theme/app.0000.css": "old{}"}, nil)
	if w := do(s, "GET", "/_theme/app.0000.css", nil, ""); w.Code != 200 || w.Body.String() != "old{}" {
		t.Fatalf("old theme file = %d %q", w.Code, w.Body.String())
	}

	// SEMIOTICS_CSP=off
	s.Env.CSP, s.Env.CSPSet = "off", true
	if w := do(s, "GET", "/", nil, ""); w.Header().Get("Content-Security-Policy") != "" {
		t.Fatalf("CSP with off = %q", w.Header().Get("Content-Security-Policy"))
	}
}

func sign(body, secret string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(body))
	return hex.EncodeToString(m.Sum(nil))
}

func TestWebhook(t *testing.T) {
	s, _ := newServer(t)
	var got []string
	s.Trigger = func(src string) { got = append(got, src) }
	s.Branch = func() string { return "main" }
	body := `{"ref":"refs/heads/main"}`
	cases := []struct {
		name string
		hdr  map[string]string
		body string
		code int
	}{
		{"github", map[string]string{"X-Hub-Signature-256": "sha256=" + sign(body, "s3cret")}, body, 202},
		{"bitbucket", map[string]string{"X-Hub-Signature": "sha256=" + sign(body, "s3cret")}, body, 202},
		{"gitea", map[string]string{"X-Gitea-Signature": sign(body, "s3cret")}, body, 202},
		{"forgejo", map[string]string{"X-Forgejo-Signature": sign(body, "s3cret")}, body, 202},
		{"gitlab", map[string]string{"X-Gitlab-Token": "s3cret"}, body, 202},
		{"bearer", map[string]string{"Authorization": "Bearer s3cret"}, "", 202},
		{"bad hmac", map[string]string{"X-Hub-Signature-256": "sha256=" + sign(body, "other")}, body, 401},
		{"bad token", map[string]string{"X-Gitlab-Token": "nope"}, body, 401},
		{"no auth", nil, body, 401},
		{"other branch", map[string]string{"Authorization": "Bearer s3cret"}, `{"ref":"refs/heads/dev"}`, 200},
		{"tag", map[string]string{"Authorization": "Bearer s3cret"}, `{"ref":"refs/tags/v1"}`, 200},
	}
	for _, c := range cases {
		w := do(s, "POST", "/_semiotics/webhook", c.hdr, c.body)
		if w.Code != c.code {
			t.Errorf("%s: status %d, want %d (%s)", c.name, w.Code, c.code, w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control = %q", c.name, w.Header().Get("Cache-Control"))
		}
	}
	if len(got) != 6 {
		t.Fatalf("triggers = %d, want 6", len(got))
	}
	if w := do(s, "GET", "/_semiotics/webhook", nil, ""); w.Code != 405 {
		t.Errorf("GET webhook = %d", w.Code)
	}
	big := strings.Repeat("x", MaxWebhookBody+1)
	if w := do(s, "POST", "/_semiotics/webhook", map[string]string{"Authorization": "Bearer s3cret"}, big); w.Code != 413 {
		t.Errorf("large body = %d", w.Code)
	}
	// HOOK-7: 12 requests reached the limiter (the GET got 405 first).
	// The limit is 30 in each minute, so 2 of the next 20 get 429.
	n429 := 0
	for i := 0; i < 20; i++ {
		if w := do(s, "POST", "/_semiotics/webhook", map[string]string{"Authorization": "Bearer s3cret"}, ""); w.Code == 429 {
			n429++
		}
	}
	if n429 != 2 {
		t.Errorf("429 responses = %d, want 2", n429)
	}
	// HOOK-1
	s.Env.WebhookSecret = ""
	if w := do(s, "POST", "/_semiotics/webhook", map[string]string{"Authorization": "Bearer s3cret"}, ""); w.Code != 404 {
		t.Errorf("webhook off = %d", w.Code)
	}
}

func TestStatus(t *testing.T) {
	s, _ := newServer(t)
	s.Status = func() any { return map[string]string{"state": "idle"} }
	if w := do(s, "GET", "/_semiotics/status", nil, ""); w.Code != 401 {
		t.Errorf("no token = %d", w.Code)
	}
	if w := do(s, "GET", "/_semiotics/status", map[string]string{"Authorization": "Bearer wrong"}, ""); w.Code != 401 {
		t.Errorf("wrong token = %d", w.Code)
	}
	w := do(s, "GET", "/_semiotics/status", map[string]string{"Authorization": "Bearer admintoken"}, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"idle"`) {
		t.Errorf("status = %d %q", w.Code, w.Body.String())
	}
	s.Env.AdminToken = ""
	if w := do(s, "GET", "/_semiotics/status", map[string]string{"Authorization": "Bearer admintoken"}, ""); w.Code != 404 {
		t.Errorf("status off = %d", w.Code)
	}
}

func TestClientAddr(t *testing.T) {
	s, _ := newServer(t)
	s.Env.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.1.2.3:5000"
	r.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.7")
	if got := s.clientAddr(r); got != "203.0.113.9" {
		t.Errorf("trusted proxy: client = %q", got)
	}
	r.RemoteAddr = "198.51.100.1:5000"
	if got := s.clientAddr(r); got != "198.51.100.1" {
		t.Errorf("untrusted peer: client = %q", got)
	}
}

func TestChooseEncoding(t *testing.T) {
	both := build.FileInfo{Gzip: true, Br: true}
	for accept, want := range map[string]string{
		"gzip, deflate, br": "br",
		"gzip":              "gzip",
		"br;q=0, gzip":      "gzip",
		"identity":          "",
		"":                  "",
	} {
		if got := chooseEncoding(accept, both); got != want {
			t.Errorf("chooseEncoding(%q) = %q, want %q", accept, got, want)
		}
	}
	_ = http.StatusOK
}

func TestHSTS(t *testing.T) {
	for _, tc := range []struct {
		mode string
		tls  bool
		want bool
	}{{"acme", true, true}, {"acme", false, false}, {"off", true, false}} {
		s := &Server{Env: &config.Env{TLSMode: tc.mode}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
		req := httptest.NewRequest("GET", "/_semiotics/health", nil)
		if tc.tls {
			req.TLS = &tls.ConnectionState{}
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		got := rec.Header().Get("Strict-Transport-Security") == "max-age=31536000"
		if got != tc.want {
			t.Errorf("mode %s, TLS %v: HSTS %v", tc.mode, tc.tls, got)
		}
	}
}
