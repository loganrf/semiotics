// Package server serves the live build output and the system endpoints
// (spec sections 8.3, 11.2, and 15).
package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/loganrf/semiotics/internal/build"
	"github.com/loganrf/semiotics/internal/config"
)

// Live is a build output that the server can serve.
type Live struct {
	ID       string
	Dir      string
	Manifest *build.Manifest
}

// Server is the HTTP handler.
type Server struct {
	Env   *config.Env
	Log   *slog.Logger
	Store *build.Store // for BLD-6; can be nil

	// Trigger adds a webhook trigger. It must not block (HOOK-6).
	Trigger func(source string)
	// Branch returns the branch that semiotics follows, or "" if not known yet.
	Branch func() string
	// Status returns the value for /_semiotics/status.
	Status func() any

	live atomic.Pointer[Live]

	hookMu    sync.Mutex
	hookTimes []time.Time

	oldMu sync.Mutex
	old   map[string]*build.Manifest // retained builds, for BLD-6
}

// SetLive makes a build output live. A request uses the build that was live
// when the request started (BLD-3).
func (s *Server) SetLive(l *Live) { s.live.Store(l) }

// Live returns the live build, or nil.
func (s *Server) Live() *Live { return s.live.Load() }

func init() {
	// The container has no /etc/mime.types. These types are not in the Go table.
	for ext, typ := range map[string]string{
		".txt": "text/plain; charset=utf-8", ".md": "text/markdown; charset=utf-8",
		".csv": "text/csv; charset=utf-8", ".xml": "application/xml",
		".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".ogg": "audio/ogg", ".oga": "audio/ogg",
		".wav": "audio/wav", ".flac": "audio/flac", ".opus": "audio/ogg",
		".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".ogv": "video/ogg",
		".mov": "video/quicktime", ".mkv": "video/x-matroska",
		".woff2": "font/woff2", ".woff": "font/woff", ".ttf": "font/ttf", ".otf": "font/otf",
		".ico": "image/x-icon", ".bmp": "image/bmp", ".tif": "image/tiff", ".tiff": "image/tiff",
		".avif": "image/avif", ".webp": "image/webp", ".svg": "image/svg+xml",
		".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
		".css": "text/css; charset=utf-8", ".json": "application/json",
		".html": "text/html; charset=utf-8", ".pdf": "application/pdf", ".wasm": "application/wasm",
	} {
		mime.AddExtensionType(ext, typ)
	}
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rw := &recorder{ResponseWriter: w, status: 200}
	s.serve(rw, r)
	if s.Env != nil && s.Env.AccessLog {
		s.Log.Info("request", "component", "http", "method", r.Method, "path", r.URL.Path,
			"status", rw.status, "bytes", rw.bytes, "duration_ms", time.Since(start).Milliseconds(),
			"client", s.clientAddr(r))
	}
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	if r.TLS != nil && s.Env != nil && s.Env.TLSMode == "acme" {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}

	p := r.URL.Path
	if p == "" || p[0] != '/' {
		p = "/" + p
	}
	// HTTP-4: a ".." segment or a NUL byte gets 400.
	if strings.ContainsRune(p, 0) || hasDotDot(p) || strings.ContainsRune(r.URL.RawPath, 0) {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}

	switch p {
	case "/_semiotics/webhook":
		s.webhook(w, r)
		return
	case "/_semiotics/health":
		if !s.getOrHead(w, r) {
			return
		}
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "ok\n")
		return
	case "/_semiotics/ready":
		if !s.getOrHead(w, r) {
			return
		}
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Type", "text/plain; charset=utf-8")
		if s.Live() == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, "not ready\n")
			return
		}
		io.WriteString(w, "ready\n")
		return
	case "/_semiotics/status":
		if !s.getOrHead(w, r) {
			return
		}
		s.status(w, r)
		return
	}
	if !s.getOrHead(w, r) {
		return
	}

	// Remove empty and "." segments with a redirect, so that each file has one URL.
	if clean := cleanPath(p); clean != p {
		redirect(w, r, clean)
		return
	}

	live := s.Live()
	if live == nil {
		// HTTP-8
		h.Set("Retry-After", "10")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, unavailablePage)
		return
	}
	m := live.Manifest
	s.setCSP(h, m)

	// URL-7: redirect_from and the slug URL of the home note.
	if target, ok := m.Redirects[p]; ok {
		redirect(w, r, target)
		return
	}
	if !strings.HasSuffix(p, "/") {
		if target, ok := m.Redirects[p+"/"]; ok {
			redirect(w, r, target)
			return
		}
	}

	file := p
	if strings.HasSuffix(p, "/") {
		file = p + "index.html"
	}
	if fi, ok := m.Files[file]; ok {
		s.serveFile(w, r, live.Dir, file, fi)
		return
	}
	// URL-6: a page URL without the "/" at the end.
	if !strings.HasSuffix(p, "/") {
		if _, ok := m.Files[p+"/index.html"]; ok {
			redirect(w, r, p+"/")
			return
		}
	}
	// BLD-6: a theme file of a previous build.
	if strings.HasPrefix(p, "/_theme/") {
		if dir, fi, ok := s.oldTheme(live.ID, p); ok {
			s.serveFile(w, r, dir, p, fi)
			return
		}
	}
	s.notFound(w, r, live)
}

