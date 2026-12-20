package preview

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/loganrf/semiotics/internal/config"
)

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, url string) (int, http.Header, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

// events reads the state messages of the event stream.
func events(t *testing.T, url string) (<-chan state, func()) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	ctx, cancel := context.WithCancel(context.Background())
	resp, err := http.DefaultClient.Do(req.WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q", ct)
	}
	ch := make(chan state, 16)
	go func() {
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var s state
				json.Unmarshal([]byte(data), &s)
				ch <- s
			}
		}
		close(ch)
	}()
	return ch, cancel
}

func next(t *testing.T, ch <-chan state) state {
	t.Helper()
	select {
	case s, ok := <-ch:
		if !ok {
			t.Fatal("the event stream closed")
		}
		return s
	case <-time.After(10 * time.Second):
		t.Fatal("no event in 10 s")
	}
	return state{}
}

func TestPreview(t *testing.T) {
	src := t.TempDir()
	write(t, src, "index.md", "Hello one")
	write(t, src, ".obsidian/workspace.json", "{}")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + ln.Addr().String()
	env := &config.Env{Domain: ln.Addr().String(), Scheme: "http"}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{Source: src, Env: env, Log: log, Listener: ln, Interval: 20 * time.Millisecond})
	}()

	ch, stopEvents := events(t, base+eventsPath)
	defer stopEvents()
	s := next(t, ch)
	for s.Build == "" {
		s = next(t, ch)
	}
	first := s.Build

	code, h, body := get(t, base+"/")
	if code != 200 || !strings.Contains(body, "Hello one") {
		t.Fatalf("GET / = %d %q", code, body)
	}
	tag := `<script src="/_semiotics/preview.js" data-build="` + first + `" defer></script></body>`
	if !strings.Contains(body, tag) {
		t.Errorf("the page does not have the script before </body>:\n%s", body)
	}
	if h.Get("ETag") != "" || h.Get("Content-Encoding") != "" {
		t.Errorf("headers = %v", h)
	}
	if code, _, js := get(t, base+scriptPath); code != 200 || !strings.Contains(js, "EventSource") {
		t.Errorf("GET %s = %d", scriptPath, code)
	}

	// A change in a dot folder does not start a build.
	write(t, src, ".obsidian/workspace.json", `{"changed": true}`)
	select {
	case s := <-ch:
		t.Fatalf("a change in .obsidian started a build: %+v", s)
	case <-time.After(200 * time.Millisecond):
	}

	// A change to a note gives a new build.
	write(t, src, "index.md", "Hello two, with more text")
	s = next(t, ch)
	if s.Build == first || len(s.Errors) > 0 {
		t.Fatalf("state after a change = %+v", s)
	}
	second := s.Build
	if _, _, body := get(t, base+"/"); !strings.Contains(body, "Hello two") {
		t.Fatalf("GET / after the change: %q", body)
	}

	// A build with errors: the previous build stays live, the page gets the errors.
	write(t, src, "semiotics.yml", "site: [\n")
	s = next(t, ch)
	if s.Build != second || len(s.Errors) == 0 || s.Errors[0].Code != "E-CONFIG" {
		t.Fatalf("state after a failed build = %+v", s)
	}
	if _, _, body := get(t, base+"/"); !strings.Contains(body, "Hello two") {
		t.Fatalf("GET / after a failed build: %q", body)
	}

	// Repair: a new build without errors.
	os.Remove(filepath.Join(src, "semiotics.yml"))
	s = next(t, ch)
	if s.Build == second || len(s.Errors) > 0 {
		t.Fatalf("state after the repair = %+v", s)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not stop")
	}
	// The stop closes the event stream.
	for range ch {
	}
}

func TestInjector(t *testing.T) {
	rl := newReloader()
	h := rl.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != "" {
			t.Error("the conditional header is not removed")
		}
		switch r.URL.Path {
		case "/page/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("ETag", `"abc"`)
			w.Header().Set("Content-Length", "33")
			io.WriteString(w, "<html><body><p>x</p></BODY></html>")
		case "/nobody/":
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(404)
			io.WriteString(w, "missing")
		case "/a.css":
			w.Header().Set("Content-Type", "text/css")
			w.Header().Set("ETag", `"css"`)
			io.WriteString(w, "body{}</body>")
		}
	}), func() string { return `id"1` })

	do := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("If-None-Match", `"abc"`)
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := do("/page/")
	want := `<html><body><p>x</p><script src="/_semiotics/preview.js" data-build="id&#34;1" defer></script></BODY></html>`
	if rec.Body.String() != want || rec.Code != 200 {
		t.Errorf("page = %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("ETag") != "" || rec.Header().Get("Content-Length") != strconv.Itoa(len(want)) {
		t.Errorf("page headers = %v", rec.Header())
	}
	rec = do("/nobody/")
	if rec.Code != 404 || !strings.HasPrefix(rec.Body.String(), "missing<script") {
		t.Errorf("404 page = %d %q", rec.Code, rec.Body.String())
	}
	rec = do("/a.css")
	if rec.Body.String() != "body{}</body>" || rec.Header().Get("ETag") != `"css"` {
		t.Errorf("css = %q %v", rec.Body.String(), rec.Header())
	}
}

func TestFingerprint(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a.md", "a")
	write(t, dir, ".git/HEAD", "ref")
	write(t, dir, "out/x", "1")
	roots := []root{{dir: dir, skipDot: true}}
	skip := filepath.Join(dir, "out")
	fp := fingerprint(roots, skip)
	write(t, dir, ".git/HEAD", "other ref")
	write(t, dir, "out/x", "22")
	if fingerprint(roots, skip) != fp {
		t.Error("a change in a skipped folder changed the fingerprint")
	}
	write(t, dir, "a.md", "ab")
	if fingerprint(roots, skip) == fp {
		t.Error("a change in a note did not change the fingerprint")
	}
	// A theme folder that starts with "." is scanned.
	write(t, dir, ".theme/static/a.css", "x")
	theme := []root{{dir: dir, skipDot: true}, {dir: filepath.Join(dir, ".theme")}}
	fp = fingerprint(theme, skip)
	write(t, dir, ".theme/static/a.css", "xy")
	if fingerprint(theme, skip) == fp {
		t.Error("a change in the theme folder did not change the fingerprint")
	}
}
