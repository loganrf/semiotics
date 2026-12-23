// Package service runs the sync-and-build jobs (spec sections 7, 8, and 14).
package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/loganrf/semiotics/internal/build"
	"github.com/loganrf/semiotics/internal/config"
	"github.com/loganrf/semiotics/internal/gitsync"
	"github.com/loganrf/semiotics/internal/lfs"
	"github.com/loganrf/semiotics/internal/server"
	"github.com/loganrf/semiotics/internal/version"
)

// MaxWait is the longest time between the first trigger and the job (TRIG-3).
const MaxWait = 30 * time.Second

// RetryDelays is the SYNC-11 sequence. The last value repeats.
var RetryDelays = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 10 * time.Minute}

type trigger struct {
	source string
	force  bool // TRIG-4
	now    bool // start the job at once
}

// Service holds the state of the job queue.
type Service struct {
	Env    *config.Env
	Log    *slog.Logger
	Store  *build.Store
	Server *server.Server

	// Sync gets the repository. Tests can replace it.
	Sync func(ctx context.Context, o gitsync.Options) (gitsync.Result, error)
	// LFSSource gives the Git LFS objects. Nil: the source for the
	// repository URL. Tests can replace it.
	LFSSource lfs.Source
	// RetryDelays is the retry sequence. Change it only before Run.
	RetryDelays []time.Duration

	triggers chan trigger
	dates    *gitsync.Dates

	mu     sync.Mutex
	st     Status
	branch string
}

// Status is the value of /_semiotics/status.
type Status struct {
	Version   string      `json:"version"`
	State     string      `json:"state"`
	Pending   bool        `json:"pending"`
	LiveBuild *LiveStatus `json:"live_build"`
	LastSync  *Event      `json:"last_sync"`
	LastBuild *BuildEvent `json:"last_build"`
	// TLS is the state of the certificate in TLS mode acme.
	TLS any `json:"tls,omitempty"`
}

// LiveStatus describes the live build.
type LiveStatus struct {
	ID          string    `json:"id"`
	Commit      string    `json:"commit"`
	Time        time.Time `json:"time"`
	Notes       int       `json:"notes"`
	Attachments int       `json:"attachments"`
	Warnings    int       `json:"warnings"`
}

// Event is the result of the last sync.
type Event struct {
	Time   time.Time `json:"time"`
	Result string    `json:"result"`
	Error  string    `json:"error,omitempty"`
}

// BuildEvent is the result of the last build.
type BuildEvent struct {
	Time     time.Time          `json:"time"`
	Result   string             `json:"result"`
	Errors   []build.Diagnostic `json:"errors"`
	Warnings []build.Diagnostic `json:"warnings"`
	// INC-10 and section 7.5.
	Type          string `json:"type,omitempty"`
	NotesRendered int    `json:"notes_rendered"`
	NotesCached   int    `json:"notes_cached"`
	LFSDownloaded int    `json:"lfs_objects_downloaded"`
}

// New makes a service.
func New(env *config.Env, log *slog.Logger, st *build.Store, srv *server.Server) *Service {
	s := &Service{
		Env: env, Log: log, Store: st, Server: srv,
		Sync:        gitsync.Sync,
		RetryDelays: RetryDelays,
		triggers:    make(chan trigger, 64),
		dates:       gitsync.NewDates(),
		st:          Status{Version: version.Version, State: "idle"},
	}
	s.branch = env.Branch
	srv.Trigger = func(source string) { s.Trigger(source, false) }
	srv.Branch = s.Branch
	srv.Status = func() any { return s.Status() }
	if live := srv.Live(); live != nil {
		s.setLiveStatus(live)
	}
	return s
}

// Trigger adds a trigger. It never blocks (HOOK-6).
func (s *Service) Trigger(source string, force bool) {
	select {
	case s.triggers <- trigger{source: source, force: force}:
	default: // the queue is full: a job is pending already (TRIG-2)
	}
}

// Branch returns the branch that semiotics follows, or "" before the first sync.
func (s *Service) Branch() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.branch
}

// Status returns a copy of the status.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st
}

func (s *Service) repoDir() string  { return filepath.Join(s.Env.DataDir, "repo") }
func (s *Service) stateDir() string { return filepath.Join(s.Env.DataDir, "state") }

