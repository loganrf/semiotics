package build

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loganrf/semiotics/internal/config"
)

const secret = "PRIVATE-7F3A"

// basesRepo writes a vault with bases and private content (AT-32).
func basesRepo(t *testing.T, withPrivate bool, cfg string) string {
	repo := t.TempDir()
	write(t, repo, "semiotics.yml", "publish:\n  exclude: [\"Private/**\"]\n"+cfg)
	write(t, repo, "index.md", "# Home\n\n![[Books.base]]\n\nAll books: [[Books.base]]\n")
	write(t, repo, "Reading/Dune.md", "---\nauthor: Frank Herbert\nrating: 5\ncover: dune.png\nlent_to: Alice\ntags: [book]\n---\nA book.\n")
	write(t, repo, "Reading/Emma.md", "---\nauthor: Jane Austen\nrating: 4\ntags: [book]\n---\nAnother book. [[Dune]]\n")
	write(t, repo, "Reading/dune.png", "png")
	write(t, repo, "Reading/Books.base", `filters:
  and:
    - file.hasTag("book")
    - 'file.name != "`+secret+`"'
formulas:
  peek: 'file("Private/Secret.md").properties.code'
  back: 'file.backlinks.length'
views:
  - type: table
    name: Shelf
    order: [file.name, author, rating, lent_to, formula.peek, formula.back, file.properties]
    summaries:
      rating: Sum
  - type: cards
    name: Covers
    image: note.cover
    order: [file.name]
`)
	write(t, repo, "Reading/List.md", "# List\n\n```base\nfilters: 'file.inFolder(\"Reading\") && note.secret != \""+secret+"\"'\nviews:\n  - type: list\n    name: All\n    order: [file.name, status]\n```\n")
	write(t, repo, "Unused.base", "filters: '\""+secret+"\" == \"x\"'\n")
	write(t, repo, "Private/Hidden.base", "filters: '\""+secret+"\"'\n")
	if withPrivate {
		write(t, repo, "Reading/Draft.md", "---\npublish: false\nauthor: "+secret+"\nrating: 1000\ntags: [book]\n---\n[[Dune]] "+secret+"\n")
		write(t, repo, "Private/Secret.md", "---\ncode: "+secret+"\ntags: [book]\nrating: 7\n---\n[[Emma]]\n")
		write(t, repo, "Reading/Bad.md", "---\nauthor: [\n---\n"+secret+"\n")
	}
	return repo
}

func grepSite(t *testing.T, out, needle string) []string {
	var hits []string
	for p, data := range siteFiles(t, out) {
		if bytes.Contains(data, []byte(needle)) {
			hits = append(hits, p)
		}
	}
	return hits
}

// TestBasesPrivacy checks AT-32: no private data and no base source in the
// output, and the same base output without the private content.
func TestBasesPrivacy(t *testing.T) {
	for _, cfg := range []string{
		"bases:\n  private_properties: [lent_to]\n",
		"bases:\n  private_properties: [lent_to]\npublish:\n  exclude: [\"Private/**\"]\n  attachments: all\n",
		"features:\n  bases: false\nmarkdown:\n  unsupported_blocks: code\n",
	} {
		cfg = strings.Replace(cfg, "publish:\n  exclude: [\"Private/**\"]\n", "", 1)
		attAll := strings.Contains(cfg, "attachments: all")
		if attAll {
			cfg = "bases:\n  private_properties: [lent_to]\n"
		}
		repo := basesRepo(t, true, cfg)
		if attAll {
			write(t, repo, "semiotics.yml", "publish:\n  exclude: [\"Private/**\"]\n  attachments: all\n"+cfg)
		}
		res, out := runBuild(t, repo, &config.Env{Domain: "notes.example.com", Scheme: "https", ThemePath: ""})
		if !res.OK() {
			t.Fatalf("%q: %v", cfg, res.Errors)
		}
		if hits := grepSite(t, out, secret); len(hits) > 0 {
			t.Errorf("%q: %s is in %v", cfg, secret, hits)
		}
		for _, needle := range []string{"Alice", "file.hasTag", "inFolder", "formula.peek"} {
			if hits := grepSite(t, out, needle); len(hits) > 0 {
				t.Errorf("%q: %q is in %v", cfg, needle, hits)
			}
		}
		for p := range siteFiles(t, out) {
			if strings.HasSuffix(strings.ToLower(p), ".base") {
				t.Errorf("%q: the base file %s is in the output (BASE-1)", cfg, p)
			}
		}
		if strings.Contains(cfg, "bases: false") {
			if codes(res.Warnings)["W-UNSUPPORTED"] < 2 {
				t.Errorf("bases off: warnings %v", res.Warnings)
			}
			continue
		}
		home := readOut(t, out, "/index.html")
		if !strings.Contains(home, `<span class="base-summary-value">9</span>`) {
			t.Errorf("the sum must use only published notes (BASE-6)\n%s", home)
		}
		// BASE-6: the same output without the private content.
		repo2 := basesRepo(t, false, cfg)
		if attAll {
			write(t, repo2, "semiotics.yml", "publish:\n  exclude: [\"Private/**\"]\n  attachments: all\n"+cfg)
		}
		res2, out2 := runBuild(t, repo2, &config.Env{Domain: "notes.example.com", Scheme: "https", ThemePath: ""})
		if !res2.OK() {
			t.Fatal(res2.Errors)
		}
		for _, p := range []string{"/index.html", "/reading/books/index.html", "/reading/list/index.html"} {
			a, b := buildTimeRE.ReplaceAllString(readOut(t, out, p), ""), buildTimeRE.ReplaceAllString(readOut(t, out2, p), "")
			a, b = stripBuildDate(a), stripBuildDate(b)
			if a != b {
				t.Errorf("%q: %s changes when private content is deleted (BASE-6):\n%s\n----\n%s", cfg, p, a, b)
			}
		}
	}
}

