package markdown

import (
	"fmt"
	"strings"
	"testing"
)

type fakeHost struct {
	docs     map[string]*Doc
	res      map[string]Resolution
	warnings []string
}

func (h *fakeHost) Resolve(from string, kind LinkKind, target string) Resolution {
	if target == "" {
		return Resolution{OK: true, IsNote: true, URL: "/" + strings.TrimSuffix(strings.ToLower(from), ".md") + "/", Key: from, Title: from}
	}
	if r, ok := h.res[target]; ok {
		return r
	}
	return Resolution{Missing: true}
}
func (h *fakeHost) Doc(key string) *Doc { return h.docs[key] }
func (h *fakeHost) Warn(from string, line int, code, msg string) {
	h.warnings = append(h.warnings, fmt.Sprintf("%s %s:%d %s", code, from, line, msg))
}
func (h *fakeHost) Debug(from string, line int, msg string) {}
func (h *fakeHost) Base(req BaseRequest) []byte {
	return []byte(`<div class="base" data-seq="` + itoa(req.Seq) + `" data-view="` + req.View + `"></div>` + "\n")
}
func (h *fakeHost) TagURL(name string) string { return "/tags/" + strings.ToLower(name) + "/" }
func (h *fakeHost) ImageSize(key string) (int, int, bool) {
	if key == "a.png" {
		return 400, 200, true
	}
	return 0, 0, false
}

func newHost(e *Engine) *fakeHost {
	h := &fakeHost{docs: map[string]*Doc{}, res: map[string]Resolution{}}
	other := e.Parse([]byte("# Other\n\nIntro.\n\n## Part two\n\nSecond part. ^blk\n\n## Part three\n\nThird.\n"), "Other", 0)
	h.docs["Other.md"] = other
	h.res["Other"] = Resolution{OK: true, IsNote: true, URL: "/other/", Key: "Other.md", Title: "Other"}
	h.res["Private"] = Resolution{OK: false}
	h.res["a.png"] = Resolution{OK: true, URL: "/a.png", Key: "a.png"}
	h.res["song.mp3"] = Resolution{OK: true, URL: "/song.mp3", Key: "song.mp3"}
	h.res["doc.pdf"] = Resolution{OK: true, URL: "/doc.pdf", Key: "doc.pdf"}
	h.res["Ünï Note"] = Resolution{OK: true, IsNote: true, URL: "/ünï-note/", Key: "Ünï Note.md", Title: "Ünï Note"}
	h.res["Self"] = Resolution{OK: true, IsNote: true, URL: "/self/", Key: "Self.md", Title: "Self"}
	h.docs["Self.md"] = e.Parse([]byte("![[Self]]\n"), "Self", 0)
	return h
}

func render(t *testing.T, e *Engine, h *fakeHost, src string) string {
	t.Helper()
	d := e.Parse([]byte(src), "Test", 0)
	return string(e.Render(d, h, RenderOptions{From: "Test.md"}))
}

