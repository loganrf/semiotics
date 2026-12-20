package main

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestCLI(t *testing.T) {
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "index.md"), []byte("# Home\n\nSee [[Missing]].\n"), 0o644)
	os.WriteFile(filepath.Join(src, "a.md"), []byte("A\n"), 0o644)
	out := filepath.Join(t.TempDir(), "out")
	// A port that is in use.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	busy := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)

	cases := []struct {
		args []string
		code int
	}{
		{[]string{"version"}, 0},
		{[]string{"nope"}, 2},
		{[]string{"preview"}, 2},
		{[]string{"preview", "--source", filepath.Join(src, "missing")}, 2},
		{[]string{"preview", "--source", src, "--port", "70000"}, 2},
		{[]string{"preview", "--source", src, "--nope"}, 2},
		{[]string{"preview", "--source", src, "--host", "127.0.0.1", "--port", busy}, 2}, // PREV-7
		{[]string{"check"}, 2},
		{[]string{"check", "--source", filepath.Join(src, "missing")}, 2},
		{[]string{"build", "--source", src}, 2},
		{[]string{"check", "--source", src}, 0},
		{[]string{"check", "--source", src, "--strict"}, 1},
		{[]string{"check", "--source", src, "--nope"}, 2}, // AT-14: an unknown option
		{[]string{"build", "--source", src, "--out", out, "--domain", "notes.example.com"}, 0},
		{[]string{"build", "--source", src, "--out", out}, 0}, // the folder of an earlier build
		{[]string{"build", "--source", src, "--out", src}, 2}, // the output contains the source
	}
	for _, c := range cases {
		var o, e bytes.Buffer
		if got := run(c.args, &o, &e); got != c.code {
			t.Errorf("semiotics %s: exit %d, want %d\n%s", strings.Join(c.args, " "), got, c.code, e.String())
		}
	}
	if _, err := os.Stat(filepath.Join(out, "site", "a", "index.html")); err != nil {
		t.Fatalf("build output: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "manifest.json")); err != nil {
		t.Fatalf("manifest: %v", err)
	}

	// A folder with other files is not used as the output.
	other := t.TempDir()
	os.WriteFile(filepath.Join(other, "keep.txt"), []byte("x"), 0o644)
	var o, e bytes.Buffer
	if got := run([]string{"build", "--source", src, "--out", other}, &o, &e); got != 2 {
		t.Fatalf("build into a folder with other files: exit %d", got)
	}
	if _, err := os.Stat(filepath.Join(other, "keep.txt")); err != nil {
		t.Fatalf("keep.txt was deleted")
	}

	// A configuration error gives exit code 2.
	t.Setenv("SEMIOTICS_POLL_INTERVAL", "1s")
	if got := run([]string{"check", "--source", src}, &o, &e); got != 2 {
		t.Fatalf("check with a configuration error: exit %d", got)
	}
}