// Run runs the job queue until ctx ends.
func (s *Service) Run(ctx context.Context) {
	var (
		first, last time.Time
		force       bool
		queued      bool // a trigger waits for the timer
		running     bool
		pending     bool
		jobCancel   context.CancelFunc = func() {}
		done                           = make(chan bool, 1) // true: the sync failed
		fire                           = time.NewTimer(time.Hour)
		retry                          = time.NewTimer(time.Hour)
		retryN      int
		pollC       <-chan time.Time
	)
	fire.Stop()
	retry.Stop()
	if s.Env.PollInterval > 0 {
		t := time.NewTicker(s.Env.PollInterval)
		defer t.Stop()
		pollC = t.C
	}
	schedule := func(now bool) {
		at := last.Add(s.Env.Debounce)
		if max := first.Add(MaxWait); max.Before(at) {
			at = max
		}
		d := time.Until(at)
		if now || d < 0 {
			d = 0
		}
		fire.Reset(d)
	}
	add := func(t trigger) {
		now := time.Now()
		if !queued && !pending {
			first = now
		}
		last = now
		force = force || t.force
		if t.source != "retry" {
			retry.Stop() // SYNC-11: a new trigger stops the sequence
			retryN = 0
		}
		s.Log.Debug("trigger", "component", "sync", "source", t.source)
		if running {
			pending = true // TRIG-2
			s.setPending(true)
			return
		}
		queued = true
		schedule(t.now)
	}
	add(trigger{source: "start", now: true})
	for {
		select {
		case <-ctx.Done():
			fire.Stop()
			retry.Stop()
			if running {
				// Stop the job. A build that does not stop in 5 s is left; its
				// temporary folder is deleted at the next start (BLD-9).
				jobCancel()
				select {
				case <-done:
				case <-time.After(5 * time.Second):
				}
			}
			return
		case t := <-s.triggers:
			add(t)
		case <-pollC:
			add(trigger{source: "poll"})
		case <-retry.C:
			add(trigger{source: "retry"})
		case <-fire.C:
			if running || !queued {
				continue
			}
			queued = false
			running = true
			f := force
			force = false
			jobCancel = s.start(ctx, f, done)
		case syncFailed := <-done:
			running = false
			jobCancel()
			if syncFailed && ctx.Err() == nil {
				d := s.RetryDelays[min(retryN, len(s.RetryDelays)-1)]
				retryN++
				retry.Reset(d)
				s.Log.Info("next sync try", "component", "sync", "in", d.String())
			} else if !syncFailed {
				retryN = 0
				retry.Stop()
			}
			if pending {
				pending = false
				s.setPending(false)
				queued = true
				schedule(false)
			}
		}
	}
}

func (s *Service) start(ctx context.Context, force bool, done chan<- bool) context.CancelFunc {
	jctx, cancel := context.WithCancel(ctx)
	go func() { done <- s.job(jctx, force) }()
	return cancel
}

func (s *Service) setPending(v bool) {
	s.mu.Lock()
	s.st.Pending = v
	s.mu.Unlock()
}

func (s *Service) setState(v string) {
	s.mu.Lock()
	s.st.State = v
	s.mu.Unlock()
}

func (s *Service) setLiveStatus(l *server.Live) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := l.Manifest
	s.st.LiveBuild = &LiveStatus{ID: l.ID, Commit: m.Commit, Time: m.Time, Notes: m.Notes,
		Attachments: m.Attachments, Warnings: len(m.Warnings)}
}

// job does one sync and, if necessary, one build. It returns true if the sync failed.
func (s *Service) job(ctx context.Context, force bool) bool {
	defer s.setState("idle")
	s.setState("syncing")
	log := s.Log.With("component", "sync")
	start := time.Now()
	log.Info("start", "repo", config.RedactURL(s.Env.RepoURL), "branch", s.Env.Branch)
	res, err := s.Sync(ctx, s.syncOptions())
	now := time.Now().UTC()
	if err != nil {
		if ctx.Err() != nil {
			log.Info("stopped")
			return false
		}
		// SYNC-10: the live build does not change.
		msg := redactErr(err, s.Env)
		log.Error("failed", "err", msg, "duration_ms", time.Since(start).Milliseconds())
		s.mu.Lock()
		s.st.LastSync = &Event{Time: now, Result: "error", Error: msg}
		s.mu.Unlock()
		return true
	}
	s.mu.Lock()
	s.branch = res.Branch
	s.st.LastSync = &Event{Time: now, Result: "ok"}
	s.mu.Unlock()
	log.Info("complete", "commit", res.Commit, "branch", res.Branch, "cloned", res.Cloned,
		"duration_ms", time.Since(start).Milliseconds())

	key, err := s.buildKey(res.Commit)
	if err != nil {
		s.Log.Error("cannot calculate the build key", "component", "build", "err", err)
		return false
	}
	live := s.Server.Live()
	if !force && live != nil && live.Manifest.BuildKey == key {
		log.Info("no change", "commit", res.Commit) // BLD-1
		return false
	}
	// LFS-10: after E-LFS, try again with the sequence of SYNC-11.
	return s.build(ctx, res.Commit, key, force)
}