func stripBuildDate(s string) string {
	if i := strings.Index(s, "Results as of"); i >= 0 {
		j := strings.Index(s[i:], "</p>")
		return s[:i] + s[i+j:]
	}
	return s
}

// TestBasesOutput checks the base embed, the base page, and the template
// data (BASE-26 to BASE-42).
func TestBasesOutput(t *testing.T) {
	repo := basesRepo(t, false, "bases:\n  private_properties: [lent_to]\n")
	write(t, repo, "Reading/Shelf.md", "![[Books.base#Covers]]\n\n![[Books.base#Nope]]\n")
	res, out := runBuild(t, repo, nil)
	if !res.OK() {
		t.Fatal(res.Errors)
	}
	home := readOut(t, out, "/index.html")
	for _, want := range []string{
		`<div class="base" data-base-src="/reading/books/" data-base-views="2">`,
		`id="base-1-shelf"`, `id="base-1-covers"`,
		`<a href="/reading/dune/" class="internal-link">Dune</a>`,
		`<a href="/reading/books/" class="internal-link">Books.base</a>`,
		`<img src="/reading/dune.png" alt=""`,
	} {
		if !strings.Contains(home, want) {
			t.Errorf("home page has no %s\n%s", want, home)
		}
	}
	// The back formula counts the backlink from Emma to Dune (BASE-11).
	if !strings.Contains(home, `<td>1</td><td>{`) && !strings.Contains(home, "<td>1</td>") {
		t.Errorf("backlinks formula\n%s", home)
	}
	shelf := readOut(t, out, "/reading/shelf/index.html")
	if strings.Contains(shelf, `id="base-1-shelf"`) || !strings.Contains(shelf, `id="base-1-covers"`) {
		t.Errorf("an embed with #View shows only that view (BASE-34)\n%s", shelf)
	}
	if !strings.Contains(shelf, `id="base-2-shelf"`) || codes(res.Warnings)["W-LINK-FRAGMENT"] != 1 {
		t.Errorf("a missing view shows the first view with W-LINK-FRAGMENT: %v\n%s", res.Warnings, shelf)
	}
	page := readOut(t, out, "/reading/books/index.html")
	if !strings.Contains(page, `id="base-1-shelf"`) || !strings.Contains(page, `id="base-1-covers"`) {
		t.Errorf("base page\n%s", page)
	}
	if _, err := os.Stat(filepath.Join(out, SiteDir, "unused")); err == nil {
		t.Error("a base file that no note uses has no page (BASE-4)")
	}
	if sm := readOut(t, out, "/sitemap.xml"); !strings.Contains(sm, "/reading/books/") {
		t.Errorf("sitemap has no base page (BASE-42)\n%s", sm)
	}
	if idx := readOut(t, out, "/_semiotics/search.json"); strings.Contains(idx, "Frank Herbert") || strings.Contains(idx, "Covers") {
		t.Errorf("the search index has base output (BASE-39)\n%s", idx)
	}
	if _, err := os.Stat(filepath.Join(out, SiteDir, "reading", "dune.png")); err != nil {
		t.Error("the cover image must be published (BASE-16)")
	}
	if g := readOut(t, out, "/_semiotics/graph.json"); strings.Contains(g, "books") {
		t.Errorf("a base page is not in the graph (BASE-42)\n%s", g)
	}

	// bases.pages: none
	write(t, repo, "semiotics.yml", "bases:\n  pages: none\n")
	res, out = runBuild(t, repo, nil)
	if !res.OK() {
		t.Fatal(res.Errors)
	}
	home = readOut(t, out, "/index.html")
	if !strings.Contains(home, `<span class="internal-link is-unresolved">Books.base</span>`) || strings.Contains(home, "data-base-src") {
		t.Errorf("pages: none\n%s", home)
	}
	if _, err := os.Stat(filepath.Join(out, SiteDir, "reading", "books")); err == nil {
		t.Error("pages: none must not make a base page")
	}
}

