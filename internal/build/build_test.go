package build

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loganrf/semiotics/internal/config"
)

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// testTheme writes a minimal theme that shows the data the tests check.
func testTheme(t *testing.T) string {
	dir := t.TempDir()
	write(t, dir, "templates/base.html", `<!DOCTYPE html><title>{{ .Page.Title }}</title>{{ template "main" . }}`)
	write(t, dir, "templates/note.html", `{{ define "main" }}<main>{{ .Page.Content }}</main>`+
		`<ul class="tags">{{ range .Page.Tags }}<li>{{ .Name }}</li>{{ end }}</ul>`+
		`<ul class="backlinks">{{ range .Page.Backlinks }}<li>{{ .URL }}</li>{{ end }}</ul>{{ end }}`)
	write(t, dir, "templates/home.html", `{{ define "main" }}<main>{{ .Page.Content }}</main>{{ end }}`)
	write(t, dir, "templates/folder.html", `{{ define "main" }}<main>{{ .Page.Content }}</main><ul>{{ range .Page.Folder.Notes }}<li>{{ .URL }}</li>{{ end }}</ul>{{ end }}`)
	write(t, dir, "templates/tag.html", `{{ define "main" }}{{ range .Page.Tag.Pages }}<li>{{ .URL }}</li>{{ end }}{{ end }}`)
	write(t, dir, "templates/tags.html", `{{ define "main" }}{{ range .Site.Tags }}<li>{{ .Name }} {{ .Count }}</li>{{ end }}{{ end }}`)
	write(t, dir, "templates/404.html", `{{ define "main" }}not found{{ end }}`)
	return dir
}

func runBuild(t *testing.T, repo string, env *config.Env) (*Result, string) {
	t.Helper()
	out := t.TempDir()
	if env == nil {
		env = &config.Env{Domain: "notes.example.com", Scheme: "https"}
	}
	if env.ThemePath == "" {
		env.ThemePath = testTheme(t)
	}
	res := Run(Input{RepoRoot: repo, Env: env, BuildID: "test", OutDir: out, Write: true})
	return res, out
}

func readOut(t *testing.T, out, urlPath string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(out, SiteDir, filepath.FromSlash(strings.TrimPrefix(urlPath, "/"))))
	if err != nil {
		t.Fatalf("read %s: %v", urlPath, err)
	}
	return string(b)
}

func codes(ds []Diagnostic) map[string]int {
	m := map[string]int{}
	for _, d := range ds {
		m[d.Code]++
	}
	return m
}

