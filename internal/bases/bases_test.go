package bases

import (
	"strings"
	"testing"
	"time"
)

type testHost struct {
	warnings []string
	refs     []string
}

func (h *testHost) ImageSize(key string) (int, int, bool) {
	if strings.HasSuffix(key, ".png") {
		return 40, 30, true
	}
	return 0, 0, false
}
func (h *testHost) Reference(key string)            { h.refs = append(h.refs, key) }
func (h *testHost) Warn(line int, code, msg string) { h.warnings = append(h.warnings, code+": "+msg) }

var now = time.Date(2026, 12, 23, 10, 30, 0, 0, time.UTC)

func note(rel string, props map[string]any, tags ...string) *File {
	f := NewFile(rel, rel)
	f.URL = "/" + strings.ToLower(strings.TrimSuffix(rel, ".md")) + "/"
	f.Props = props
	for k := range props {
		f.PropOrder = append(f.PropOrder, k)
	}
	f.Tags = tags
	return f
}

func testData() *Dataset {
	dune := note("Reading/Dune.md", map[string]any{"author": "Frank Herbert", "rating": 5, "finished": "2024-03-01", "cover": "dune.png"}, "book")
	emma := note("Reading/Emma.md", map[string]any{"author": "Jane Austen", "rating": 4, "finished": "2025-01-10"}, "book")
	idea := note("Ideas/Idea 2.md", map[string]any{"status": "open"}, "idea")
	idea10 := note("Ideas/Idea 10.md", map[string]any{"status": "done", "due": "2026-12-30"}, "idea/sub")
	img := NewFile("Reading/dune.png", "Reading/dune.png")
	img.URL = "/reading/dune.png"
	dune.Links = []LinkRef{{Target: "Emma", File: emma}, {Target: "Private note"}}
	emma.Backlinks = []*File{dune}
	files := map[string]*File{"emma": emma, "dune": dune, "dune.png": img, "idea 2": idea}
	return &Dataset{
		Rows: []*File{idea10, idea, dune, emma},
		Resolve: func(from *File, target string) *File {
			return files[strings.ToLower(strings.TrimSuffix(target, ".md"))]
		},
	}
}

func evalOn(t *testing.T, ds *Dataset, row *File, expr string) Value {
	t.Helper()
	n, err := Parse(expr)
	if err != nil {
		t.Fatalf("parse %q: %v", expr, err)
	}
	q := &query{ds: ds, now: now, loc: time.UTC, rowEnvs: map[*File]*env{}, formulas: map[string]node{}}
	v, err := q.envFor(row).eval(n)
	if err != nil {
		t.Fatalf("eval %q: %v", expr, err)
	}
	return v
}

