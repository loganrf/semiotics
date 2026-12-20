package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loganrf/semiotics/internal/build"
	"github.com/loganrf/semiotics/internal/config"
	"github.com/loganrf/semiotics/internal/gitsync"
	"github.com/loganrf/semiotics/internal/server"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if f() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout: %s", what)
}

func TestService(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git binary")
	}
	base := t.TempDir()
	src := filepath.Join(base, "src")
	os.MkdirAll(src, 0o755)
	os.WriteFile(filepath.Join(src, "index.md"), []byte("# Home\n\nHello.\n"), 0o644)
	git(t, src, "init", "-q", "-b", "main")
	git(t, src, "add", "-A")
	git(t, src, "commit", "-q", "-m", "one")

	env := &config.Env{
		Domain: "example.com", Scheme: "https", RepoURL: "file://" + src, Branch: "main",
		HostKeyCheck: "accept-new", Retention: 3, DataDir: filepath.Join(base, "data"),
		Debounce: 50 * time.Millisecond,
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := build.NewStore(filepath.Join(env.DataDir, "builds"), env.Retention)
	if err != nil {
		t.Fatal(err)
	}
	srv := &server.Server{Env: env, Log: log, Store: st}
	svc := New(env, log, st, srv)
	var syncs atomic.Int32
	var failSync atomic.Bool
	svc.Sync = func(ctx context.Context, o gitsync.Options) (gitsync.Result, error) {
		syncs.Add(1)
		if failSync.Load() {
			return gitsync.Result{}, errors.New("host not found")
		}
		return gitsync.Sync(ctx, o)
	}
	svc.RetryDelays = []time.Duration{100 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { svc.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	// Start trigger: the first build becomes live.
	waitFor(t, "first build", func() bool { return srv.Live() != nil })
	first := srv.Live().ID
	if svc.Branch() != "main" {
		t.Fatalf("branch = %q", svc.Branch())
	}

	// BLD-1: no change, no build.
	svc.Trigger("poll", false)
	waitFor(t, "second sync", func() bool { return syncs.Load() == 2 && svc.Status().State == "idle" })
	if srv.Live().ID != first {
		t.Fatalf("a build ran without a change")
	}

	// TRIG-2, TRIG-3: many triggers make one job.
	os.WriteFile(filepath.Join(src, "b.md"), []byte("B\n"), 0o644)
	git(t, src, "add", "-A")
	git(t, src, "commit", "-q", "-m", "two")
	n := syncs.Load()
	for i := 0; i < 5; i++ {
		svc.Trigger("webhook", false)
	}
	waitFor(t, "build after a commit", func() bool { return srv.Live().ID != first })
	time.Sleep(200 * time.Millisecond)
	if got := syncs.Load() - n; got != 1 {
		t.Fatalf("5 triggers made %d syncs, want 1", got)
	}
	second := srv.Live().ID
	if _, ok := srv.Live().Manifest.Files["/b/index.html"]; !ok {
		t.Fatalf("the new note is not in the live build")
	}

	// TRIG-4: a forced trigger builds also without a change.
	svc.Trigger("signal", true)
	waitFor(t, "forced build", func() bool { return srv.Live().ID != second })

	// SYNC-10, SYNC-11: a failed sync keeps the live build and starts the retry sequence.
	live := srv.Live().ID
	failSync.Store(true)
	n = syncs.Load()
	svc.Trigger("poll", false)
	waitFor(t, "retries", func() bool { return syncs.Load()-n >= 3 })
	if srv.Live().ID != live {
		t.Fatalf("the live build changed after a failed sync")
	}
	if s := svc.Status(); s.LastSync == nil || s.LastSync.Result != "error" {
		t.Fatalf("last sync = %+v", s.LastSync)
	}
	failSync.Store(false)
	waitFor(t, "sync after the fault", func() bool { return svc.Status().LastSync.Result == "ok" })
	n = syncs.Load()
	time.Sleep(400 * time.Millisecond)
	if syncs.Load() != n {
		t.Fatalf("the retry sequence did not stop after a successful sync")
	}
	if got := len(st.List()); got > env.Retention+2 {
		t.Fatalf("%d build outputs are kept", got)
	}
}

func TestBuildKeyThemeHash(t *testing.T) {
	theme := t.TempDir()
	os.WriteFile(filepath.Join(theme, "theme.yml"), []byte("name: x\n"), 0o644)
	env := &config.Env{Domain: "example.com", Scheme: "https", ThemePath: theme, DataDir: t.TempDir()}
	s := &Service{Env: env}
	k1, _ := s.buildKey("abc")
	k2, _ := s.buildKey("abc")
	if k1 != k2 {
		t.Fatalf("the build key is not stable")
	}
	os.WriteFile(filepath.Join(theme, "theme.yml"), []byte("name: y\n"), 0o644)
	if k3, _ := s.buildKey("abc"); k3 == k1 {
		t.Fatalf("a theme change did not change the build key")
	}
	if k4, _ := s.buildKey("abd"); k4 == k1 {
		t.Fatalf("a commit change did not change the build key")
	}
}
