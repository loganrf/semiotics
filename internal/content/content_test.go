package content

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/loganrf/semiotics/internal/config"
)

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSplitFrontmatter(t *testing.T) {
	fm, body, line, has := SplitFrontmatter([]byte("---\na: 1\nb: 2\n---\n# Hi\n"))
	if !has || string(fm) != "a: 1\nb: 2\n" || string(body) != "# Hi\n" || line != 5 {
		t.Fatalf("got %q %q %d %v", fm, body, line, has)
	}
	_, body, line, has = SplitFrontmatter([]byte("---\nno end\n"))
	if has || line != 1 || string(body) != "---\nno end\n" {
		t.Fatalf("unclosed: %q %d %v", body, line, has)
	}
}

func TestScanAndPublish(t *testing.T) {
	root := t.TempDir()
	write(t, root, "Home.md", "---\ntitle: Start\ntags: [a, '#b']\ncreated: 2024-03-01\n---\nHello")
	write(t, root, "Private/secret.md", "secret")
	write(t, root, "Drafts/d.md", "---\npublish: false\n---\nx")
	write(t, root, "bad.md", "---\ntitle: [unclosed\n---\nx")
	write(t, root, "badpub.md", "---\npublish: maybe\n---\nx")
	write(t, root, ".obsidian/app.json", "{}")
	write(t, root, "img/a.png", "png")
	write(t, root, "board.canvas", "{}")
	write(t, root, "big.lfs", "version https://git-lfs.github.com/spec/v1\noid sha256:abc\n")
	write(t, root, "semiotics.yml", "")
	os.Symlink("/etc/passwd", filepath.Join(root, "link.md"))

	cfg := config.DefaultSite()
	cfg.PublishExclude = []string{"Private/"}
	tz, _ := time.LoadLocation("America/New_York")
	cfg.Timezone = tz
	v, err := Scan(root, cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := v.ReadNotes(cfg); err != nil {
		t.Fatal(err)
	}
	pub := map[string]bool{}
	for _, n := range v.Notes {
		pub[n.Path] = n.Published
	}
	want := map[string]bool{"Home.md": true, "Drafts/d.md": false, "bad.md": false, "badpub.md": false}
	for k, w := range want {
		if pub[k] != w {
			t.Errorf("%s published = %v, want %v", k, pub[k], w)
		}
	}
	if _, ok := pub["Private/secret.md"]; ok {
		t.Error("excluded note was read")
	}
	if len(v.Hidden) != 1 || v.Hidden[0] != "Private/secret.md" {
		t.Errorf("hidden = %v", v.Hidden)
	}
	if len(v.Attachments) != 1 || v.Attachments[0].Path != "img/a.png" {
		t.Errorf("attachments = %v", v.Attachments)
	}
	codes := map[string]int{}
	for _, w := range v.Warnings {
		codes[w.Code]++
	}
	for _, c := range []string{"W-SYMLINK", "W-LFS", "W-FRONTMATTER", "W-PROPERTY"} {
		if codes[c] != 1 {
			t.Errorf("warning %s count = %d (all: %v)", c, codes[c], v.Warnings)
		}
	}
	home := v.Notes[1]
	if home.Path != "Home.md" {
		t.Fatalf("order: %s", home.Path)
	}
	if home.Props.Title != "Start" || strings.Join(home.Props.Tags, ",") != "a,b" {
		t.Errorf("props = %+v", home.Props)
	}
	if home.Props.Created.Location().String() != "America/New_York" || home.Props.Created.Day() != 1 {
		t.Errorf("created = %v", home.Props.Created)
	}
	if string(home.Body) != "Hello" || home.BodyLine != 6 {
		t.Errorf("body = %q line %d", home.Body, home.BodyLine)
	}
	for _, w := range v.Warnings {
		if w.Code == "W-FRONTMATTER" && w.Line != 2 {
			t.Errorf("frontmatter warning line = %d", w.Line)
		}
	}
}

func TestOptIn(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.md", "---\npublish: true\n---\n")
	write(t, root, "b.md", "x")
	write(t, root, "blog/c.md", "x")
	write(t, root, "blog/d.md", "---\npublish: false\n---\n")
	cfg := config.DefaultSite()
	cfg.PublishMode = "opt-in"
	cfg.PublishInclude = []string{"blog/**"}
	v, _ := Scan(root, cfg, "")
	v.ReadNotes(cfg)
	got := ""
	for _, n := range v.Notes {
		if n.Published {
			got += n.Path + " "
		}
	}
	if got != "a.md blog/c.md " {
		t.Fatalf("published = %q", got)
	}
}
