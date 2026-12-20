package gitsync

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func run(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commit(t *testing.T, dir, date, msg string, files map[string]string) string {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if body == "" {
			os.Remove(p)
			continue
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run(t, dir, nil, "add", "-A")
	env := []string{"GIT_AUTHOR_DATE=" + date, "GIT_COMMITTER_DATE=" + date}
	run(t, dir, env, "commit", "-q", "-m", msg)
	return run(t, dir, nil, "rev-parse", "HEAD")
}

func TestSyncAndDates(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git binary")
	}
	ctx := context.Background()
	base := t.TempDir()
	src := filepath.Join(base, "src")
	os.MkdirAll(src, 0o755)
	run(t, src, nil, "init", "-q", "-b", "main")
	c1 := commit(t, src, "2024-01-01T10:00:00Z", "one", map[string]string{"a.md": "A1", "b.md": "B1"})
	_ = c1
	c2 := commit(t, src, "2024-02-01T10:00:00Z", "two", map[string]string{"a.md": "A2"})

	work := filepath.Join(base, "repo")
	o := Options{URL: "file://" + src, Branch: "main", Dir: work}
	res, err := Sync(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Cloned || res.Commit != c2 {
		t.Fatalf("first sync = %+v, want clone at %s", res, c2)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "a.md")); string(b) != "A2" {
		t.Fatalf("a.md = %q", b)
	}

	d := NewDates()
	if err := d.Update(ctx, work); err != nil {
		t.Fatal(err)
	}
	cr, up := d.Lookup("a.md")
	if cr.UTC().Format("2006-01") != "2024-01" || up.UTC().Format("2006-01") != "2024-02" {
		t.Fatalf("a.md dates = %v %v", cr, up)
	}
	cr, up = d.Lookup("b.md")
	if !cr.Equal(up) || cr.UTC().Format("2006-01") != "2024-01" {
		t.Fatalf("b.md dates = %v %v", cr, up)
	}

	// A file that Git does not track is removed (SYNC-5 step 4).
	os.WriteFile(filepath.Join(work, "junk.md"), []byte("x"), 0o644)
	c3 := commit(t, src, "2024-03-01T10:00:00Z", "three", map[string]string{"c.md": "C"})
	res, err = Sync(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Cloned || res.Commit != c3 {
		t.Fatalf("second sync = %+v, want fetch at %s", res, c3)
	}
	if _, err := os.Stat(filepath.Join(work, "junk.md")); !os.IsNotExist(err) {
		t.Fatalf("junk.md was not removed")
	}
	if err := d.Update(ctx, work); err != nil {
		t.Fatal(err)
	}
	if cr, _ := d.Lookup("c.md"); cr.UTC().Format("2006-01") != "2024-03" {
		t.Fatalf("c.md created = %v after an update", cr)
	}
	if cr, _ := d.Lookup("a.md"); cr.UTC().Format("2006-01") != "2024-01" {
		t.Fatalf("a.md created = %v after an update", cr)
	}

	// A force-push replaces the history (SYNC-6, AT-09).
	run(t, src, nil, "reset", "-q", "--hard", c1)
	c4 := commit(t, src, "2024-04-01T10:00:00Z", "four", map[string]string{"d.md": "D"})
	res, err = Sync(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Commit != c4 {
		t.Fatalf("sync after force-push = %s, want %s", res.Commit, c4)
	}
	if _, err := os.Stat(filepath.Join(work, "c.md")); !os.IsNotExist(err) {
		t.Fatalf("c.md is still in the working tree after a force-push")
	}
	if b, _ := os.ReadFile(filepath.Join(work, "a.md")); string(b) != "A1" {
		t.Fatalf("a.md = %q after a force-push", b)
	}
	if err := d.Update(ctx, work); err != nil {
		t.Fatal(err)
	}
	if cr, up := d.Lookup("a.md"); !cr.Equal(up) {
		t.Fatalf("a.md dates after a force-push = %v %v, want one commit", cr, up)
	}
	if cr, _ := d.Lookup("c.md"); !cr.IsZero() {
		t.Fatalf("c.md has a date after a force-push")
	}

	// A different URL makes a new clone (SYNC-5 step 1).
	src2 := filepath.Join(base, "src2")
	os.MkdirAll(src2, 0o755)
	run(t, src2, nil, "init", "-q", "-b", "main")
	c5 := commit(t, src2, "2024-05-01T10:00:00Z", "other", map[string]string{"z.md": "Z"})
	o.URL = "file://" + src2
	res, err = Sync(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Cloned || res.Commit != c5 {
		t.Fatalf("sync of a new URL = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(work, "a.md")); !os.IsNotExist(err) {
		t.Fatalf("a.md is still there after a new clone")
	}

	// A branch that does not exist gives an error, and the working tree stays.
	o.Branch = "nope"
	if _, err := Sync(ctx, o); err == nil {
		t.Fatalf("sync of a missing branch did not fail")
	}
	if _, err := os.Stat(filepath.Join(work, "z.md")); err != nil {
		t.Fatalf("z.md is gone after a failed sync: %v", err)
	}
}

// TestFileWithoutGitBinary makes sure that a file:// URL works in a container
// without the git binary.
func TestFileWithoutGitBinary(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git binary to make the test repository")
	}
	src := t.TempDir()
	run(t, src, nil, "init", "-q", "-b", "main")
	c := commit(t, src, "2024-01-01T10:00:00Z", "one", map[string]string{"a.md": "A"})
	t.Setenv("PATH", "")
	work := filepath.Join(t.TempDir(), "repo")
	res, err := Sync(context.Background(), Options{URL: "file://" + src, Dir: work})
	if err != nil {
		t.Fatal(err)
	}
	if res.Commit != c || res.Branch != "main" {
		t.Fatalf("sync = %+v", res)
	}
	res, err = Sync(context.Background(), Options{URL: "file://" + src, Dir: work})
	if err != nil || res.Cloned {
		t.Fatalf("second sync = %+v, %v", res, err)
	}
}

func TestDatesSubfolder(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git binary")
	}
	src := t.TempDir()
	run(t, src, nil, "init", "-q", "-b", "main")
	commit(t, src, "2023-06-01T10:00:00Z", "one", map[string]string{"notes/n.md": "N"})
	d := NewDates()
	if err := d.Update(context.Background(), filepath.Join(src, "notes")); err != nil {
		t.Fatal(err)
	}
	cr, _ := d.Lookup("n.md")
	if cr.UTC().Format("2006-01-02") != "2023-06-01" {
		t.Fatalf("n.md created = %v", cr)
	}
	_ = time.Now
}

func TestCheckKeyType(t *testing.T) {
	for _, c := range []struct {
		bits int
		ok   bool
	}{{2048, false}, {3072, true}} {
		k, err := rsa.GenerateKey(rand.Reader, c.bits)
		if err != nil {
			t.Fatal(err)
		}
		pub, _ := ssh.NewPublicKey(&k.PublicKey)
		if err := checkKeyType(pub); (err == nil) != c.ok {
			t.Errorf("RSA %d bits: err = %v", c.bits, err)
		}
	}
	_, edPriv, _ := ed25519.GenerateKey(rand.Reader)
	pub, _ := ssh.NewPublicKey(edPriv.Public())
	if err := checkKeyType(pub); err != nil {
		t.Errorf("Ed25519: %v", err)
	}
}

func TestIsSSH(t *testing.T) {
	for u, want := range map[string]bool{
		"git@github.com:a/b.git":     true,
		"ssh://git@host:2222/a/b":    true,
		"https://github.com/a/b.git": false,
		"file:///tmp/x":              false,
		"/tmp/x":                     false,
	} {
		if isSSH(u) != want {
			t.Errorf("isSSH(%q) = %v", u, !want)
		}
	}
}
