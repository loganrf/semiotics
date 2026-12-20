// Package certs gets and renews the TLS certificate of the site from an ACME
// server, for TLS mode acme (spec section 15.1).
package certs

import (
	"crypto/tls"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"

	"github.com/loganrf/semiotics/internal/config"
)

// Backoff is the time between two certificate requests after a failure. It
// doubles after each failure, to the maximum MaxBackoff. (Reason: each
// visitor starts a request. The ACME server limits failed requests.)
var (
	Backoff    = time.Minute
	MaxBackoff = time.Hour
)

// Manager gets the certificate for the domain of the site.
type Manager struct {
	domain string
	log    *slog.Logger
	m      *autocert.Manager

	mu       sync.Mutex
	next     time.Time // no request before this time
	delay    time.Duration
	lastErr  error
	notAfter time.Time
	logged   time.Time // NotAfter of the last certificate in the log
}

// Status is the TLS part of /_semiotics/status.
type Status struct {
	Mode      string     `json:"mode"`
	Domain    string     `json:"domain"`
	NotAfter  *time.Time `json:"not_after,omitempty"`
	LastError string     `json:"last_error,omitempty"`
}

// New makes a manager. It keeps the account key and the certificates in
// <data>/acme (section 5.2).
func New(env *config.Env, log *slog.Logger) (*Manager, error) {
	dir := filepath.Join(env.DataDir, "acme")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	domain := strings.ToLower(env.Domain)
	am := &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		Cache:      autocert.DirCache(dir),
		HostPolicy: autocert.HostWhitelist(domain),
		Email:      env.ACMEEmail,
		Client:     &acme.Client{DirectoryURL: env.ACMEDirectory, UserAgent: "semiotics"},
	}
	return &Manager{domain: domain, log: log.With("component", "tls"), m: am}, nil
}

// TLSConfig returns the configuration for the HTTPS listener. It answers
// tls-alpn-01 challenges.
func (c *Manager) TLSConfig() *tls.Config {
	cfg := c.m.TLSConfig()
	cfg.GetCertificate = c.GetCertificate
	cfg.MinVersion = tls.VersionTLS12
	return cfg
}

// GetCertificate gives the certificate for a TLS handshake. After a failed
// request, it does not send a new request before the backoff time.
func (c *Manager) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	// A challenge from the ACME server.
	if len(hello.SupportedProtos) == 1 && hello.SupportedProtos[0] == acme.ALPNProto {
		return c.m.GetCertificate(hello)
	}
	name := strings.ToLower(strings.TrimSuffix(hello.ServerName, "."))
	if name != c.domain {
		// Only the domain of the site has a certificate. This also stops
		// requests for other names.
		return nil, fmt.Errorf("no certificate for the server name %q", hello.ServerName)
	}
	c.mu.Lock()
	if time.Now().Before(c.next) {
		err := c.lastErr
		c.mu.Unlock()
		return nil, fmt.Errorf("no certificate: the last request failed: %w", err)
	}
	c.mu.Unlock()

	// Give autocert the normalized name: its host list does not accept a
	// final "." or capital letters.
	norm := *hello
	norm.ServerName = name
	cert, err := c.m.GetCertificate(&norm)

	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		if c.delay == 0 {
			c.delay = Backoff
		} else if c.delay *= 2; c.delay > MaxBackoff {
			c.delay = MaxBackoff
		}
		c.next = time.Now().Add(c.delay)
		c.lastErr = err
		c.log.Error("cannot get the TLS certificate", "domain", c.domain, "err", err,
			"next_try_in", c.delay.String())
		return nil, err
	}
	c.delay, c.next, c.lastErr = 0, time.Time{}, nil
	if cert.Leaf != nil {
		c.notAfter = cert.Leaf.NotAfter
		if !c.notAfter.Equal(c.logged) {
			c.logged = c.notAfter
			c.log.Info("TLS certificate ready", "domain", c.domain, "not_after", c.notAfter.UTC().Format(time.RFC3339))
		}
	}
	return cert, nil
}

// Prepare gets the certificate at the start, so that the first visitor does
// not wait. It uses a ClientHello of a current browser, so that the
// certificate has an ECDSA key.
func (c *Manager) Prepare() {
	c.GetCertificate(&tls.ClientHelloInfo{
		ServerName:       c.domain,
		CipherSuites:     []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256},
		SupportedCurves:  []tls.CurveID{tls.X25519, tls.CurveP256},
		SignatureSchemes: []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256},
		SupportedProtos:  []string{"h2", "http/1.1"},
	})
}

// Status returns the state of the certificate.
func (c *Manager) Status() *Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := &Status{Mode: "acme", Domain: c.domain}
	if !c.notAfter.IsZero() {
		t := c.notAfter.UTC()
		s.NotAfter = &t
	}
	if c.lastErr != nil {
		s.LastError = c.lastErr.Error()
	}
	return s
}

// HTTPHandler is the handler for the HTTP port in TLS mode acme. It answers
// http-01 challenges and the health and ready endpoints. All other requests
// get a 308 redirect to the HTTPS URL. The redirect uses the domain of the
// site, not the Host header (HTTP-2).
func (c *Manager) HTTPHandler(site http.Handler) http.Handler {
	base := "https://" + c.domain
	redirect := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/_semiotics/health", "/_semiotics/ready":
			// The container health check uses HTTP (OPS-5).
			site.ServeHTTP(w, r)
			return
		}
		target := base + r.URL.EscapedPath()
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		h := w.Header()
		h.Set("Location", target)
		h.Set("Cache-Control", "no-cache")
		h.Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusPermanentRedirect)
		if r.Method != http.MethodHead {
			fmt.Fprintf(w, "<!doctype html><title>Moved</title><p><a href=\"%s\">%s</a></p>\n",
				htmlEscape(target), htmlEscape(target))
		}
	})
	return c.m.HTTPHandler(redirect)
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;", "'", "&#39;").Replace(s)
}