func TestSyntax(t *testing.T) {
	e := New(Options{HardLineBreaks: true, RawHTML: true, UnsupportedBlocks: "hide"})
	h := newHost(e)
	cases := []struct {
		name, src string
		want      []string
		not       []string
	}{
		{"wikilink", "[[Other]]", []string{`<a href="/other/" class="internal-link">Other</a>`}, nil},
		{"wikilink label", "[[Other|the other]]", []string{`<a href="/other/" class="internal-link">the other</a>`}, nil},
		{"heading link", "[[Other#Part two]]", []string{`href="/other/#part-two"`, `>Other &gt; Part two<`}, nil},
		{"self heading link", "## Here\n\n[[#Here]]", []string{`href="/test/#here"`, `>Here</a>`}, nil},
		{"block link", "[[Other#^blk]]", []string{`href="/other/#block-blk"`}, nil},
		{"missing fragment", "[[Other#Nope]]", []string{`href="/other/"`}, nil},
		{"block id", "Para text ^abc1", []string{`<p id="block-abc1">Para text</p>`}, []string{"^abc1"}},
		{"block id list", "- item one ^li1\n- item two", []string{`<li id="block-li1">item one</li>`}, nil},
		{"note embed", "![[Other#Part two]]", []string{`<div class="embed" data-embed-src="/other/">`, `<h2>Part two</h2>`, "Second part.", `class="internal-link embed-link"`}, []string{"Third.", `<p><div`}},
		{"block embed", "![[Other#^blk]]", []string{"Second part.", `<div class="embed-content"><p`}, []string{"Intro."}},
		{"embed cycle", "![[Self]]", []string{`<div class="embed"`, `<a href="/self/" class="internal-link">Self</a>`}, nil},
		{"image embed", "![[a.png|A cat|200]]", []string{`<img src="/a.png" alt="A cat" width="200" height="100" loading="lazy" decoding="async">`}, nil},
		{"image size", "![[a.png|300x50]]", []string{`width="300" height="50"`, `alt=""`}, nil},
		{"audio", "![[song.mp3]]", []string{`<audio controls preload="metadata" src="/song.mp3"></audio>`}, nil},
		{"pdf", "![[doc.pdf#page=3]]", []string{`<iframe src="/doc.pdf#page=3"`}, nil},
		{"unresolved", "[[Nowhere]] and [[Private|secret label]]", []string{`<span class="internal-link is-unresolved">Nowhere</span>`, `<span class="internal-link is-unresolved">secret label</span>`}, nil},
		{"unpublished embed", "![[Private]]", []string{`<span class="internal-link is-unresolved">Private</span>`}, nil},
		{"callout", "> [!tldr] Summary here\n> Body text", []string{`<div class="callout" data-callout="tldr" data-callout-kind="abstract">`, `<div class="callout-title">Summary here</div>`, `<div class="callout-content">`, "Body text"}, nil},
		{"callout default title", "> [!WARNING]\n> careful", []string{`data-callout="warning" data-callout-kind="warning"`, `<div class="callout-title">Warning</div>`}, nil},
		{"callout fold", "> [!faq]- Why?\n> Because.", []string{`<details class="callout" data-callout="faq" data-callout-kind="question">`, `<summary class="callout-title">Why?</summary>`, `</div></details>`}, []string{" open"}},
		{"callout open", "> [!faq]+ Why?\n> Because.", []string{`data-callout-kind="question" open>`}, nil},
		{"callout custom", "> [!recipe] Soup\n> x", []string{`data-callout="recipe" data-callout-kind="note"`}, nil},
		{"nested callout", "> [!note] Outer\n> > [!tip] Inner\n> > text", []string{`data-callout="note"`, `data-callout="tip"`}, nil},
		{"plain quote", "> just a quote", []string{"<blockquote>"}, nil},
		{"highlight", "a ==marked== b", []string{"<mark>marked</mark>"}, nil},
		{"comment", "keep %%hidden%% this\n\n%%\nblock secret\n%%\nafter", []string{"keep  this", "after"}, []string{"hidden", "secret"}},
		{"comment in code", "`%%x%%` and\n```\n%%y%%\n```", []string{"%%x%%", "%%y%%"}, nil},
		{"tag", "text #topic/sub and #2024 and a#b", []string{`<a href="/tags/topic/sub/" class="tag">#topic/sub</a>`, "#2024", "a#b"}, []string{`/tags/2024/`}},
		{"inline math", "Euler $e^{i\\pi}+1=0$ costs $5 and $10", []string{`<span class="math math-inline">\(e^{i\pi}+1=0\)</span>`, "costs $5 and $10"}, nil},
		{"block math", "$$\na^2 + b^2\n$$", []string{`<div class="math math-display">\[a^2 + b^2\]</div>`}, nil},
		{"one-line block math", "$$x < y$$", []string{`\[x &lt; y\]`}, nil},
		{"mermaid", "```mermaid\ngraph TD; A-->B\n```", []string{`<pre class="mermaid">graph TD; A--&gt;B`}, nil},
		{"dataview hidden", "```dataview\nLIST\n```", nil, []string{"LIST"}},
		{"code highlight", "```go\nfunc main() {}\n```", []string{`<div class="code-block" data-lang="go"><pre class="chroma">`}, []string{"style="}},
		{"tasks", "- [ ] todo\n- [x] done\n- [-] cancelled", []string{`<li class="task-list-item" data-task=" ">`, `data-task="x"`, `checked`, `data-task="-"`}, nil},
		{"footnote", "Text[^1].\n\n[^1]: Note.", []string{`class="footnote-ref"`, "Note."}, nil},
		{"inline footnote", "Text^[inline note] here.", []string{`class="footnote-ref"`, "inline note"}, []string{"^["}},
		{"strike and table", "~~gone~~\n\n| a | b |\n|---|---|\n| [[Other\\|x]] | 2 |", []string{"<del>gone</del>", "<table>", `class="internal-link">x</a>`}, nil},
		{"md link", "[see](Other.md) [ext](https://example.com)", nil, nil},
		{"hard break", "line one\nline two", []string{"line one<br>"}, nil},
		{"escaped wikilink", `\[[Other]]`, nil, []string{"internal-link"}},
		{"unicode", "[[Ünï Note]]", []string{`href="/%C3%BCn%C3%AF-note/"`}, nil},
		{"raw html", "<b>bold</b>", []string{"<b>bold</b>"}, nil},
		{"autolink", "see https://example.com/x#frag now", []string{`<a href="https://example.com/x#frag" class="external-link" rel="noopener">`}, []string{`class="tag"`}},
	}
	h.res["Other.md"] = h.res["Other"]
	for _, c := range cases {
		got := render(t, e, h, c.src)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: output does not contain %q\n%s", c.name, w, got)
			}
		}
		for _, w := range c.not {
			if strings.Contains(got, w) {
				t.Errorf("%s: output contains %q\n%s", c.name, w, got)
			}
		}
	}
	got := render(t, e, h, "[see](Other.md) [ext](https://example.com)")
	if !strings.Contains(got, `<a href="/other/" class="internal-link">see</a>`) || !strings.Contains(got, `class="external-link" rel="noopener"`) {
		t.Errorf("md link: %s", got)
	}
}