// TestLinkExamples checks the examples of spec section 19.6 (AT-06).
func TestLinkExamples(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "Home.md", "# Home\n\n## Start here\n\n[[Ideas]]\n")
	write(t, repo, "Projects/semiotics.md", strings.Join([]string{
		"A [[Ideas]]", "B [[Archive/Ideas]]", "C [[Home#Start here]]", "D ![[diagram.png]]",
		"E [[Old ideas]]", "F [[Roadmap]]", "G [text](../Home.md)",
	}, "\n\n"))
	write(t, repo, "Projects/Ideas.md", "p ideas")
	write(t, repo, "Archive/Ideas.md", "---\naliases: [Old ideas]\n---\na ideas")
	write(t, repo, "Assets/diagram.png", "png")
	res, out := runBuild(t, repo, nil)
	if !res.OK() {
		t.Fatal(res.Errors)
	}
	page := readOut(t, out, "/projects/semiotics/index.html")
	for _, want := range []string{
		`A <a href="/projects/ideas/" class="internal-link">Ideas</a>`,
		`B <a href="/archive/ideas/" class="internal-link">Archive/Ideas</a>`,
		`C <a href="/#start-here" class="internal-link">Home &gt; Start here</a>`,
		`D <img src="/assets/diagram.png"`,
		`E <a href="/archive/ideas/" class="internal-link">Old ideas</a>`,
		`F <span class="internal-link is-unresolved">Roadmap</span>`,
		`G <a href="/" class="internal-link">text</a>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("semiotics page does not contain %q", want)
		}
	}
	home := readOut(t, out, "/index.html")
	if !strings.Contains(home, `<a href="/archive/ideas/" class="internal-link">Ideas</a>`) {
		t.Errorf("home: ambiguous link must select Archive/Ideas.md: %s", home)
	}
	c := codes(res.Warnings)
	if c["W-LINK-AMBIGUOUS"] != 1 || c["W-LINK-UNRESOLVED"] != 1 {
		t.Errorf("warnings = %v", res.Warnings)
	}
	if _, err := os.Stat(filepath.Join(out, SiteDir, "assets", "diagram.png")); err != nil {
		t.Error("referenced attachment is not published")
	}
	if res.Manifest.Redirects["/home/"] != "/" {
		t.Errorf("home slug redirect: %v", res.Manifest.Redirects)
	}
	backlinks := readOut(t, out, "/archive/ideas/index.html")
	if !strings.Contains(backlinks, "<li>/projects/semiotics/</li>") || !strings.Contains(backlinks, "<li>/</li>") {
		t.Errorf("backlinks: %s", backlinks)
	}
}

// TestPrivacy is AT-05: no private text in any output file.
func TestPrivacy(t *testing.T) {
	const secret = "PRIVATE-7F3A"
	repo := t.TempDir()
	write(t, repo, "semiotics.yml", "publish:\n  exclude:\n    - Private/\n")
	write(t, repo, "index.md", "Public home. %%"+secret+" comment%%\n\n![[Hidden]]\n\n[[Excluded]]\n\n![[Private/Excluded]]\n")
	write(t, repo, "Hidden.md", "---\npublish: false\naliases: [alias-"+secret+"]\ntags: [tag"+secret+"]\n---\n"+secret+" #tag"+secret)
	write(t, repo, "Private/Excluded.md", secret)
	write(t, repo, "bad.md", "---\ntitle: [\n---\n"+secret)
	write(t, repo, "unused-"+secret+".txt", secret)
	write(t, repo, "Note.md", "Visible text. [[alias-"+secret+"|label]]\n")
	res, out := runBuild(t, repo, nil)
	if !res.OK() {
		t.Fatal(res.Errors)
	}
	err := filepath.Walk(out, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || filepath.Base(p) == ManifestFile {
			return err
		}
		b, _ := os.ReadFile(p)
		if strings.Contains(strings.ToUpper(string(b)), secret) || strings.Contains(p, secret) {
			t.Errorf("%s contains the private text", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if c := codes(res.Warnings); c["W-LINK-UNRESOLVED"] != 0 {
		t.Errorf("links to private notes must not warn: %v", res.Warnings)
	}
}

func TestSlugCollisionAndSymlink(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "A B.md", "one")
	write(t, repo, "a-b.md", "two")
	write(t, repo, "secret.txt", "TOPSECRET")
	os.Symlink(filepath.Join(repo, "secret.txt"), filepath.Join(repo, "link.md"))
	res, out := runBuild(t, repo, nil)
	if !res.OK() {
		t.Fatal(res.Errors)
	}
	if !strings.Contains(readOut(t, out, "/a-b/index.html"), "one") || !strings.Contains(readOut(t, out, "/a-b-2/index.html"), "two") {
		t.Error("URL-5 order is not by byte order of paths")
	}
	c := codes(res.Warnings)
	if c["W-SLUG-COLLISION"] != 1 || c["W-SYMLINK"] != 1 {
		t.Errorf("warnings = %v", res.Warnings)
	}
	if _, err := os.Stat(filepath.Join(out, SiteDir, "link")); err == nil {
		t.Error("symbolic link published")
	}
}

func TestErrors(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "tags/x.md", "x")
	res, _ := runBuild(t, repo, nil)
	if codes(res.Errors)["E-ROUTE"] == 0 {
		t.Errorf("want E-ROUTE, got %v", res.Errors)
	}

	repo = t.TempDir()
	write(t, repo, "a.md", "x")
	theme := testTheme(t)
	write(t, theme, "templates/note.html", `{{ define "main" }}{{ .Page.Nope }}{{ end }}`)
	res, _ = runBuild(t, repo, &config.Env{Domain: "x.org", Scheme: "https", ThemePath: theme})
	if codes(res.Errors)["E-THEME"] == 0 || !strings.Contains(res.Errors[0].Message, "note.html") {
		t.Errorf("want E-THEME with the file, got %v", res.Errors)
	}

	repo = t.TempDir()
	write(t, repo, "a.md", "x")
	write(t, repo, "semiotics.yml", "home: Nope.md\n")
	res, _ = runBuild(t, repo, nil)
	if codes(res.Errors)["E-HOME"] != 1 {
		t.Errorf("want E-HOME, got %v", res.Errors)
	}

	repo = t.TempDir()
	write(t, repo, "a.md", "[[missing]]")
	res, _ = runBuild(t, repo, &config.Env{Domain: "x.org", Scheme: "https", Strict: true})
	if codes(res.Errors)["E-STRICT"] != 1 {
		t.Errorf("want E-STRICT, got %v", res.Errors)
	}
}

func TestFoldersTagsFeed(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "semiotics.yml", "site:\n  title: Field notes\n")
	write(t, repo, "Projects/Projects.md", "---\ntitle: All projects\n---\nFolder intro.")
	write(t, repo, "Projects/b.md", "---\norder: 1\nupdated: 2024-02-01\ntags: [Work/Tools]\n---\nb text #work")
	write(t, repo, "Projects/a 10.md", "---\nupdated: 2024-03-01\n---\na10")
	write(t, repo, "Projects/a 9.md", "---\nupdated: 2024-01-01\n---\na9")
	res, out := runBuild(t, repo, nil)
	if !res.OK() {
		t.Fatal(res.Errors)
	}
	folder := readOut(t, out, "/projects/index.html")
	if !strings.Contains(folder, "Folder intro.") {
		t.Errorf("folder note content missing: %s", folder)
	}
	order := strings.Index(folder, "/projects/b/") < strings.Index(folder, "/projects/a-9/") &&
		strings.Index(folder, "/projects/a-9/") < strings.Index(folder, "/projects/a-10/")
	if !order {
		t.Errorf("FOLD-3 order wrong: %s", folder)
	}
	tags := readOut(t, out, "/tags/index.html")
	if !strings.Contains(tags, "<li>work 1</li>") || !strings.Contains(tags, "<li>work/tools 1</li>") {
		t.Errorf("tags: %s", tags)
	}
	if !strings.Contains(readOut(t, out, "/tags/work/index.html"), "/projects/b/") {
		t.Error("tag page")
	}
	feed := readOut(t, out, "/feed.xml")
	if strings.Index(feed, "/projects/a-10/") > strings.Index(feed, "/projects/b/") || !strings.Contains(feed, "<title>Field notes</title>") {
		t.Errorf("feed: %s", feed)
	}
	for _, f := range []string{"/sitemap.xml", "/robots.txt", "/_semiotics/search.json", "/404.html"} {
		readOut(t, out, f)
	}
	if !strings.Contains(readOut(t, out, "/robots.txt"), "Sitemap: https://notes.example.com/sitemap.xml") {
		t.Error("robots")
	}
}

// TestBuiltinTreeLimit checks that the built-in theme shows at most 50 notes
// of a folder in the navigation tree, plus the current note.
func TestBuiltinTreeLimit(t *testing.T) {
	repo := t.TempDir()
	for i := 0; i < 60; i++ {
		write(t, repo, fmt.Sprintf("Big/n%02d.md", i), "Text.\n")
	}
	write(t, repo, "Other/Deep/x.md", "X.\n")
	out := t.TempDir()
	res := Run(Input{RepoRoot: repo, Env: &config.Env{Domain: "notes.example.com", Scheme: "https"},
		BuildID: "test", OutDir: out, Write: true})
	if !res.OK() {
		t.Fatalf("errors: %v", res.Errors)
	}
	nav := func(html string) string {
		i, j := strings.Index(html, `<nav id="_nav"`), strings.Index(html, "</nav>")
		if i < 0 || j < i {
			t.Fatalf("no navigation in the page")
		}
		return html[i:j]
	}
	n := nav(readOut(t, out, "/big/n01/index.html"))
	if c := strings.Count(n, `href="/big/n`); c != 50 {
		t.Errorf("page n01: %d notes in the tree, want 50", c)
	}
	if !strings.Contains(n, "All 60 notes") || strings.Contains(n, "/big/n55/") {
		t.Errorf("page n01: the tree does not stop at 50 notes")
	}
	if strings.Contains(n, "/other/deep/x/") {
		t.Errorf("page n01: a closed folder shows its notes")
	}
	n = nav(readOut(t, out, "/big/n55/index.html"))
	if !strings.Contains(n, `href="/big/n55/" aria-current="page"`) {
		t.Errorf("page n55: the current note is not in the tree")
	}
	n = nav(readOut(t, out, "/other/deep/x/index.html"))
	if !strings.Contains(n, `href="/other/deep/x/" aria-current="page"`) || strings.Contains(n, "/big/n01/") {
		t.Errorf("page x: the tree does not open only the path of the page")
	}
}

