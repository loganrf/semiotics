package build

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/loganrf/semiotics/internal/config"
)

var buildTimeRE = regexp.MustCompile(`(?m)^  <updated>.*</updated>$`)

// siteFiles reads all files of a site folder.
func siteFiles(t *testing.T, out string) map[string][]byte {
	t.Helper()
	m := map[string][]byte{}
	root := filepath.Join(out, SiteDir)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			rel, _ := filepath.Rel(root, p)
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			m[filepath.ToSlash(rel)] = data
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestIncrementalEqualsFull checks INC-1 to INC-8 (AT-29): after each
// change, the incremental build and a full build make the same site.
func TestIncrementalEqualsFull(t *testing.T) {
	repo := t.TempDir()
	webp := func(w, h int) string {
		return "RIFF\x16\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x00\x00\x00\x00" +
			string([]byte{byte(w - 1), byte((w - 1) >> 8), 0, byte(h - 1), byte((h - 1) >> 8), 0})
	}
	write(t, repo, "index.md", "# Home\n\nSee [[Ideas]], [[Ideas#Plan]], and [[Ideas#^b1]].\n\n![[Ideas#Plan]]\n")
	write(t, repo, "Projects/Ideas.md", "---\ntags: [idea]\n---\n# Ideas\n\n## Plan\n\nThe plan. ^b1\n\n#topic\n")
	write(t, repo, "Projects/Other.md", "Link to [[Old name]] and ![[pic.webp]] and [[Missing]].\n")
	write(t, repo, "Archive/Ideas.md", "Archived.\n")
	write(t, repo, "Assets/pic.webp", webp(400, 300))

	steps := []struct {
		name string
		do   func()
	}{
		{"first build", func() {}},
		{"no change", func() {}},
		{"edit a note body", func() { write(t, repo, "Projects/Other.md", "Changed. [[Old name]] ![[pic.webp]] [[Missing]]\n") }},
		{"add an alias", func() {
			write(t, repo, "Archive/Ideas.md", "---\naliases: [Old name]\n---\nArchived.\n")
		}},
		{"rename the heading", func() {
			write(t, repo, "Projects/Ideas.md", "---\ntags: [idea]\n---\n# Ideas\n\n## Roadmap\n\nThe plan. ^b1\n\n#topic\n")
		}},
		{"remove the block ID", func() {
			write(t, repo, "Projects/Ideas.md", "---\ntags: [idea]\n---\n# Ideas\n\n## Plan\n\nThe plan.\n\n#topic\n")
		}},
		{"add the missing note", func() { write(t, repo, "Missing.md", "Now it exists.\n") }},
		{"change the image", func() { write(t, repo, "Assets/pic.webp", webp(200, 100)) }},
		{"delete a note", func() { os.Remove(filepath.Join(repo, "Archive/Ideas.md")) }},
		{"unpublish a note", func() { write(t, repo, "Missing.md", "---\npublish: false\n---\nHidden.\n") }},
		{"change the title of a target", func() {
			write(t, repo, "Projects/Ideas.md", "---\ntitle: Big ideas\ntags: [idea]\n---\n# Ideas\n\n## Plan\n\nThe plan. ^b1\n\n#topic\n")
		}},
		{"change semiotics.yml", func() { write(t, repo, "semiotics.yml", "urls:\n  lowercase: false\n") }},
		{"change markdown options", func() {
			write(t, repo, "semiotics.yml", "urls:\n  lowercase: false\nmarkdown:\n  hard_line_breaks: false\n")
		}},
		{"rename a folder", func() {
			os.Rename(filepath.Join(repo, "Projects"), filepath.Join(repo, "Work"))
		}},
	}
	env := &config.Env{Domain: "notes.example.com", Scheme: "https"}
	cache := &DirCache{Dir: t.TempDir()}
	prev := ""
	for i, st := range steps {
		st.do()
		id := fmt.Sprintf("b%02d", i)
		fullOut := t.TempDir()
		full := Run(Input{RepoRoot: repo, Env: env, BuildID: id, OutDir: fullOut, Write: true, NoCompress: true})
		incOut := t.TempDir()
		inc := Run(Input{RepoRoot: repo, Env: env, BuildID: id, OutDir: incOut, Write: true,
			RenderCache: cache, FullBuild: i == 0, Previous: prev, NoCompress: true})
		if !full.OK() || !inc.OK() {
			t.Fatalf("%s: %v %v", st.name, full.Errors, inc.Errors)
		}
		fullFiles, b := siteFiles(t, fullOut), siteFiles(t, incOut)
		if len(fullFiles) != len(b) {
			t.Errorf("%s: %d files in the full build, %d in the incremental build", st.name, len(fullFiles), len(b))
		}
		for p, data := range fullFiles {
			if p == "feed.xml" {
				// A feed without dates has the build time (FEED-2).
				data, b[p] = buildTimeRE.ReplaceAll(data, nil), buildTimeRE.ReplaceAll(b[p], nil)
			}
			if !bytes.Equal(data, b[p]) {
				t.Errorf("%s: %s differs:\nfull: %s\nincremental: %s", st.name, p, data, b[p])
			}
		}
		if len(full.Warnings) != len(inc.Warnings) {
			t.Errorf("%s: warnings: full %v, incremental %v", st.name, full.Warnings, inc.Warnings)
		}
		if st.name == "no change" && inc.NotesRendered != 0 {
			t.Errorf("no change: %d notes rendered again", inc.NotesRendered)
		}
		if st.name == "edit a note body" && inc.NotesRendered != 1 {
			t.Errorf("edit a note body: %d notes rendered again, want 1", inc.NotesRendered)
		}
		prev = incOut
	}
}

// TestCacheDamaged checks INC-7: a damaged entry gives a new render.
func TestCacheDamaged(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "index.md", "Hello [[Other]].\n")
	write(t, repo, "Other.md", "Other.\n")
	cache := &DirCache{Dir: t.TempDir()}
	env := &config.Env{Domain: "notes.example.com", Scheme: "https", ThemePath: testTheme(t)}
	res := Run(Input{RepoRoot: repo, Env: env, BuildID: "a", OutDir: t.TempDir(), Write: true, RenderCache: cache})
	if !res.OK() || res.NotesRendered != 2 {
		t.Fatalf("%v rendered=%d", res.Errors, res.NotesRendered)
	}
	filepath.WalkDir(cache.Dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			os.WriteFile(p, []byte("damaged"), 0o644)
		}
		return nil
	})
	out := t.TempDir()
	res = Run(Input{RepoRoot: repo, Env: env, BuildID: "b", OutDir: out, Write: true, RenderCache: cache})
	if !res.OK() || res.NotesRendered != 2 || res.Type != "incremental" {
		t.Fatalf("%v rendered=%d type=%s", res.Errors, res.NotesRendered, res.Type)
	}
	if !bytes.Contains([]byte(readOut(t, out, "/index.html")), []byte(`href="/other/"`)) {
		t.Error("the page is not correct after a damaged cache")
	}
	res = Run(Input{RepoRoot: repo, Env: env, BuildID: "c", OutDir: t.TempDir(), Write: true, RenderCache: cache})
	if res.NotesCached != 2 {
		t.Errorf("the cache is not repaired: cached=%d", res.NotesCached)
	}
}
