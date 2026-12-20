// Package preview runs "semiotics preview" (spec section 16.5): it serves a
// local folder and makes a new build when a file changes.
package preview

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/loganrf/semiotics/internal/build"
	"github.com/loganrf/semiotics/internal/config"
	"github.com/loganrf/semiotics/internal/gitsync"
	"github.com/loganrf/semiotics/internal/lfs"
	"github.com/loganrf/semiotics/internal/server"
	"github.com/loganrf/semiotics/internal/service"
)

// DefaultInterval is the time between two scans of the source folder.
const DefaultInterval = time.Second

// Options configure a preview.
type Options struct {
	Source string // absolute path of the folder with the notes
	Env    *config.Env
	Log    *slog.Logger
	// Listener is the listener for HTTP. If it is nil, Run listens on Addr.
	Listener net.Listener
	Addr     string
	// Interval is the time between two scans. Zero: DefaultInterval.
	Interval time.Duration
}

// Run serves the preview until ctx ends. It returns an error only if it
// cannot start.
func Run(ctx context.Context, o Options) error {
	if o.Interval <= 0 {
		o.Interval = DefaultInterval
	}
	tmp, err := os.MkdirTemp("", "semiotics-preview-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	store, err := build.NewStore(filepath.Join(tmp, "builds"), 2)
	if err != nil {
		return err
	}
	ln := o.Listener
	if ln == nil {
		if ln, err = net.Listen("tcp", o.Addr); err != nil {
			return err
		}
	}
	p := &previewer{o: o, store: store, rl: newReloader(), dates: gitsync.NewDates(), tmp: tmp}
	p.srv = &server.Server{Env: o.Env, Log: o.Log, Store: store}
	hs := &http.Server{
		Handler:           p.rl.wrap(p.srv, p.liveID),
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(o.Log.With("component", "http").Handler(), slog.LevelWarn),
	}
	hs.RegisterOnShutdown(p.rl.close)
	httpDone := make(chan error, 1)
	go func() { httpDone <- hs.Serve(ln) }()
	o.Log.Info("preview: open "+o.Env.BaseURL()+"/ in a browser", "component", "http", "addr", ln.Addr().String())

	p.loop(ctx, httpDone)

	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hs.Shutdown(sctx)
	return nil
}

type previewer struct {
	o     Options
	tmp   string // the build outputs: never scan them
	store *build.Store
	srv   *server.Server
	rl    *reloader
	dates *gitsync.Dates
	lfs   *lfs.Fetcher
	cache build.MemCache // INC-9
}

func (p *previewer) liveID() string {
	if l := p.srv.Live(); l != nil {
		return l.ID
	}
	return ""
}

// loop makes a build at the start and after each change.
func (p *previewer) loop(ctx context.Context, httpDone <-chan error) {
	t := time.NewTicker(p.o.Interval)
	defer t.Stop()
	last := ""
	for {
		fp := fingerprint(p.roots(), p.tmp)
		if fp != last {
			if last != "" {
				p.o.Log.Info("change found: new build", "component", "build")
			}
			last = fp
			p.build(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case err := <-httpDone:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				p.o.Log.Error("HTTP server stopped", "component", "http", "err", err)
			}
			return
		case <-t.C:
		}
	}
}

// build makes one build. If it has no errors, it becomes live. If not, the
// previous build stays live and the browser shows the errors.
func (p *previewer) build(ctx context.Context) {
	log := p.o.Log.With("component", "build")
	start := time.Now()
	in := build.Input{
		RepoRoot:   p.o.Source,
		Env:        p.o.Env,
		BuildKey:   "preview",
		Write:      true,
		Logger:     p.o.Log,
		NoCompress: true,
		Ctx:        ctx,
	}
	if p.o.Env.Incremental {
		in.RenderCache = &p.cache
		in.FullBuild = p.srv.Live() == nil
	}
	if p.o.Env.GitLFS {
		if p.lfs == nil {
			p.lfs = lfs.LocalFetcher(p.o.Source) // LFS-11: no network
		}
		in.LFS = p.lfs
	}
	// DATE-3: dates come from Git only if the source is in a Git working tree.
	if err := p.dates.Update(ctx, p.o.Source); err == nil {
		in.Dates = p.dates.Lookup
		in.Commit = p.dates.Head()
	}
	if live := p.srv.Live(); live != nil {
		in.Previous = live.Dir
	}
	in.BuildID = p.store.NewID(in.Commit, start)
	in.OutDir = p.store.TempDir(in.BuildID)
	res := build.Run(in)
	service.LogDiagnostics(log, res)
	if !res.OK() {
		p.store.Discard(in.BuildID)
		log.Error("failed: the previous build stays in the preview", "errors", len(res.Errors),
			"warnings", len(res.Warnings), "duration_ms", time.Since(start).Milliseconds())
		p.rl.notify(state{Build: p.liveID(), Errors: res.Errors})
		return
	}
	dir, err := p.store.Commit(in.BuildID)
	if err != nil {
		p.store.Discard(in.BuildID)
		log.Error("cannot make the build live", "code", "E-IO", "err", err)
		p.rl.notify(state{Build: p.liveID(), Errors: []build.Diagnostic{{Code: "E-IO", Message: err.Error()}}})
		return
	}
	p.srv.SetLive(&server.Live{ID: in.BuildID, Dir: dir, Manifest: res.Manifest})
	p.store.Prune()
	log.Info("complete", "build_id", in.BuildID, "notes", res.Manifest.Notes, "type", res.Type,
		"notes_rendered", res.NotesRendered, "notes_cached", res.NotesCached,
		"warnings", len(res.Warnings), "duration_ms", time.Since(start).Milliseconds())
	p.rl.notify(state{Build: in.BuildID, Warnings: len(res.Warnings)})
}

// root is a folder to scan for changes.
type root struct {
	dir     string
	skipDot bool // skip names that start with "." (section 9.1)
}

// roots returns the source folder and the theme folder.
func (p *previewer) roots() []root {
	rs := []root{{dir: p.o.Source, skipDot: true}}
	theme := p.o.Env.ThemePath
	if theme == "" {
		if site, errs, _ := config.LoadSite(p.o.Source, p.o.Env); len(errs) == 0 {
			theme = site.ThemePath
		}
	}
	if theme != "" {
		if !filepath.IsAbs(theme) {
			theme = filepath.Join(p.o.Source, filepath.FromSlash(theme))
		}
		// A theme in the source folder can be in a folder that starts with ".".
		rs = append(rs, root{dir: theme})
	}
	return rs
}

// fingerprint returns a hash of the names, sizes, and modification times of
// all files in the roots, except the folder skip. It does not read the file
// contents.
func fingerprint(roots []root, skip string) string {
	h := sha256.New()
	var buf [8]byte
	for _, r := range roots {
		h.Write([]byte(r.dir + "\x00"))
		filepath.WalkDir(r.dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // a file can disappear during the scan
			}
			if p == skip {
				return filepath.SkipDir
			}
			if r.skipDot && p != r.dir && strings.HasPrefix(d.Name(), ".") {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			h.Write([]byte(p + "\x00"))
			binary.LittleEndian.PutUint64(buf[:], uint64(info.Size()))
			h.Write(buf[:])
			binary.LittleEndian.PutUint64(buf[:], uint64(info.ModTime().UnixNano()))
			h.Write(buf[:])
			binary.LittleEndian.PutUint64(buf[:], uint64(info.Mode()))
			h.Write(buf[:])
			return nil
		})
	}
	return hex.EncodeToString(h.Sum(nil))
}
