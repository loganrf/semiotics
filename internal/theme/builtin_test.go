package theme

import (
	"bytes"
	"compress/gzip"
	"html/template"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/loganrf/semiotics/internal/model"
	"github.com/loganrf/semiotics/internal/version"
	"golang.org/x/net/html"
)

const testBaseURL = "https://notes.example.com"

// builtinFixture is a small site for the tests of the built-in theme.
type builtinFixture struct {
	site                                      *model.Site
	home, mathNote, textNote, folder, tagPage *model.Page
	tagsPage, notFound                        *model.Page
}

func newBuiltinFixture() *builtinFixture {
	day := func(d int) time.Time { return time.Date(2026, time.March, d, 10, 0, 0, 0, time.UTC) }
	page := func(kind, title, u string) *model.Page {
		return &model.Page{Kind: kind, Title: title, URL: u, Permalink: testBaseURL + u}
	}

	root := &model.Folder{Title: "Field Notes", URL: "/"}
	projects := &model.Folder{Title: "Projects", URL: "/projects/", Path: "Projects", Parent: root}
	alpha := &model.Folder{Title: "Alpha", URL: "/projects/alpha/", Path: "Projects/Alpha", Parent: projects}
	journal := &model.Folder{Title: "Journal", URL: "/journal/", Path: "Journal", Parent: root}
	root.Folders = []*model.Folder{journal, projects}
	projects.Folders = []*model.Folder{alpha}

	research := &model.Tag{Name: "research", Title: "research", URL: "/tags/research/"}
	ml := &model.Tag{Name: "research/ml", Title: "research/ML", URL: "/tags/research/ml/", Parent: research}
	draft := &model.Tag{Name: "draft", Title: "draft", URL: "/tags/draft/"}
	research.Children = []*model.Tag{ml}

	mathNote := page("note", "Alpha plan", "/projects/alpha/plan/")
	mathNote.SourcePath = "Projects/Alpha/Plan.md"
	mathNote.Folder = alpha
	mathNote.Description = "The plan for project Alpha."
	mathNote.Summary = "The plan for project Alpha."
	mathNote.HasMath = true
	mathNote.HasMermaid = true
	mathNote.ShowTOC = true
	mathNote.Created = day(1)
	mathNote.Updated = day(9)
	mathNote.WordCount = 640
	mathNote.ReadingMinutes = 4
	mathNote.CSSClasses = []string{"wide", "fancy"}
	mathNote.Image = testBaseURL + "/projects/alpha/cover.png"
	mathNote.Tags = []*model.Tag{research, ml}
	mathNote.TOC = []model.Heading{
		{Level: 2, Text: "Goals", ID: "goals"},
		{Level: 3, Text: "Équations", ID: "équations"},
		{Level: 2, Text: "Diagram", ID: "diagram"},
	}
	mathNote.Breadcrumbs = []model.Link{
		{Title: "Field Notes", URL: "/"}, {Title: "Projects", URL: "/projects/"},
		{Title: "Alpha", URL: "/projects/alpha/"}, {Title: "Alpha plan", URL: "/projects/alpha/plan/"},
	}
	mathNote.Content = template.HTML(`<p>Read <a href="/projects/reading-list/" class="internal-link">Reading list</a>, <span class="internal-link is-unresolved">Secret</span> and <a class="external-link" rel="noopener" href="https://example.org/">example</a>. <a href="/tags/research/ml/" class="tag">#research/ml</a> <mark>important</mark>.</p>
<h2 id="goals">Goals</h2>
<div class="callout" data-callout="tldr" data-callout-kind="abstract"><div class="callout-title">Summary</div><div class="callout-content"><p>Short.</p></div></div>
<details class="callout" data-callout="faq" data-callout-kind="question" open><summary class="callout-title">Why?</summary><div class="callout-content"><p>Because.</p></div></details>
<ul>
<li class="task-list-item" data-task=" "><input type="checkbox" disabled> open</li>
<li class="task-list-item" data-task="x"><input type="checkbox" disabled checked> done</li>
<li class="task-list-item" data-task="-"><input type="checkbox" disabled checked> cancelled</li>
<li class="task-list-item" data-task="/"><input type="checkbox" disabled checked> in progress</li>
</ul>
<h3 id="équations">Équations</h3>
<p>Inline <span class="math math-inline">\(x^2\)</span>.</p>
<div class="math math-display">\[\int_0^1 x\,dx\]</div>
<div class="code-block" data-lang="go"><pre class="chroma"><code><span class="line"><span class="cl"><span class="kn">package</span> <span class="nx">main</span>
</span></span></code></pre></div>
<table><thead><tr><th>A</th><th>B</th></tr></thead><tbody><tr><td>1</td><td>2</td></tr></tbody></table>
<h2 id="diagram">Diagram</h2>
<pre class="mermaid">graph TD; A--&gt;B</pre>
<div class="embed" data-embed-src="/journal/day-one/"><div class="embed-header"><a class="internal-link embed-link" href="/journal/day-one/">Day one</a></div><div class="embed-content"><p>Embedded.</p></div></div>
<p><img src="/projects/alpha/cover.png" alt="" loading="lazy" decoding="async"></p>
<p id="block-abc123">A block.<sup id="fnref:1"><a href="#fn:1" class="footnote-ref" role="doc-noteref">1</a></sup></p>
<div class="footnotes" role="doc-endnotes"><hr><ol><li id="fn:1"><p>Note. <a href="#fnref:1" class="footnote-backref" role="doc-backlink">↩︎</a></p></li></ol></div>`)

	textNote := page("note", "Reading list", "/projects/reading-list/")
	textNote.SourcePath = "Projects/Reading list.md"
	textNote.Folder = projects
	textNote.Summary = "Books & papers to read this year."
	textNote.Updated = day(5)
	textNote.ReadingMinutes = 1
	textNote.Tags = []*model.Tag{draft}
	textNote.Breadcrumbs = []model.Link{
		{Title: "Field Notes", URL: "/"}, {Title: "Projects", URL: "/projects/"}, {Title: "Reading list", URL: "/projects/reading-list/"},
	}
	textNote.Content = template.HTML(`<p>Books &amp; papers to read this year. See <a href="/projects/alpha/plan/" class="internal-link">Alpha plan</a>.</p><h2 id="books">Books</h2><p>One.</p>`)
	textNote.TOC = []model.Heading{{Level: 2, Text: "Books", ID: "books"}}
	textNote.ShowTOC = true // one heading only: no table of contents

	dayOne := page("note", "Day one", "/journal/day-one/")
	dayOne.Folder = journal
	dayOne.SourcePath = "Journal/Day one.md"
	dayOne.Created = day(2)

	mathNote.Backlinks = []*model.Page{textNote}
	textNote.Backlinks = []*model.Page{mathNote}
	alpha.Notes = []*model.Page{mathNote}
	projects.Notes = []*model.Page{textNote}
	journal.Notes = []*model.Page{dayOne}
	research.Pages = []*model.Page{mathNote}
	ml.Pages = []*model.Page{mathNote}
	draft.Pages = []*model.Page{textNote}
	research.Count, ml.Count, draft.Count = 1, 1, 1

	site := &model.Site{
		Title:       "Field Notes",
		Description: "Notes about things.",
		Language:    "en",
		Author:      "Ada",
		BaseURL:     testBaseURL,
		Root:        root,
		Tags:        []*model.Tag{draft, research, ml},
		Recent:      []*model.Page{mathNote, textNote, dayOne},
		Params:      map[string]any{},
		Features: map[string]bool{
			"backlinks": true, "toc": true, "search": true, "feed": true, "math": true, "mermaid": true,
		},
		SearchURL: "/_semiotics/search.json",
		FeedURL:   "/feed.xml",
		TagsURL:   "/tags/",
		Build:     model.BuildInfo{ID: "b1", Commit: strings.Repeat("a", 40), Time: day(9), Version: "1.2.3"},
		Timezone:  time.UTC,
	}

	home := page("home", "Field Notes", "/")
	home.Folder = root
	home.Breadcrumbs = []model.Link{{Title: "Field Notes", URL: "/"}}
	site.Home = home

	folder := page("folder", "Projects", "/projects/")
	folder.Folder = projects
	folder.Content = template.HTML(`<p>All my projects.</p>`)
	folder.Breadcrumbs = []model.Link{{Title: "Field Notes", URL: "/"}, {Title: "Projects", URL: "/projects/"}}

	tagPage := page("tag", "#research", "/tags/research/")
	tagPage.Tag = research
	tagPage.Breadcrumbs = []model.Link{{Title: "Field Notes", URL: "/"}, {Title: "Tags", URL: "/tags/"}, {Title: "#research", URL: "/tags/research/"}}

	tagsPage := page("tags", "Tags", "/tags/")
	tagsPage.Breadcrumbs = []model.Link{{Title: "Field Notes", URL: "/"}, {Title: "Tags", URL: "/tags/"}}

	notFound := page("404", "Page not found", "/404.html")
	notFound.NoIndex = true

	return &builtinFixture{site, home, mathNote, textNote, folder, tagPage, tagsPage, notFound}
}

