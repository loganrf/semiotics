package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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
	"github.com/loganrf/semiotics/internal/lfs"
	"github.com/loganrf/semiotics/internal/server"
)

type flakySource struct {
	inner lfs.Source
	fail  atomic.Bool
	calls atomic.Int32
}

func (f *flakySource) Download(ctx context.Context, ptrs []lfs.Pointer, put func(lfs.Pointer, io.Reader) error) (map[string]string, error) {
	f.calls.Add(1)
	if f.fail.Load() {
		return nil, errors.New("LFS server: status 503")
	}
	return f.inner.Download(ctx, ptrs, put)
}

// TestServiceLFS checks that the service publishes LFS objects of a file://
// repository, and that E-LFS keeps the live build and starts a new try
// (LFS-10).
func TestServiceLFS(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git binary")
	}
	base := t.TempDir()
	src := filepath.Join(base, "src")
	os.MkdirAll(src, 0o755)
	data := []byte("PDF-OBJECT")
	sum := sha256.Sum256(data)
	oid := hex.EncodeToString(sum[:])
	os.WriteFile(filepath.Join(src, "index.md"), []byte("# Home\n\n[[doc.pdf]]\n"), 0o644)
	os.WriteFile(filepath.Join(src, "doc.pdf"), []byte(fmt.Sprintf(
		"version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", oid, len(data))), 0o644)
	git(t, src, "init", "-q", "-b", "main")
	git(t, src, "add", "-A")
	git(t, src, "commit", "-q", "-m", "one")
	obj := lfs.ObjectPath(filepath.Join(src, ".git", "lfs", "objects"), oid)
	os.MkdirAll(filepath.Dir(obj), 0o755)
	os.WriteFile(obj, data, 0o644)

	env := &config.Env{
		Domain: "example.com", Scheme: "https", RepoURL: "file://" + src, Branch: "main",
		HostKeyCheck: "accept-new", Retention: 2, DataDir: filepath.Join(base, "data"),
		Debounce: 50 * time.Millisecond, GitLFS: true,
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := build.NewStore(filepath.Join(env.DataDir, "builds"), env.Retention)
	if err != nil {
		t.Fatal(err)
	}
	srv := &server.Server{Env: env, Log: log, Store: st}
	svc := New(env, log, st, srv)
	flaky := &flakySource{inner: lfs.LocalSourceFor(src)}
	flaky.fail.Store(true)
	svc.LFSSource = flaky
	svc.RetryDelays = []time.Duration{100 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go svc.Run(ctx)

	waitFor(t, "E-LFS and a new try", func() bool {
		lb := svc.Status().LastBuild
		return lb != nil && lb.Result == "error" && flaky.calls.Load() >= 2
	})
	if srv.Live() != nil {
		t.Fatal("a build is live after E-LFS")
	}
	flaky.fail.Store(false)
	waitFor(t, "live build", func() bool { return srv.Live() != nil })
	got, err := os.ReadFile(filepath.Join(srv.Live().Dir, build.SiteDir, "doc.pdf"))
	if err != nil || string(got) != string(data) {
		t.Fatalf("doc.pdf: %q %v", got, err)
	}
	if _, err := os.Stat(lfs.ObjectPath(filepath.Join(env.DataDir, "lfs", "objects"), oid)); err != nil {
		t.Error("the object is not in /data/lfs (LFS-9)")
	}
}