func (s *Service) syncOptions() gitsync.Options {
	return gitsync.Options{
		URL:              s.Env.RepoURL,
		Branch:           s.Env.Branch,
		SSHKeyFile:       s.Env.SSHKeyFile,
		SSHKey:           s.Env.SSHKey,
		SSHKeyPassphrase: s.Env.SSHKeyPassphrase,
		HostKeyCheck:     s.Env.HostKeyCheck,
		KnownHostsFile:   s.Env.KnownHostsFile,
		StateKnownHosts:  filepath.Join(s.stateDir(), "known_hosts"),
		Username:         s.Env.RepoUsername,
		Token:            s.Env.RepoToken,
		Depth:            s.Env.GitDepth,
		Dir:              s.repoDir(),
	}
}

func (s *Service) lfsStore() *lfs.Store {
	return &lfs.Store{Dir: filepath.Join(s.Env.DataDir, "lfs", "objects")}
}

// lfsFetcher returns the Git LFS fetcher, or nil if Git LFS is off.
func (s *Service) lfsFetcher() (*lfs.Fetcher, error) {
	if !s.Env.GitLFS {
		return nil, nil
	}
	if s.LFSSource != nil {
		return &lfs.Fetcher{Store: s.lfsStore(), Source: s.LFSSource}, nil
	}
	src, err := gitsync.LFSSource(s.syncOptions(), s.Env.LFSURL)
	if err != nil {
		return nil, err
	}
	return &lfs.Fetcher{Store: s.lfsStore(), Source: src}, nil
}

// pruneLFS deletes the LFS objects that no kept build output uses (LFS-9).
func (s *Service) pruneLFS(log *slog.Logger) {
	keep := map[string]bool{}
	for _, id := range s.Store.List() {
		m, err := build.ReadManifest(filepath.Join(s.Store.Dir, id))
		if err != nil {
			return // do not delete objects that a build can need
		}
		for _, oid := range m.LFSObjects {
			keep[oid] = true
		}
	}
	if n, err := s.lfsStore().Prune(keep); err != nil {
		log.Warn("cannot delete old Git LFS objects", "err", err)
	} else if n > 0 {
		log.Debug("deleted old Git LFS objects", "count", n)
	}
}

// build makes a build output and makes it live if the build has no errors.
// It returns true after the error E-LFS, so that the job queue tries again.
func (s *Service) build(ctx context.Context, commit, key string, force bool) (retry bool) {
	s.setState("building")
	log := s.Log.With("component", "build")
	start := time.Now()
	var dates build.DatesFunc
	if s.Env.GitDepth == 0 {
		if err := s.dates.Update(ctx, s.repoDir()); err != nil {
			log.Warn("cannot read the dates from the Git history", "err", err)
		} else {
			dates = s.dates.Lookup
		}
	}
	id := s.Store.NewID(commit, start)
	log.Info("start", "build_id", id, "commit", commit)
	prev := ""
	live := s.Server.Live()
	if live != nil {
		prev = live.Dir
	}
	fetcher, err := s.lfsFetcher()
	if err != nil {
		log.Error("failed", "build_id", id, "code", "E-LFS", "err", redactErr(err, s.Env))
		s.mu.Lock()
		s.st.LastBuild = &BuildEvent{Time: time.Now().UTC(), Result: "error",
			Errors:   []build.Diagnostic{{Code: "E-LFS", Message: redactErr(err, s.Env)}},
			Warnings: []build.Diagnostic{}}
		s.mu.Unlock()
		return false
	}
	var cache build.RenderCache
	if s.Env.Incremental {
		cache = &build.DirCache{Dir: filepath.Join(s.Env.DataDir, "cache", "render")}
	}
	res := build.Run(build.Input{
		Ctx:         ctx,
		LFS:         fetcher,
		RenderCache: cache,
		FullBuild:   force || live == nil, // INC-7
		RepoRoot:    s.repoDir(),
		Env:         s.Env,
		Commit:      commit,
		Dates:       dates,
		BuildID:     id,
		BuildKey:    key,
		OutDir:      s.Store.TempDir(id),
		Write:       true,
		Logger:      s.Log,
		CacheDir:    filepath.Join(s.stateDir(), "compress-cache"),
		Previous:    prev,
	})
	if ctx.Err() != nil {
		s.Store.Discard(id)
		log.Info("stopped", "build_id", id)
		return false
	}
	redactDiags(res.Errors, s.Env)
	LogDiagnostics(log, res)
	ev := &BuildEvent{Time: time.Now().UTC(), Errors: nonNil(res.Errors), Warnings: nonNil(res.Warnings),
		Type: res.Type, NotesRendered: res.NotesRendered, NotesCached: res.NotesCached, LFSDownloaded: res.LFSDownloaded}
	defer func() {
		s.mu.Lock()
		s.st.LastBuild = ev
		s.mu.Unlock()
	}()
	if !res.OK() {
		s.Store.Discard(id) // BLD-9
		ev.Result = "error"
		log.Error("failed", "build_id", id, "errors", len(res.Errors), "warnings", len(res.Warnings),
			"duration_ms", time.Since(start).Milliseconds())
		for _, e := range res.Errors {
			if e.Code == "E-LFS" {
				return true
			}
		}
		return false
	}
	dir, err := s.Store.Commit(id)
	if err != nil {
		s.Store.Discard(id)
		ev.Result = "error"
		ev.Errors = append(ev.Errors, build.Diagnostic{Code: "E-IO", Message: err.Error()})
		log.Error("cannot make the build live", "build_id", id, "code", "E-IO", "err", err)
		return false
	}
	live = &server.Live{ID: id, Dir: dir, Manifest: res.Manifest}
	s.Server.SetLive(live)
	s.setLiveStatus(live)
	ev.Result = "ok"
	log.Info("complete", "build_id", id, "notes", res.Manifest.Notes, "type", res.Type,
		"notes_rendered", res.NotesRendered, "notes_cached", res.NotesCached,
		"lfs_objects_downloaded", res.LFSDownloaded,
		"warnings", len(res.Warnings), "duration_ms", time.Since(start).Milliseconds())
	for _, old := range s.Store.Prune() {
		log.Debug("deleted an old build output", "build_id", old)
	}
	if s.Env.GitLFS {
		s.pruneLFS(log)
	}
	// Remove the old builds that BLD-5 kept, later.
	go func() {
		select {
		case <-ctx.Done():
		case <-time.After(61 * time.Second):
			s.Store.Prune()
		}
	}()
	return false
}