func loadBuiltin(t *testing.T) *Theme {
	t.Helper()
	th, err := Load("", Funcs(FuncContext{BaseURL: testBaseURL}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return th
}

func renderPage(t *testing.T, th *Theme, site *model.Site, p *model.Page) string {
	t.Helper()
	var buf bytes.Buffer
	if err := th.Render(&buf, p.Kind, &model.Data{Site: site, Page: p}); err != nil {
		t.Fatalf("render %s %s: %v", p.Kind, p.URL, err)
	}
	return buf.String()
}

func staticByURL(th *Theme) map[string]StaticFile {
	m := map[string]StaticFile{}
	for _, s := range th.Static {
		m[s.URL] = s
	}
	return m
}

func TestBuiltinMeta(t *testing.T) {
	th := loadBuiltin(t)
	if th.Meta.Name != "semiotics-default" || th.Meta.Version != "1.0.0" {
		t.Errorf("meta = %+v", th.Meta)
	}
	want := "default-src 'self'; img-src 'self' data: https:; media-src 'self' https:; style-src 'self' 'unsafe-inline'; script-src 'self'; frame-src 'self' https:; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'"
	if th.Meta.CSP != want {
		t.Errorf("csp = %q, want the CSP of section 15.3", th.Meta.CSP)
	}
	old := version.Version
	defer func() { version.Version = old }()
	for _, v := range []string{"dev", "0.1.0", "0.9.3", "1.0.0-rc.1", "1.0.0", "1.4.2"} {
		version.Version = v
		if err := checkVersion(th.Meta.Semiotics); err != nil {
			t.Errorf("semiotics %s: %v", v, err)
		}
	}
	for _, v := range []string{"2.0.0", "0.0.9"} {
		version.Version = v
		if err := checkVersion(th.Meta.Semiotics); err == nil {
			t.Errorf("semiotics %s must not match %q", v, th.Meta.Semiotics)
		}
	}
	for _, name := range PageTemplates {
		if !th.Has(name) {
			t.Errorf("no template %s", name)
		}
	}
}

var (
	scriptTagRE = regexp.MustCompile(`(?i)<script\b[^>]*>`)
	themeURLRE  = regexp.MustCompile(`/_theme/[^"'\s<>)]+`)
)

func TestBuiltinRender(t *testing.T) {
	th := loadBuiltin(t)
	f := newBuiltinFixture()
	static := staticByURL(th)

	pages := []*model.Page{f.home, f.mathNote, f.textNote, f.folder, f.tagPage, f.tagsPage, f.notFound}
	out := map[*model.Page]string{}
	for _, p := range pages {
		got := renderPage(t, th, f.site, p)
		out[p] = got
		name := p.Kind + " " + p.URL

		if !strings.HasPrefix(got, "<!DOCTYPE html>") {
			t.Errorf("%s: does not start with <!DOCTYPE html>: %.40q", name, got)
		}
		if !strings.Contains(got, template.HTMLEscapeString(p.Title)) {
			t.Errorf("%s: no page title %q", name, p.Title)
		}
		if !strings.Contains(got, `<link rel="canonical" href="`+p.Permalink+`">`) {
			t.Errorf("%s: no canonical link", name)
		}
		if !strings.Contains(got, `<html lang="en">`) {
			t.Errorf("%s: no lang attribute", name)
		}
		for _, tag := range scriptTagRE.FindAllString(got, -1) {
			if !strings.Contains(tag, " src=") {
				t.Errorf("%s: inline script %s", name, tag)
			}
		}
		if strings.Contains(got, ` style="`) || strings.Contains(got, ` style='`) {
			t.Errorf("%s: style attribute in output", name)
		}
		isMath := p == f.mathNote
		if strings.Contains(got, "vendor/katex/") != isMath || strings.Contains(got, "js/math.") != isMath {
			t.Errorf("%s: KaTeX assets present = %v, want %v", name, !isMath, isMath)
		}
		if strings.Contains(got, "vendor/mermaid/") != isMath || strings.Contains(got, "js/diagrams.") != isMath {
			t.Errorf("%s: Mermaid assets present = %v, want %v", name, !isMath, isMath)
		}
		for _, u := range themeURLRE.FindAllString(got, -1) {
			if _, ok := static[u]; !ok {
				t.Errorf("%s: asset %s is not in the static files", name, u)
			}
		}
		for _, want := range []string{
			`<meta property="og:title"`, `<meta property="og:url" content="` + p.Permalink + `">`,
			`<meta name="twitter:card"`, `<link rel="alternate" type="application/atom+xml" title="Field Notes" href="/feed.xml">`,
			`<a class="skip-link" href="#_main">Skip to content</a>`, `<main id="_main"`,
			`role="search"`, `class="scheme-toggle`, "Built with", "1.2.3",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: no %s", name, want)
			}
		}
		checkHTML(t, name, got)
	}

	// Note page.
	m := out[f.mathNote]
	for _, want := range []string{
		`<title>Alpha plan · Field Notes</title>`,
		`<meta property="og:type" content="article">`,
		`<meta property="og:image" content="` + f.mathNote.Image + `">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<meta property="og:description" content="The plan for project Alpha.">`,
		`<article class="article note wide fancy">`,
		`<nav class="toc-aside" aria-label="Table of contents">`, `href="#goals"`, `class="toc-l3"`,
		`<section class="backlinks">`, `href="/projects/reading-list/"`,
		`<time datetime="2026-03-01T10:00:00Z">1 March 2026</time>`,
		`<time datetime="2026-03-09T10:00:00Z">9 March 2026</time>`, "4 min read",
		`<a class="tag" href="/tags/research/ml/">#research/ML</a>`,
		`<span aria-current="page">Alpha plan</span>`, `<a href="/projects/alpha/">Alpha</a>`,
		`<a class="tree-link" href="/projects/alpha/plan/" aria-current="page">Alpha plan</a>`,
		`data-script="/_theme/js/search.`, `data-index="/_semiotics/search.json"`,
	} {
		if !strings.Contains(m, want) {
			t.Errorf("note: no %s", want)
		}
	}
	// The folders on the path of the page are open, the others are closed.
	if n := strings.Count(m, "<details open>"); n != 2 {
		t.Errorf("note: %d open folders in the tree, want 2 (Projects, Alpha)", n)
	}
	if n := strings.Count(m, `aria-current="page"`); n != 2 { // tree link and breadcrumb
		t.Errorf("note: aria-current count = %d, want 2", n)
	}

	// Text note: one heading only gives no table of contents.
	tn := out[f.textNote]
	if strings.Contains(tn, "toc-aside") {
		t.Error("text note: table of contents with one heading")
	}
	if !strings.Contains(tn, `<meta name="description" content="Books &amp; papers to read this year.">`) {
		t.Error("text note: no description from the summary")
	}
	if !strings.Contains(tn, `<meta name="twitter:card" content="summary">`) {
		t.Error("text note: twitter:card is not summary without an image")
	}
	if strings.Contains(tn, "og:image") {
		t.Error("text note: og:image without an image")
	}

	// Home page without a home note lists the content root and recent notes.
	h := out[f.home]
	for _, want := range []string{
		`<title>Field Notes</title>`, `href="/projects/"`, `href="/journal/"`, "Recently updated",
		`<meta property="og:type" content="website">`, "1 note, 1 folder",
	} {
		if !strings.Contains(h, want) {
			t.Errorf("home: no %s", want)
		}
	}
	if strings.Contains(h, `class="breadcrumbs"`) {
		t.Error("home: breadcrumbs with one item")
	}

	// Folder page.
	fo := out[f.folder]
	for _, want := range []string{
		"All my projects.", `href="/projects/alpha/"`, `href="/projects/reading-list/"`,
		`<title>Projects · Field Notes</title>`, `<span aria-current="page">Projects</span>`,
		`<a class="tree-link" href="/projects/" aria-current="page">Projects</a>`,
	} {
		if !strings.Contains(fo, want) {
			t.Errorf("folder: no %s", want)
		}
	}

	// Tag pages.
	tg := out[f.tagPage]
	for _, want := range []string{`href="/tags/research/ml/"`, `href="/projects/alpha/plan/"`, "Nested tags"} {
		if !strings.Contains(tg, want) {
			t.Errorf("tag: no %s", want)
		}
	}
	ts := out[f.tagsPage]
	for _, tag := range f.site.Tags {
		if !strings.Contains(ts, `href="`+tag.URL+`"`) {
			t.Errorf("tags: no link to %s", tag.URL)
		}
	}
	if !strings.Contains(ts, `<li class="is-nested">`) {
		t.Error("tags: nested tag not marked")
	}

	// Page not found.
	nf := out[f.notFound]
	for _, want := range []string{
		"<title>Page not found · Field Notes</title>", `<a href="/">Go to the home page</a>`,
		`<meta name="robots" content="noindex">`,
	} {
		if !strings.Contains(nf, want) {
			t.Errorf("404: no %s", want)
		}
	}
	if strings.Contains(m, `name="robots"`) {
		t.Error("note: robots meta without NoIndex")
	}
}

// TestBuiltinFeaturesOff checks that the theme leaves out the search box, the
// feed link, backlinks, math, and diagrams when the features are off, and that
// it works with empty values.
func TestBuiltinFeaturesOff(t *testing.T) {
	th := loadBuiltin(t)
	f := newBuiltinFixture()
	f.site.SearchURL = ""
	f.site.FeedURL = ""
	f.site.Language = ""
	f.site.Features = map[string]bool{}
	got := renderPage(t, th, f.site, f.mathNote)
	for _, bad := range []string{`role="search"`, "application/atom+xml", "js/search.", "vendor/katex/", "vendor/mermaid/", `class="backlinks"`} {
		if strings.Contains(got, bad) {
			t.Errorf("output contains %s", bad)
		}
	}
	if !strings.Contains(got, `<html lang="en">`) {
		t.Error("no default language")
	}

	f.site.CustomCSS = "/_theme/custom.abcd1234.css"
	f.site.Features = nil
	f.site.Root = nil
	f.site.TagsURL = ""
	f.mathNote.Created, f.mathNote.Updated = time.Time{}, time.Time{}
	f.mathNote.ReadingMinutes = 0
	f.mathNote.Breadcrumbs = nil
	f.mathNote.Folder = nil
	got = renderPage(t, th, f.site, f.mathNote)
	if !strings.Contains(got, `<link rel="stylesheet" href="/_theme/custom.abcd1234.css">`) {
		t.Error("no custom CSS link")
	}
	if strings.Contains(got, "<time") {
		t.Error("zero dates in output")
	}
	checkHTML(t, "features off", got)

	// A bare 404 page, with nothing but the site title.
	got = renderPage(t, th, &model.Site{Title: "x"}, &model.Page{Kind: "404"})
	if !strings.Contains(got, "<title>Page not found · x</title>") {
		t.Errorf("bare 404: no title")
	}
}

// TestBuiltinPageWeight checks DEF-6: a note with only text transfers at most
// 100 KB of HTML, CSS, and JavaScript after compression. The sum includes
// js/search.js, which loads only when the visitor uses the search box.
func TestBuiltinPageWeight(t *testing.T) {
	th := loadBuiltin(t)
	f := newBuiltinFixture()
	page := renderPage(t, th, f.site, f.textNote)
	static := staticByURL(th)
	total := gzipSize(t, []byte(page))
	parts := []string{"html=" + strconv.Itoa(total)}
	seen := map[string]bool{}
	for _, u := range themeURLRE.FindAllString(page, -1) {
		if seen[u] || !(strings.HasSuffix(u, ".css") || strings.HasSuffix(u, ".js")) {
			continue
		}
		seen[u] = true
		s, ok := static[u]
		if !ok {
			t.Fatalf("asset %s is not in the static files", u)
		}
		n := gzipSize(t, s.Data)
		total += n
		parts = append(parts, s.Rel+"="+strconv.Itoa(n))
	}
	sort.Strings(parts)
	t.Logf("text-only note page: %d bytes compressed (%s)", total, strings.Join(parts, ", "))
	if total > 100*1024 {
		t.Errorf("text-only note page is %d bytes compressed, more than 100 KB", total)
	}
}

// TestBuiltinStatic checks the static files: the vendored KaTeX CSS refers only
// to woff2 fonts that exist, and no CSS or JS file of the theme refers to
// another host (DEF-5).
func TestBuiltinStatic(t *testing.T) {
	th := loadBuiltin(t)
	static := staticByURL(th)
	byRel := map[string]StaticFile{}
	for _, s := range th.Static {
		byRel[s.Rel] = s
	}
	katexCSS, ok := byRel["vendor/katex/katex.min.css"]
	if !ok {
		t.Fatal("no vendor/katex/katex.min.css")
	}
	refs := regexp.MustCompile(`url\(([^)]+)\)`).FindAllStringSubmatch(string(katexCSS.Data), -1)
	if len(refs) == 0 {
		t.Fatal("katex.min.css has no font references")
	}
	for _, r := range refs {
		u := strings.Trim(r[1], `"'`)
		if !strings.HasSuffix(u, ".woff2") {
			t.Errorf("katex.min.css refers to %s, want woff2 only", u)
		}
		if _, ok := static[u]; !ok {
			t.Errorf("katex.min.css refers to %s, which is not a static file", u)
		}
	}
	// main.css loads the local fonts. Each font file must exist (DEF-5).
	mainCSS, ok := byRel["css/main.css"]
	if !ok {
		t.Fatal("no css/main.css")
	}
	fonts := 0
	for _, r := range regexp.MustCompile(`url\(([^)]+)\)`).FindAllStringSubmatch(string(mainCSS.Data), -1) {
		u := strings.Trim(r[1], `"'`)
		if strings.HasPrefix(u, "data:") {
			continue
		}
		fonts++
		if !strings.HasSuffix(u, ".woff2") {
			t.Errorf("main.css refers to %s, want woff2 or data: only", u)
		}
		if _, ok := static[u]; !ok {
			t.Errorf("main.css refers to %s, which is not a static file", u)
		}
	}
	if fonts == 0 {
		t.Error("main.css loads no local fonts")
	}
	for _, rel := range []string{"css/main.css", "css/syntax.css", "js/scheme.js", "js/main.js", "js/search.js", "js/math.js", "js/diagrams.js", "vendor/katex/katex.min.js", "vendor/mermaid/mermaid.min.js", "favicon.svg"} {
		if _, ok := byRel[rel]; !ok {
			t.Errorf("no static file %s", rel)
		}
	}
	external := regexp.MustCompile(`(?i)(url\(\s*["']?(https?:)?//|@import|\bimport\(|src\s*=\s*["']https?:)`)
	for _, s := range th.Static {
		if strings.HasPrefix(s.Rel, "vendor/") || !(strings.HasSuffix(s.Rel, ".css") || strings.HasSuffix(s.Rel, ".js")) {
			continue
		}
		if m := external.Find(s.Data); m != nil {
			t.Errorf("%s refers to another host or module: %s", s.Rel, m)
		}
	}
}

func gzipSize(t *testing.T, b []byte) int {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Len()
}

// checkHTML parses the page and checks: unique id values, the landmarks of
// DEF-3, each <img> with alt, each link with href, and that every id that an
// in-page link or aria-controls names exists.
func checkHTML(t *testing.T, name, page string) {
	t.Helper()
	z := html.NewTokenizer(strings.NewReader(page))
	ids := map[string]int{}
	landmarks := map[string]bool{}
	var refs []string
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		tok := z.Token()
		attr := map[string]string{}
		for _, a := range tok.Attr {
			attr[a.Key] = a.Val
		}
		if id, ok := attr["id"]; ok {
			ids[id]++
		}
		switch tok.Data {
		case "header", "nav", "main", "footer":
			landmarks[tok.Data] = true
		case "a":
			href, ok := attr["href"]
			if !ok {
				t.Errorf("%s: <a> without href", name)
			}
			if strings.HasPrefix(href, "#") && len(href) > 1 {
				refs = append(refs, href[1:])
			}
		case "img":
			if _, ok := attr["alt"]; !ok {
				t.Errorf("%s: <img> without alt", name)
			}
		}
		if c, ok := attr["aria-controls"]; ok {
			refs = append(refs, c)
		}
	}
	for id, n := range ids {
		if n > 1 {
			t.Errorf("%s: id %q occurs %d times", name, id, n)
		}
	}
	for _, l := range []string{"header", "nav", "main", "footer"} {
		if !landmarks[l] {
			t.Errorf("%s: no <%s>", name, l)
		}
	}
	for _, r := range refs {
		if dec, err := url.PathUnescape(r); err == nil {
			r = dec
		}
		if ids[r] == 0 {
			t.Errorf("%s: a link or control refers to #%s, but no element has this id", name, r)
		}
	}
}
