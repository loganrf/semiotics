package build

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loganrf/semiotics/internal/config"
	"github.com/loganrf/semiotics/internal/lfs"
)

// lfsObject writes an object to the LFS store of a working tree and a
// pointer file to rel. It returns the OID.
func lfsObject(t *testing.T, repo, rel string, data []byte, store bool) string {
	t.Helper()
	sum := sha256.Sum256(data)
	oid := hex.EncodeToString(sum[:])
	if store {
		p := lfs.ObjectPath(filepath.Join(repo, ".git", "lfs", "objects"), oid)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(t, repo, rel, fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", oid, len(data)))
	return oid
}

// countingSource records the objects that the build asks for.
type countingSource struct {
	inner lfs.Source
	asked map[string]bool
}

func (c *countingSource) Download(ctx context.Context, ptrs []lfs.Pointer, put func(lfs.Pointer, io.Reader) error) (map[string]string, error) {
	for _, p := range ptrs {
		c.asked[p.OID] = true
	}
	return c.inner.Download(ctx, ptrs, put)
}

type failingSource struct{}

func (failingSource) Download(context.Context, []lfs.Pointer, func(lfs.Pointer, io.Reader) error) (map[string]string, error) {
	return nil, fmt.Errorf("LFS server: status 503")
}

// TestLFS checks LFS-1, LFS-7, LFS-9, LFS-10, and SYNC-9.
func TestLFS(t *testing.T) {
	repo := t.TempDir()
	webp := []byte("RIFF\x16\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x00\x00\x00\x00\x8f\x01\x00\x2b\x01\x00")
	used := lfsObject(t, repo, "Assets/photo.webp", webp, true)
	unused := lfsObject(t, repo, "Assets/private.png", []byte("PRIVATE-7F3A"), true)
	lfsObject(t, repo, "Assets/missing.pdf", []byte("not pushed"), false)
	// An object that does not agree with its pointer.
	bad := lfsObject(t, repo, "Assets/bad.png", []byte("good"), false)
	badPath := lfs.ObjectPath(filepath.Join(repo, ".git", "lfs", "objects"), bad)
	os.MkdirAll(filepath.Dir(badPath), 0o755)
	os.WriteFile(badPath, []byte("evil"), 0o644)
	lfsObject(t, repo, "LFS note.md", []byte("# In LFS\n\nText of the LFS note.\n"), true)
	write(t, repo, "Note.md", "A ![[photo.webp]]\n\nB [[missing.pdf]]\n\nC ![[bad.png]]\n\nD [[LFS note]]\n")

	store := &lfs.Store{Dir: t.TempDir()}
	src := &countingSource{inner: lfs.LocalSourceFor(repo), asked: map[string]bool{}}
	env := &config.Env{Domain: "notes.example.com", Scheme: "https", ThemePath: testTheme(t)}
	out := t.TempDir()
	res := Run(Input{RepoRoot: repo, Env: env, BuildID: "test", OutDir: out, Write: true,
		LFS: &lfs.Fetcher{Store: store, Source: src}})
	if !res.OK() {
		t.Fatal(res.Errors)
	}
	page := readOut(t, out, "/note/index.html")
	if !strings.Contains(page, `<img src="/assets/photo.webp" alt="" width="400" height="300"`) {
		t.Errorf("image of an LFS object has no size:\n%s", page)
	}
	if got := readOut(t, out, "/assets/photo.webp"); got != string(webp) {
		t.Errorf("the published file is not the LFS object: %q", got)
	}
	if !strings.Contains(readOut(t, out, "/lfs-note/index.html"), "Text of the LFS note.") {
		t.Error("the note in LFS is not published")
	}
	if src.asked[unused] {
		t.Error("the build asked for the object of an attachment that it does not publish (LFS-1)")
	}
	if !src.asked[used] {
		t.Error("the build did not ask for the used object")
	}
	for _, p := range []string{"assets/missing.pdf", "assets/bad.png", "assets/private.png"} {
		if _, err := os.Stat(filepath.Join(out, SiteDir, p)); err == nil {
			t.Errorf("%s is published", p)
		}
	}
	if n := codes(res.Warnings)["W-LFS"]; n != 2 {
		t.Errorf("W-LFS: got %d, want 2: %v", n, res.Warnings)
	}
	if strings.Contains(page, `href="/assets/missing.pdf"`) {
		t.Error("a link to a file without an object is a link")
	}
	if _, ok := store.Lookup(lfs.Pointer{OID: bad, Size: 4}); ok {
		t.Error("the store keeps an object with an incorrect hash (LFS-7)")
	}
	if len(res.Manifest.LFSObjects) != 2 {
		t.Errorf("manifest LFS objects: %v", res.Manifest.LFSObjects)
	}

	// The second build gets no object again (LFS-9).
	src.asked = map[string]bool{}
	res = Run(Input{RepoRoot: repo, Env: env, BuildID: "test2", OutDir: t.TempDir(), Write: true,
		LFS: &lfs.Fetcher{Store: store, Source: src}})
	if !res.OK() || res.LFSDownloaded != 0 || src.asked[used] {
		t.Errorf("second build: ok=%v downloaded=%d asked=%v", res.OK(), res.LFSDownloaded, src.asked)
	}

	// LFS-10: a server that is not available fails the build.
	res = Run(Input{RepoRoot: repo, Env: env, BuildID: "test3", OutDir: t.TempDir(), Write: true,
		LFS: &lfs.Fetcher{Store: &lfs.Store{Dir: t.TempDir()}, Source: failingSource{}}})
	if codes(res.Errors)["E-LFS"] != 1 {
		t.Errorf("errors: %v", res.Errors)
	}

	// SYNC-9: with Git LFS off, a pointer is not published.
	res, out = runBuild(t, repo, &config.Env{Domain: "notes.example.com", Scheme: "https"})
	if !res.OK() {
		t.Fatal(res.Errors)
	}
	if _, err := os.Stat(filepath.Join(out, SiteDir, "assets", "photo.webp")); err == nil {
		t.Error("a pointer file is published with Git LFS off")
	}

	// LFS-11: the local fetcher reads .git/lfs/objects in place.
	res = Run(Input{RepoRoot: repo, Env: env, BuildID: "test4", OutDir: t.TempDir(), Write: true,
		LFS: lfs.LocalFetcher(repo)})
	if !res.OK() || codes(res.Warnings)["W-LFS"] != 2 {
		t.Errorf("local fetcher: %v %v", res.Errors, res.Warnings)
	}
}
