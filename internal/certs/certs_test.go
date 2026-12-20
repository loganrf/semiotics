package certs

import (
	"crypto/tls"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loganrf/semiotics/internal/config"
)

func newManager(t *testing.T, directory string) *Manager {
	t.Helper()
	env := &config.Env{Domain: "Notes.Example.com", DataDir: t.TempDir(), ACMEEmail: "owner@example.com",
		ACMEDirectory: directory}
	m, err := New(env, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestHTTPHandler(t *testing.T) {
	m := newManager(t, "https://ca.invalid/directory")
	site := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "site "+r.URL.Path)
	})
	h := m.HTTPHandler(site)
	do := func(method, target, host string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := do("GET", "/projects/my%20note/?q=a%26b", "evil.example")
	if rec.Code != http.StatusPermanentRedirect {
		t.Fatalf("status = %d", rec.Code)
	}
	// HTTP-2: the redirect uses the domain of the site, not the Host header.
	if loc := rec.Header().Get("Location"); loc != "https://notes.example.com/projects/my%20note/?q=a%26b" {
		t.Errorf("Location = %q", loc)
	}
	if rec := do("POST", "/_semiotics/webhook", "notes.example.com"); rec.Code != http.StatusPermanentRedirect {
		t.Errorf("webhook over HTTP: status = %d", rec.Code)
	}
	if rec := do("HEAD", "/", "notes.example.com"); rec.Code != http.StatusPermanentRedirect || rec.Body.Len() != 0 {
		t.Errorf("HEAD: %d %q", rec.Code, rec.Body.String())
	}
	for _, p := range []string{"/_semiotics/health", "/_semiotics/ready"} {
		if rec := do("GET", p, "127.0.0.1:8080"); rec.Code != 200 || rec.Body.String() != "site "+p {
			t.Errorf("%s: %d %q", p, rec.Code, rec.Body.String())
		}
	}
	// A challenge for an unknown token: autocert answers, not the redirect.
	if rec := do("GET", "/.well-known/acme-challenge/token", "notes.example.com"); rec.Code != http.StatusNotFound {
		t.Errorf("challenge: status = %d", rec.Code)
	}
	if rec := do("GET", "/.well-known/acme-challenge/token", "other.example.com"); rec.Code != http.StatusForbidden {
		t.Errorf("challenge for a different host: status = %d", rec.Code)
	}
}

func TestBackoff(t *testing.T) {
	var calls atomic.Int32
	ca := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		// A 4xx answer: the ACME client does not retry it.
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"type":"urn:ietf:params:acme:error:unauthorized","detail":"refused"}`)
	}))
	defer ca.Close()
	m := newManager(t, ca.URL+"/directory")
	m.m.Client.HTTPClient = ca.Client()
	defer func(b time.Duration) { Backoff = b }(Backoff)
	Backoff = time.Hour

	if _, err := m.GetCertificate(&tls.ClientHelloInfo{ServerName: "other.example.com"}); err == nil ||
		!strings.Contains(err.Error(), "no certificate for the server name") {
		t.Errorf("other name: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatal("a request for another name went to the ACME server")
	}
	hello := &tls.ClientHelloInfo{ServerName: "notes.example.com."}
	if _, err := m.GetCertificate(hello); err == nil {
		t.Fatal("no error from a CA that refuses")
	}
	n := calls.Load()
	if n == 0 {
		t.Fatal("no request to the ACME server")
	}
	_, err := m.GetCertificate(hello)
	if err == nil || !strings.Contains(err.Error(), "the last request failed") {
		t.Errorf("second try: %v", err)
	}
	if calls.Load() != n {
		t.Error("a new request during the backoff time")
	}
	st := m.Status()
	if st.Mode != "acme" || st.Domain != "notes.example.com" || st.LastError == "" || st.NotAfter != nil {
		t.Errorf("status = %+v", st)
	}
	// After the backoff time, a new request. (autocert itself keeps a failed
	// request for 1 minute for each key type. This hello asks for an ECDSA
	// key, the first hello asked for an RSA key.)
	m.mu.Lock()
	m.next = time.Now().Add(-time.Second)
	m.mu.Unlock()
	m.GetCertificate(&tls.ClientHelloInfo{
		ServerName:       "notes.example.com",
		CipherSuites:     []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256},
		SupportedCurves:  []tls.CurveID{tls.CurveP256},
		SignatureSchemes: []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256},
	})
	if calls.Load() == n {
		t.Error("no new request after the backoff time")
	}
	m.mu.Lock()
	if m.delay != 2*time.Hour && m.delay != MaxBackoff {
		t.Errorf("delay = %s, want it doubled", m.delay)
	}
	m.mu.Unlock()
}