// redactDiags removes secrets from error messages (CFG-2).
func redactDiags(ds []build.Diagnostic, env *config.Env) {
	for i := range ds {
		ds[i].Message = redactErr(fmt.Errorf("%s", ds[i].Message), env)
	}
}

// LogDiagnostics writes one line for each error and each warning (LOG-3).
func LogDiagnostics(log *slog.Logger, res *build.Result) {
	for _, d := range res.Errors {
		log.Error(d.Code, diagArgs(d)...)
	}
	for _, d := range res.Warnings {
		log.Warn(d.Code, diagArgs(d)...)
	}
}

func diagArgs(d build.Diagnostic) []any {
	var a []any
	if d.Path != "" {
		a = append(a, "path", d.Path)
	}
	if d.Line > 0 {
		a = append(a, "line", d.Line)
	}
	return append(a, "msg", d.Message)
}

func nonNil(d []build.Diagnostic) []build.Diagnostic {
	if d == nil {
		return []build.Diagnostic{}
	}
	return d
}

// redactErr removes secrets from an error message (LOG-4, CFG-2).
func redactErr(err error, env *config.Env) string {
	msg := err.Error()
	for _, secret := range []string{env.RepoToken, env.SSHKeyPassphrase, env.WebhookSecret, env.AdminToken} {
		if len(secret) >= 4 {
			msg = strings.ReplaceAll(msg, secret, "***")
		}
	}
	return msg
}

// buildKey calculates the build key (section 14.1).
func (s *Service) buildKey(commit string) (string, error) {
	h := sha256.New()
	fmt.Fprintf(h, "commit\x00%s\x00version\x00%s\x00", commit, version.Version)
	e := s.Env
	for _, kv := range [][2]string{
		{"domain", e.Domain}, {"scheme", e.Scheme}, {"content_root", e.ContentRoot},
		{"home", e.HomeNote}, {"theme", e.ThemePath}, {"csp", fmt.Sprint(e.CSPSet, e.CSP)},
		{"strict", fmt.Sprint(e.Strict)}, {"depth", fmt.Sprint(e.GitDepth)},
		{"lfs", fmt.Sprint(e.GitLFS)}, {"lfs_url", e.LFSURL},
	} {
		fmt.Fprintf(h, "%s\x00%s\x00", kv[0], kv[1])
	}
	// The theme is outside the repository if its path is absolute.
	themePath := e.ThemePath
	if themePath == "" {
		if site, errs, _ := config.LoadSite(s.repoDir(), e); len(errs) == 0 {
			themePath = site.ThemePath
		}
	}
	if strings.HasPrefix(themePath, "/") {
		th, err := HashDir(themePath)
		if err != nil {
			// The build reports E-THEME. Use a key that does not agree with a build.
			th = "missing:" + err.Error()
		}
		fmt.Fprintf(h, "theme_hash\x00%s\x00", th)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// HashDir returns a hash of the paths and the contents of all regular files in a folder.
func HashDir(dir string) (string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(files)
	h := sha256.New()
	for _, p := range files {
		rel, _ := filepath.Rel(dir, p)
		f, err := os.Open(p)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00", filepath.ToSlash(rel))
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return "", err
		}
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