// TestImageSizes checks EMB-3 through a full build.
func TestImageSizes(t *testing.T) {
	repo := t.TempDir()
	// A WebP header (VP8X) for a 400 x 300 canvas.
	webp := "RIFF\x16\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x00\x00\x00\x00\x8f\x01\x00\x2b\x01\x00"
	write(t, repo, "Assets/photo.webp", webp)
	write(t, repo, "Assets/broken.webp", "RIFF")
	write(t, repo, "Note.md", strings.Join([]string{
		"A ![[photo.webp]]", "B ![[photo.webp|200]]", "C ![[photo.webp|Alt|50x60]]",
		"D ![Text](Assets/photo.webp)", "E ![[broken.webp|120]]",
	}, "\n\n"))
	res, out := runBuild(t, repo, nil)
	if !res.OK() {
		t.Fatal(res.Errors)
	}
	page := readOut(t, out, "/note/index.html")
	for _, want := range []string{
		`A <img src="/assets/photo.webp" alt="" width="400" height="300"`,
		`B <img src="/assets/photo.webp" alt="" width="200" height="150"`,
		`C <img src="/assets/photo.webp" alt="Alt" width="50" height="60"`,
		`D <img src="/assets/photo.webp" alt="Text" width="400" height="300"`,
		`E <img src="/assets/broken.webp" alt="" width="120" loading="lazy"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page does not contain %q:\n%s", want, page)
		}
	}
}

// TestHardLinks checks that an attachment with the same content as in the
// previous build output is a hard link, and that a changed attachment is a
// new file.
func TestHardLinks(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "Note.md", "![[same.png]] ![[changed.png]]")
	write(t, repo, "same.png", "same content")
	write(t, repo, "changed.png", "old content")
	env := &config.Env{Domain: "notes.example.com", Scheme: "https", ThemePath: testTheme(t)}
	first := t.TempDir()
	if res := Run(Input{RepoRoot: repo, Env: env, BuildID: "a", OutDir: first, Write: true, NoCompress: true}); !res.OK() {
		t.Fatal(res.Errors)
	}
	write(t, repo, "changed.png", "new content")
	second := t.TempDir()
	res := Run(Input{RepoRoot: repo, Env: env, BuildID: "b", OutDir: second, Write: true, Previous: first, NoCompress: true})
	if !res.OK() {
		t.Fatal(res.Errors)
	}
	stat := func(dir, name string) os.FileInfo {
		st, err := os.Stat(filepath.Join(dir, SiteDir, name))
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if !os.SameFile(stat(first, "same.png"), stat(second, "same.png")) {
		t.Error("same.png is not a hard link to the previous build")
	}
	if os.SameFile(stat(first, "changed.png"), stat(second, "changed.png")) {
		t.Error("changed.png is a hard link, but its content changed")
	}
	if got := readOut(t, second, "/changed.png"); got != "new content" {
		t.Errorf("changed.png = %q", got)
	}
	if got := readOut(t, first, "/changed.png"); got != "old content" {
		t.Errorf("the previous build changed: %q", got)
	}
	// NoCompress: no compressed copies.
	if _, err := os.Stat(filepath.Join(second, CompressedDir)); !os.IsNotExist(err) {
		t.Errorf("NoCompress wrote %s: %v", CompressedDir, err)
	}
	for p, fi := range res.Manifest.Files {
		if fi.Gzip || fi.Br {
			t.Errorf("NoCompress: %s has a compressed copy in the manifest", p)
		}
	}
}