// getOrHead applies HTTP-3. It returns false if it wrote a response.
func (s *Server) getOrHead(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", "GET, HEAD")
	w.WriteHeader(http.StatusMethodNotAllowed)
	return false
}

func (s *Server) setCSP(h http.Header, m *build.Manifest) {
	csp := m.CSP
	if s.Env != nil && s.Env.CSPSet {
		csp = s.Env.CSP
	}
	csp = strings.TrimSpace(csp)
	if csp == "" || strings.EqualFold(csp, "off") {
		return
	}
	h.Set("Content-Security-Policy", csp)
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request, live *Live) {
	h := w.Header()
	h.Set("Cache-Control", "no-cache")
	h.Set("Content-Type", "text/html; charset=utf-8")
	if _, ok := live.Manifest.Files["/404.html"]; ok {
		if data, err := os.ReadFile(filepath.Join(live.Dir, build.SiteDir, "404.html")); err == nil {
			h.Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusNotFound)
			if r.Method != http.MethodHead {
				w.Write(data)
			}
			return
		}
	}
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		io.WriteString(w, "<!doctype html><title>Page not found</title><p>Page not found.</p>\n")
	}
}

// serveFile sends one file of a build output (HTTP-5, HTTP-6, HTTP-7, 15.3).
func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, dir, file string, fi build.FileInfo) {
	h := w.Header()
	ext := strings.ToLower(path.Ext(file))
	ctype := mime.TypeByExtension(ext)
	switch file {
	case "/feed.xml":
		ctype = "application/atom+xml; charset=utf-8"
	case "/sitemap.xml":
		ctype = "application/xml; charset=utf-8"
	}
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	h.Set("Content-Type", ctype)
	if ext == ".svg" {
		h.Add("Content-Security-Policy", "script-src 'none'") // HTTP-9
	}
	switch {
	case strings.HasPrefix(file, "/_theme/"):
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	case ext == ".html" || file == "/feed.xml" || file == "/sitemap.xml" || file == "/robots.txt" ||
		file == "/_semiotics/search.json":
		h.Set("Cache-Control", "no-cache")
	default:
		h.Set("Cache-Control", "public, max-age=3600")
	}

	rel := filepath.FromSlash(strings.TrimPrefix(file, "/"))
	fsPath := filepath.Join(dir, build.SiteDir, rel)
	etag := `"` + fi.Hash + `"`
	if fi.Gzip || fi.Br {
		h.Add("Vary", "Accept-Encoding")
		// A range request gets the file without compression.
		if r.Header.Get("Range") == "" {
			enc := chooseEncoding(r.Header.Get("Accept-Encoding"), fi)
			if enc != "" {
				ext := map[string]string{"br": ".br", "gzip": ".gz"}[enc]
				fsPath = filepath.Join(dir, build.CompressedDir, rel+ext)
				etag = `"` + fi.Hash + "-" + enc + `"`
				h.Set("Content-Encoding", enc)
			}
		}
	}
	h.Set("ETag", etag)
	f, err := os.Open(fsPath)
	if err != nil {
		h.Del("Content-Encoding")
		h.Del("ETag")
		s.Log.Error("cannot open a file of the live build", "component", "http", "path", file, "err", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	// ServeContent applies If-None-Match (304), Range (206), and HEAD.
	http.ServeContent(w, r, "", time.Time{}, f)
}

// chooseEncoding selects br before gzip (HTTP-6).
func chooseEncoding(accept string, fi build.FileInfo) string {
	acc := map[string]bool{}
	for _, part := range strings.Split(accept, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		name = strings.ToLower(strings.TrimSpace(name))
		if q, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			if v, err := strconv.ParseFloat(q, 64); err == nil && v == 0 {
				continue
			}
		}
		acc[name] = true
	}
	if fi.Br && acc["br"] {
		return "br"
	}
	if fi.Gzip && (acc["gzip"] || acc["x-gzip"]) {
		return "gzip"
	}
	return ""
}

// oldTheme finds a theme file in a retained build (BLD-6).
func (s *Server) oldTheme(liveID, p string) (string, build.FileInfo, bool) {
	if s.Store == nil {
		return "", build.FileInfo{}, false
	}
	ids := s.Store.List()
	s.oldMu.Lock()
	defer s.oldMu.Unlock()
	if s.old == nil {
		s.old = map[string]*build.Manifest{}
	}
	keep := map[string]bool{}
	for i := len(ids) - 1; i >= 0; i-- {
		id := ids[i]
		keep[id] = true
		if id == liveID {
			continue
		}
		m, ok := s.old[id]
		if !ok {
			m, _ = build.ReadManifest(filepath.Join(s.Store.Dir, id))
			s.old[id] = m
		}
		if m == nil {
			continue
		}
		if fi, ok := m.Files[p]; ok {
			return filepath.Join(s.Store.Dir, id), fi, true
		}
	}
	for id := range s.old {
		if !keep[id] {
			delete(s.old, id)
		}
	}
	return "", build.FileInfo{}, false
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	if s.Env == nil || s.Env.AdminToken == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	// STAT-1: constant-time comparison.
	if !ok || subtle.ConstantTimeCompare([]byte(token), []byte(s.Env.AdminToken)) != 1 {
		h.Set("WWW-Authenticate", `Bearer realm="semiotics"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var v any = map[string]string{}
	if s.Status != nil {
		v = s.Status()
	}
	writeJSON(w, http.StatusOK, v)
}

// MaxWebhookBody is the HOOK-3 limit.
const MaxWebhookBody = 5 << 20

func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	if s.Env == nil || s.Env.WebhookSecret == "" {
		w.WriteHeader(http.StatusNotFound) // HOOK-1
		return
	}
	if r.Method != http.MethodPost {
		h.Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	log := s.Log.With("component", "webhook")
	if !s.allowHook() {
		log.Warn("too many webhook requests", "client", s.clientAddr(r))
		w.WriteHeader(http.StatusTooManyRequests) // HOOK-7
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxWebhookBody+1))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if len(body) > MaxWebhookBody {
		w.WriteHeader(http.StatusRequestEntityTooLarge) // HOOK-3
		return
	}
	if !verify(r.Header, body, s.Env.WebhookSecret) {
		log.Warn("webhook request with a signature or a token that is not correct", "client", s.clientAddr(r))
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "unauthorized"})
		return
	}
	// HOOK-4, HOOK-5
	var payload struct {
		Ref *string `json:"ref"`
	}
	if json.Unmarshal(body, &payload) == nil && payload.Ref != nil {
		branch := ""
		if s.Branch != nil {
			branch = s.Branch()
		}
		if branch != "" && *payload.Ref != "refs/heads/"+branch {
			log.Info("webhook for a different ref", "ref", *payload.Ref)
			writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
			return
		}
	}
	// HOOK-6: the response does not wait for the job.
	if s.Trigger != nil {
		s.Trigger("webhook")
	}
	log.Info("webhook trigger", "client", s.clientAddr(r))
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}

// verify applies HOOK-2. Each comparison takes constant time.
func verify(h http.Header, body []byte, secret string) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	want := mac.Sum(nil)
	hexEq := func(v string) bool {
		got, err := hex.DecodeString(strings.TrimSpace(v))
		return err == nil && hmac.Equal(got, want)
	}
	ok := false
	for _, name := range []string{"X-Hub-Signature-256", "X-Hub-Signature"} {
		if v := h.Get(name); v != "" {
			if sig, found := strings.CutPrefix(v, "sha256="); found && hexEq(sig) {
				ok = true
			}
		}
	}
	for _, name := range []string{"X-Gitea-Signature", "X-Forgejo-Signature"} {
		if v := h.Get(name); v != "" && hexEq(v) {
			ok = true
		}
	}
	if v := h.Get("X-Gitlab-Token"); v != "" &&
		subtle.ConstantTimeCompare([]byte(v), []byte(secret)) == 1 {
		ok = true
	}
	if v, found := strings.CutPrefix(h.Get("Authorization"), "Bearer "); found &&
		subtle.ConstantTimeCompare([]byte(v), []byte(secret)) == 1 {
		ok = true
	}
	return ok
}

// allowHook applies HOOK-7: at most 30 requests in each minute.
func (s *Server) allowHook() bool {
	s.hookMu.Lock()
	defer s.hookMu.Unlock()
	now := time.Now()
	keep := s.hookTimes[:0]
	for _, t := range s.hookTimes {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	s.hookTimes = keep
	if len(s.hookTimes) >= 30 {
		return false
	}
	s.hookTimes = append(s.hookTimes, now)
	return true
}

// clientAddr reads X-Forwarded-For only from trusted proxies.
func (s *Server) clientAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if s.Env == nil || len(s.Env.TrustedProxies) == 0 {
		return host
	}
	trusted := func(a string) bool {
		ip, err := netip.ParseAddr(a)
		if err != nil {
			return false
		}
		ip = ip.Unmap()
		for _, p := range s.Env.TrustedProxies {
			if p.Contains(ip) {
				return true
			}
		}
		return false
	}
	if !trusted(host) {
		return host
	}
	// The address at the right that is not a trusted proxy is the client.
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				hops = append(hops, part)
			}
		}
	}
	for i := len(hops) - 1; i >= 0; i-- {
		if !trusted(hops[i]) {
			return hops[i]
		}
	}
	return host
}

func hasDotDot(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// cleanPath removes empty and "." segments. It keeps a "/" at the end.
func cleanPath(p string) string {
	c := path.Clean(p)
	if strings.HasSuffix(p, "/") && c != "/" {
		c += "/"
	}
	return c
}

func redirect(w http.ResponseWriter, r *http.Request, target string) {
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	h := w.Header()
	h.Set("Location", escapeLocation(target))
	h.Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusMovedPermanently)
}

// escapeLocation escapes the path of a redirect target. A target is always a
// path in the same site (URL-7). Escape "//" at the start so that a client
// cannot read it as a different host.
func escapeLocation(target string) string {
	p, q, hasQ := strings.Cut(target, "?")
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = (&urlSeg{s}).String()
	}
	p = strings.Join(segs, "/")
	if strings.HasPrefix(p, "//") {
		p = "/%2F" + strings.TrimPrefix(p, "//")
	}
	if hasQ {
		return p + "?" + q
	}
	return p
}

type urlSeg struct{ s string }

func (u *urlSeg) String() string {
	var b strings.Builder
	for _, c := range []byte(u.s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			strings.IndexByte("-._~!$&'()*+,;=:@%", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteString("%" + strings.ToUpper(hex.EncodeToString([]byte{c})))
	}
	return b.String()
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		data = []byte(`{}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	w.Write(append(data, '\n'))
}

type recorder struct {
	http.ResponseWriter
	status int
	bytes  int64
	wrote  bool
}

func (r *recorder) WriteHeader(code int) {
	if !r.wrote {
		r.status = code
		r.wrote = true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	r.wrote = true
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

// Unwrap lets http.ResponseController reach the original writer.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

const unavailablePage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width">
<title>Site not ready</title></head>
<body><h1>Site not ready</h1><p>The first build is not complete. Try again in a few seconds.</p></body></html>
`

// ErrNoLive is returned when there is no valid live build.
var ErrNoLive = errors.New("no live build")

// LoadLive reads the live build of a store (BLD-4, OPS-7).
func LoadLive(st *build.Store) (*Live, error) {
	id, dir, ok := st.Current()
	if !ok {
		return nil, ErrNoLive
	}
	m, err := build.ReadManifest(dir)
	if err != nil {
		return nil, err
	}
	return &Live{ID: id, Dir: dir, Manifest: m}, nil
}