func TestRawHTMLOff(t *testing.T) {
	e := New(Options{RawHTML: false})
	h := newHost(e)
	got := render(t, e, h, "<script>alert(1)</script>\n\ntext <b>x</b>")
	if strings.Contains(got, "<script>") || strings.Contains(got, "<b>") || !strings.Contains(got, "&lt;script&gt;") {
		t.Errorf("raw HTML not escaped: %s", got)
	}
}

func TestParseData(t *testing.T) {
	e := New(Options{})
	d := e.Parse([]byte("# Test\n\nFirst para with [[A]] and #tag.\n\n## Sub\n\n![[B#x]] ![[pic.png]]\n\n[m](c.md)\n\n$x$\n"), "Test", 3)
	if len(d.Headings) != 1 || d.Headings[0].ID != "sub" {
		t.Errorf("headings = %+v (title heading must be removed)", d.Headings)
	}
	if d.Summary != "First para with A and #tag." {
		t.Errorf("summary = %q", d.Summary)
	}
	if len(d.Links) != 4 || d.Links[0].Line != 6 {
		t.Errorf("links = %+v", d.Links)
	}
	if len(d.Tags) != 1 || !d.HasMath {
		t.Errorf("tags/math: %v %v", d.Tags, d.HasMath)
	}
	if strings.Contains(d.Text, "Test") || !strings.Contains(d.Text, "First para") {
		t.Errorf("text = %q", d.Text)
	}
}

func TestDuplicateHeadingIDs(t *testing.T) {
	e := New(Options{})
	d := e.Parse([]byte("## A\n\n## A\n\n## A\n"), "x", 0)
	var ids []string
	for _, h := range d.Headings {
		ids = append(ids, h.ID)
	}
	if strings.Join(ids, ",") != "a,a-1,a-2" {
		t.Errorf("ids = %v", ids)
	}
}

// TestBases checks HTML-4 and BASE-5: a base block never shows as code.
func TestBases(t *testing.T) {
	src := "# T\n\n```base\nfilters: 'file.inFolder(\"Secret\")'\n```\n\n![[Books.base#Shelf]]\n\n![[Books.base]]\n"
	for _, unsupported := range []string{"hide", "code"} {
		e := New(Options{UnsupportedBlocks: unsupported, Bases: true})
		h := newHost(e)
		h.res["Books.base"] = Resolution{OK: true, IsBase: true, Key: "Books.base", URL: "/books/"}
		d := e.Parse([]byte(src), "T", 0)
		out := string(e.Render(d, h, RenderOptions{From: "T.md"}))
		want := `<div class="base" data-seq="1" data-view=""></div>` + "\n" +
			`<div class="base" data-seq="2" data-view="Shelf"></div>` + "\n" +
			`<div class="base" data-seq="3" data-view=""></div>`
		if !strings.Contains(out, want) || strings.Contains(out, "inFolder") || strings.Contains(out, "<p><div") {
			t.Errorf("bases on, %s:\n%s", unsupported, out)
		}
		if d.BaseBlocks != 1 || strings.Contains(d.Text, "inFolder") {
			t.Errorf("BaseBlocks %d, text %q", d.BaseBlocks, d.Text)
		}

		e = New(Options{UnsupportedBlocks: unsupported, Bases: false})
		h = newHost(e)
		h.res["Books.base"] = Resolution{IsBase: true, Unsupported: true, Key: "Books.base"}
		d = e.Parse([]byte(src), "T", 0)
		out = string(e.Render(d, h, RenderOptions{From: "T.md"}))
		if strings.Contains(out, "inFolder") || strings.Contains(out, `class="base"`) ||
			!strings.Contains(out, `<span class="internal-link is-unresolved">Books.base</span>`) {
			t.Errorf("bases off, %s:\n%s", unsupported, out)
		}
		if len(h.warnings) != 2 || !strings.HasPrefix(h.warnings[0], "W-UNSUPPORTED") {
			t.Errorf("bases off, %s: %v", unsupported, h.warnings)
		}
	}
}