func TestExpressions(t *testing.T) {
	ds := testData()
	dune := ds.Rows[2]
	cases := map[string]string{
		`1 + 2 * 3`:                              "7",
		`"a" + 1`:                                "a1",
		`rating > 4 && author.contains("Frank")`: "true",
		`note.rating * 2`:                        "10",
		`note["author"].lower()`:                 "frank herbert",
		`file.name`:                              "Dune.md",
		`file.basename`:                          "Dune",
		`file.folder`:                            "Reading",
		`file.ext`:                               "md",
		`file.hasTag("book")`:                    "true",
		`file.hasTag("boo")`:                     "false",
		`file.inFolder("Reading")`:               "true",
		`file.inFolder("Read")`:                  "false",
		`file.hasLink("Emma")`:                   "true",
		`file.hasLink("Private note")`:           "false",
		`if(rating >= 5, "top", "ok")`:           "top",
		`rating >= 5 ? "top" : "ok"`:             "top",
		`date(finished).year`:                    "2024",
		`date(finished).format("Do MMMM YYYY")`:  "1st March 2024",
		`(today() - date(finished)).days`:        "1027",
		`(date("2025-01-01") + "1 month").format("YYYY-MM-DD")`: "2025-02-01",
		`now().format("HH:mm")`:                                 "10:30",
		`[1, 2, 3].map(value * 2).join("-")`:                    "2-4-6",
		`[3, 1, 2].sort()`:                                      "1, 2, 3",
		`[1, 2, 3, 4].filter(value % 2 == 0)`:                   "2, 4",
		`[1, 2, 3].reduce(acc + value, 0)`:                      "6",
		`[1, [2, 3]].flat().length`:                             "3",
		`["a", "b", "a"].unique()`:                              "a, b",
		`"hello world".title()`:                                 "Hello World",
		`"a-b-c".split("-", 2)`:                                 "a, b",
		`"a1b2".replace(/\d/g, "#")`:                            "a#b#",
		`"a1b2".replace(/\d/, "#")`:                             "a#b2",
		`/^\d{4}$/.matches("2024")`:                             "true",
		`(3.14159).round(2)`:                                    "3.14",
		`(2.5).toFixed(2)`:                                      "2.50",
		`max(1, 5, 3)`:                                          "5",
		`min(4, 2)`:                                             "2",
		`number("42") + 1`:                                      "43",
		`missing.isEmpty()`:                                     "true",
		`list("x").length`:                                      "1",
		`file.properties.keys().length`:                         "4",
		`escapeHTML("<b>")`:                                     "&lt;b&gt;",
		`duration("2 days").hours`:                              "48",
		`file.links.length`:                                     "2",
		`link("Emma").asFile().name`:                            "Emma.md",
		`file("Emma").hasTag("book")`:                           "true",
		`file("Private note")`:                                  "",
		`"x".isType("string")`:                                  "true",
		`(1).isTruthy()`:                                        "true",
		`!true`:                                                 "false",
		`-rating`:                                               "-5",
	}
	for expr, want := range cases {
		if got := evalOn(t, ds, dune, expr).String(); got != want {
			t.Errorf("%s = %q, want %q", expr, got, want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for _, src := range []string{`1 +`, `"open`, `foo(`, `/(?<=a)b/.matches("x")`, strings.Repeat("1+", MaxExprLen)} {
		if _, err := Parse(src); err == nil {
			t.Errorf("Parse(%q) has no error", src)
		}
	}
}

func render(t *testing.T, src, view string) (string, *testHost) {
	t.Helper()
	b, p := ParseBase([]byte(src), 0)
	h := &testHost{}
	res := Render(Request{Base: b, Problem: p, Data: testData(), This: nil, View: view, Seq: 1, Now: now,
		Loc: time.UTC, MaxRows: 1000, Host: h})
	return string(res.HTML), h
}

func TestTable(t *testing.T) {
	out, h := render(t, `
filters:
  and:
    - file.hasTag("book")
formulas:
  year: 'date(finished).year'
properties:
  note.author:
    displayName: Author
views:
  - type: table
    name: Shelf
    order: [file.name, author, formula.year, rating]
    sort:
      - property: rating
        direction: DESC
    summaries:
      rating: Average
`, "")
	if len(h.warnings) > 0 {
		t.Fatalf("warnings: %v", h.warnings)
	}
	for _, want := range []string{
		`<section class="base-view" data-base-layout="table" id="base-1-shelf">`,
		`<th scope="col">file name</th><th scope="col">Author</th><th scope="col">year</th><th scope="col">rating</th>`,
		`<tr><td><a href="/reading/dune/" class="internal-link">Dune</a></td><td>Frank Herbert</td><td>2024</td><td>5</td></tr>`,
		`<span class="base-summary-label">Average</span> <span class="base-summary-value">4.5</span>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output has no %s\n%s", want, out)
		}
	}
	if strings.Index(out, "Dune") > strings.Index(out, "Emma") {
		t.Errorf("sort by rating DESC: Dune must come first\n%s", out)
	}
	// BASE-2: no source in the output.
	for _, bad := range []string{"hasTag", "date(finished)", "formula.year"} {
		if strings.Contains(out, bad) {
			t.Errorf("output contains the source %q", bad)
		}
	}
}

func TestDefaultSortNatural(t *testing.T) {
	out, _ := render(t, `
filters: 'file.inFolder("Ideas")'
views:
  - type: list
    name: Ideas
    order: [file.name, status]
`, "")
	if strings.Index(out, "Idea 2") > strings.Index(out, "Idea 10") {
		t.Errorf("natural order: Idea 2 before Idea 10\n%s", out)
	}
	if !strings.Contains(out, `<ul class="base-list">`) || !strings.Contains(out, `<span class="base-list-prop">open</span>`) {
		t.Errorf("list output\n%s", out)
	}
}

func TestGroupsAndKanban(t *testing.T) {
	out, _ := render(t, `
views:
  - type: kanban
    name: Board
    groupBy:
      property: status
      direction: ASC
    groupOrder: [open, done, waiting]
    order: [file.name]
  - type: table
    name: Grouped
    groupBy: status
    order: [file.name]
`, "")
	if !strings.Contains(out, `<section class="base-kanban-column"><h4 class="base-group-title">waiting <span class="base-group-count">0</span></h4>`) {
		t.Errorf("kanban must show an empty column of groupOrder\n%s", out)
	}
	if strings.Index(out, ">open <") > strings.Index(out, ">done <") {
		t.Errorf("groupOrder not obeyed\n%s", out)
	}
	if !strings.Contains(out, `<th scope="rowgroup" colspan="1">None <span class="base-group-count">2</span></th>`) {
		t.Errorf("rows without a value go to the group None\n%s", out)
	}
	if strings.Index(out, ">None <") < strings.Index(out, `colspan="1">open`) {
		t.Errorf("None must be the last group\n%s", out)
	}
}

func TestCardsImage(t *testing.T) {
	out, h := render(t, `
filters: 'file.hasTag("book")'
views:
  - type: cards
    name: Covers
    image: note.cover
    order: [file.name, author]
`, "")
	want := `<div class="base-card-image"><img src="/reading/dune.png" alt="" width="40" height="30" loading="lazy" decoding="async"></div>`
	if !strings.Contains(out, want) {
		t.Errorf("no card image\n%s", out)
	}
	if len(h.refs) == 0 || h.refs[0] != "Reading/dune.png" {
		t.Errorf("the image must be referenced (BASE-16): %v", h.refs)
	}
}

func TestViewSelectAndUnsupported(t *testing.T) {
	src := `
views:
  - type: table
    name: One
  - type: map
    name: Places
    center: [1, 2]
`
	out, h := render(t, src, "Places")
	if strings.Contains(out, `id="base-1-one"`) || !strings.Contains(out, `data-base-layout="map" id="base-1-places"`) {
		t.Errorf("only the view Places\n%s", out)
	}
	if !strings.Contains(out, TextUnsupported) || len(h.warnings) != 1 || !strings.HasPrefix(h.warnings[0], "W-UNSUPPORTED") {
		t.Errorf("map view: %v\n%s", h.warnings, out)
	}
	_, h = render(t, src, "Nope")
	if len(h.warnings) == 0 || !strings.HasPrefix(h.warnings[0], "W-LINK-FRAGMENT") {
		t.Errorf("missing view: %v", h.warnings)
	}
}

func TestErrors(t *testing.T) {
	out, h := render(t, "views: [\n", "")
	if out != string(ErrorHTML()) || len(h.warnings) != 1 || !strings.HasPrefix(h.warnings[0], "W-BASE") {
		t.Errorf("YAML error: %q %v", out, h.warnings)
	}
	out, _ = render(t, "unknown: 1\n", "")
	if out != string(ErrorHTML()) {
		t.Errorf("unknown top-level key: %q", out)
	}
	// Unknown view keys are kept, not errors (BASE-43).
	out, h = render(t, "views:\n  - type: table\n    name: T\n    zoom: 3\n", "")
	if out == string(ErrorHTML()) || len(h.warnings) != 0 {
		t.Errorf("unknown view key: %q %v", out, h.warnings)
	}
	// A formula error is a cell error, one warning for each formula.
	out, h = render(t, "formulas:\n  bad: 'nosuch(1)'\nviews:\n  - type: table\n    order: [file.name, formula.bad]\n", "")
	if strings.Count(out, `<span class="base-error">Error</span>`) != 4 || len(h.warnings) != 1 || strings.Contains(out, "nosuch") {
		t.Errorf("formula error: %v\n%s", h.warnings, out)
	}
	// The step limit stops the base.
	out, h = render(t, "formulas:\n  big: '\"x\".repeat(1000000).split(\"\").map(value + value).length'\nviews:\n  - type: table\n    order: [formula.big]\n", "")
	if out != string(ErrorHTML()) {
		t.Errorf("step limit: %v\n%s", h.warnings, out)
	}
}

func TestUnresolvedLinkCell(t *testing.T) {
	out, _ := render(t, `
filters: 'file.name == "Dune.md"'
views:
  - type: table
    order: [file.links]
`, "")
	if !strings.Contains(out, `<a href="/reading/emma/" class="internal-link">Emma</a>, <span class="internal-link is-unresolved">Private note</span>`) {
		t.Errorf("links cell\n%s", out)
	}
}

func TestLimitAndEmpty(t *testing.T) {
	out, _ := render(t, "views:\n  - type: table\n    limit: 1\n", "")
	if !strings.Contains(out, "3 more results are not shown.") {
		t.Errorf("limit\n%s", out)
	}
	out, _ = render(t, "filters: 'false'\nviews:\n  - type: table\n", "")
	if !strings.Contains(out, TextNoResults) {
		t.Errorf("no results\n%s", out)
	}
}

func TestUsedNow(t *testing.T) {
	b, _ := ParseBase([]byte("formulas:\n  d: 'today()'\nviews:\n  - type: table\n    order: [formula.d]\n"), 0)
	res := Render(Request{Base: b, Data: testData(), Seq: 1, Now: now, Host: &testHost{}})
	if !res.UsedNow {
		t.Error("UsedNow must be true")
	}
}
