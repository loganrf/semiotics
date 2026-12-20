package preview

import (
	"bytes"
	"encoding/json"
	"html"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/loganrf/semiotics/internal/build"
)

// Routes of the preview. They are in /_semiotics/, which is reserved (URL-4),
// so no note can have them.
const (
	scriptPath = "/_semiotics/preview.js"
	eventsPath = "/_semiotics/preview/events"
)

// state is the message that the browser gets after each build.
type state struct {
	Build    string             `json:"build"` // the live build, or ""
	Warnings int                `json:"warnings"`
	Errors   []build.Diagnostic `json:"errors,omitempty"`
}

// reloader tells the open pages about new builds. Each HTML page gets a
// script that listens to the event stream. When the live build changes, the
// page loads again. When a build fails, the page shows the errors.
type reloader struct {
	mu   sync.Mutex
	last state
	subs map[chan state]struct{}
	done chan struct{}
	once sync.Once
}

func newReloader() *reloader {
	return &reloader{subs: map[chan state]struct{}{}, done: make(chan struct{})}
}

// close stops all event streams, so that the HTTP server can stop.
func (rl *reloader) close() { rl.once.Do(func() { close(rl.done) }) }

func (rl *reloader) notify(s state) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.last = s
	for ch := range rl.subs {
		// Keep only the newest state for a slow client.
		select {
		case <-ch:
		default:
		}
		ch <- s
	}
}

func (rl *reloader) subscribe() (chan state, state) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	ch := make(chan state, 1)
	rl.subs[ch] = struct{}{}
	return ch, rl.last
}

func (rl *reloader) unsubscribe(ch chan state) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	delete(rl.subs, ch)
}

// wrap adds the preview routes to the site handler and adds the script to
// each HTML page.
func (rl *reloader) wrap(next http.Handler, liveID func() string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case scriptPath:
			h := w.Header()
			h.Set("Content-Type", "text/javascript; charset=utf-8")
			h.Set("Cache-Control", "no-store")
			h.Set("X-Content-Type-Options", "nosniff")
			w.Write([]byte(script))
			return
		case eventsPath:
			rl.events(w, r)
			return
		}
		if r.Method != http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}
		// The page must always have the script with the current build ID.
		// A 304 response would give a cached page with an old build ID.
		r = r.Clone(r.Context())
		r.Header.Del("If-None-Match")
		r.Header.Del("If-Modified-Since")
		in := &injector{w: w, id: liveID()}
		next.ServeHTTP(in, r)
		in.finish()
	})
}

func (rl *reloader) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok || r.Method != http.MethodGet {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	ch, cur := rl.subscribe()
	defer rl.unsubscribe(ch)
	send := func(s state) bool {
		data, _ := json.Marshal(s)
		_, err := w.Write([]byte("event: state\ndata: " + string(data) + "\n\n"))
		fl.Flush()
		return err == nil
	}
	if !send(cur) {
		return
	}
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case s := <-ch:
			if !send(s) {
				return
			}
		case <-ping.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			fl.Flush()
		case <-r.Context().Done():
			return
		case <-rl.done:
			return
		}
	}
}

// injector keeps the body of an HTML response and adds the script tag
// before </body>. It sends other responses without change.
type injector struct {
	w       http.ResponseWriter
	id      string
	status  int
	decided bool
	buf     *bytes.Buffer // nil: send without change
}

func (i *injector) Header() http.Header { return i.w.Header() }

func (i *injector) WriteHeader(code int) {
	if i.decided {
		return
	}
	i.decided = true
	i.status = code
	h := i.w.Header()
	if strings.HasPrefix(h.Get("Content-Type"), "text/html") && h.Get("Content-Encoding") == "" &&
		code != http.StatusPartialContent && code != http.StatusNotModified {
		i.buf = &bytes.Buffer{}
		return
	}
	i.w.WriteHeader(code)
}

func (i *injector) Write(b []byte) (int, error) {
	if !i.decided {
		i.WriteHeader(http.StatusOK)
	}
	if i.buf != nil {
		return i.buf.Write(b)
	}
	return i.w.Write(b)
}

func (i *injector) finish() {
	if i.buf == nil {
		return
	}
	body := inject(i.buf.Bytes(), `<script src="`+scriptPath+`" data-build="`+html.EscapeString(i.id)+`" defer></script>`)
	h := i.w.Header()
	h.Del("ETag")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	i.w.WriteHeader(i.status)
	i.w.Write(body)
}

// inject puts tag before the last </body>, or at the end.
func inject(page []byte, tag string) []byte {
	at := bytes.LastIndex(bytes.ToLower(page), []byte("</body>"))
	if at < 0 {
		return append(page, tag...)
	}
	out := make([]byte, 0, len(page)+len(tag))
	out = append(out, page[:at]...)
	out = append(out, tag...)
	return append(out, page[at:]...)
}

// script runs in the browser. It obeys the CSP of the built-in theme: it is
// a file from the same host, and it sets styles through the CSSOM only.
const script = `(function () {
  "use strict";
  var me = document.currentScript;
  var page = me ? me.getAttribute("data-build") : "";
  var box = null;
  function show(errors) {
    if (!box) {
      box = document.createElement("div");
      box.setAttribute("role", "alert");
      var s = box.style;
      s.position = "fixed"; s.left = "1rem"; s.right = "1rem"; s.bottom = "1rem";
      s.zIndex = "2147483647"; s.maxHeight = "40vh"; s.overflow = "auto";
      s.padding = "0.75rem 1rem"; s.borderRadius = "6px";
      s.background = "#7f1d1d"; s.color = "#fff";
      s.font = "14px/1.4 ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";
      s.whiteSpace = "pre-wrap";
      document.body.appendChild(box);
    }
    var lines = ["semiotics preview: the build failed. The page shows the last good build."];
    errors.forEach(function (e) {
      var where = e.path ? e.path + (e.line ? ":" + e.line : "") + ": " : "";
      lines.push(e.code + " " + where + e.message);
    });
    box.textContent = lines.join("\n");
  }
  function hide() {
    if (box) { box.remove(); box = null; }
  }
  var es = new EventSource("` + eventsPath + `");
  es.addEventListener("state", function (ev) {
    var s = JSON.parse(ev.data);
    if (s.build && s.build !== page) {
      location.reload();
      return;
    }
    if (s.errors && s.errors.length) { show(s.errors); } else { hide(); }
  });
})();
`