// TestBasesLimits checks the limit of bases in one page (section 14.6).
func TestBasesLimits(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "index.md", "x\n")
	var b strings.Builder
	for i := 0; i < MaxBasesPerPage+1; i++ {
		fmt.Fprintf(&b, "```base\nviews:\n  - type: table\n    name: V%d\n```\n\n", i)
	}
	write(t, repo, "Many.md", b.String())
	res, out := runBuild(t, repo, nil)
	if !res.OK() {
		t.Fatal(res.Errors)
	}
	page := readOut(t, out, "/many/index.html")
	if strings.Count(page, `<section class="base-view"`) != MaxBasesPerPage || codes(res.Warnings)["W-BASE"] != 1 {
		t.Errorf("limit: %v", res.Warnings)
	}
}

// TestBasesIncremental checks INC-11 and INC-12 (AT-35).
func TestBasesIncremental(t *testing.T) {
	repo := basesRepo(t, false, "")
	write(t, repo, "Other.md", "No base here.\n")
	steps := []struct {
		name string
		do   func()
	}{
		{"first build", func() {}},
		{"no change", func() {}},
		{"change a property of a row", func() {
			write(t, repo, "Reading/Emma.md", "---\nauthor: J. Austen\nrating: 3\ntags: [book]\n---\nAnother book. [[Dune]]\n")
		}},
		{"add a note that the filter selects", func() {
			write(t, repo, "Reading/Ulysses.md", "---\nauthor: James Joyce\nrating: 2\ntags: [book]\n---\nLong.\n")
		}},
		{"unpublish a row", func() {
			write(t, repo, "Reading/Ulysses.md", "---\npublish: false\nauthor: James Joyce\nrating: 2\ntags: [book]\n---\n"+secret+"\n")
		}},
		{"rename a row", func() {
			os.Rename(filepath.Join(repo, "Reading/Dune.md"), filepath.Join(repo, "Reading/Dune Messiah.md"))
		}},
		{"change the base file", func() {
			write(t, repo, "Reading/Books.base", "filters: 'file.hasTag(\"book\")'\nviews:\n  - type: list\n    name: Shelf\n")
		}},
		{"change private_properties", func() { write(t, repo, "semiotics.yml", "bases:\n  private_properties: [author]\n") }},
		{"use today()", func() {
			write(t, repo, "Reading/Books.base", "formulas:\n  d: 'today().year > 2000'\nviews:\n  - type: table\n    name: Shelf\n    order: [file.name, formula.d]\n")
		}},
		{"no change with today()", func() {}},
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
		a, b := siteFiles(t, fullOut), siteFiles(t, incOut)
		if len(a) != len(b) {
			t.Errorf("%s: %d files in the full build, %d in the incremental build", st.name, len(a), len(b))
		}
		for p, data := range a {
			x, y := data, b[p]
			if p == "feed.xml" {
				x, y = buildTimeRE.ReplaceAll(x, nil), buildTimeRE.ReplaceAll(y, nil)
			}
			x, y = []byte(stripBuildDate(string(x))), []byte(stripBuildDate(string(y)))
			if !bytes.Equal(x, y) {
				t.Errorf("%s: %s differs:\nfull: %s\nincremental: %s", st.name, p, x, y)
			}
		}
		if hits := grepSite(t, incOut, secret); len(hits) > 0 {
			t.Errorf("%s: %s in %v", st.name, secret, hits)
		}
		switch st.name {
		case "no change":
			if inc.NotesRendered != 0 {
				t.Errorf("no change: %d notes rendered again", inc.NotesRendered)
			}
		case "change a property of a row":
			// The two notes with a base. The body of Emma did not change.
			if inc.NotesRendered != 2 {
				t.Errorf("%s: %d notes rendered again, want 2", st.name, inc.NotesRendered)
			}
		case "no change with today()":
			if inc.NotesRendered != 1 {
				t.Errorf("%s: %d notes rendered again, want 1 (INC-12)", st.name, inc.NotesRendered)
			}
		}
		prev = incOut
	}
}
