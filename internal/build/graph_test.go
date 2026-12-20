package build

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loganrf/semiotics/internal/config"
)

// TestGraph checks GRAPH-1 to GRAPH-4 and the outlinks.
func TestGraph(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "index.md", "Home. [[A]] [[A]] [[B]] [[index]] [[Missing]] [[file.pdf]] [[Hidden]]\n")
	write(t, repo, "A.md", "---\ntags: [x]\n---\nA links to ![[B]].\n")
	write(t, repo, "Folder/B.md", "B links home: [[index]].\n")
	write(t, repo, "Hidden.md", "---\npublish: false\n---\nSecret [[A]].\n")
	write(t, repo, "file.pdf", "%PDF")
	res, out := runBuild(t, repo, nil)
	if !res.OK() {
		t.Fatal(res.Errors)
	}
	var g struct {
		Nodes []struct {
			ID     int      `json:"id"`
			URL    string   `json:"url"`
			Title  string   `json:"title"`
			Tags   []string `json:"tags"`
			Folder string   `json:"folder"`
		} `json:"nodes"`
		Edges []struct{ Source, Target int } `json:"edges"`
	}
	if err := json.Unmarshal([]byte(readOut(t, out, "/_semiotics/graph.json")), &g); err != nil {
		t.Fatal(err)
	}
	url := map[int]string{}
	for _, n := range g.Nodes {
		url[n.ID] = n.URL
	}
	if len(g.Nodes) != 3 {
		t.Errorf("nodes: %+v", g.Nodes)
	}
	var edges []string
	for _, e := range g.Edges {
		edges = append(edges, url[e.Source]+">"+url[e.Target])
	}
	want := "/>/a/ />/folder/b/ /a/>/folder/b/ /folder/b/>/"
	got := strings.Join(sortedCopy(edges), " ")
	if got != want {
		t.Errorf("edges:\n got %s\nwant %s", got, want)
	}
	for _, n := range g.Nodes {
		if n.URL == "/a/" && (len(n.Tags) != 1 || n.Tags[0] != "x" || n.Folder != "/") {
			t.Errorf("node A: %+v", n)
		}
		if n.URL == "/folder/b/" && n.Folder != "/folder/" {
			t.Errorf("node B: %+v", n)
		}
	}
	page := readOut(t, out, "/graph/index.html")
	if !strings.Contains(page, `data-mode="global"`) {
		t.Errorf("graph page: %s", page)
	}
	builtinOut := t.TempDir()
	if r := Run(Input{RepoRoot: repo, Env: &config.Env{Domain: "notes.example.com", Scheme: "https"},
		BuildID: "b", OutDir: builtinOut, Write: true}); !r.OK() {
		t.Fatal(r.Errors)
	}
	note := readOut(t, builtinOut, "/a/index.html")
	if !strings.Contains(note, "Links from this page") || !strings.Contains(note, `data-mode="local"`) {
		t.Error("note page: no outlinks or no local graph")
	}

	// GRAPH-4: with features.graph: false, no graph files.
	write(t, repo, "semiotics.yml", "features:\n  graph: false\n")
	res, out = runBuild(t, repo, nil)
	if !res.OK() {
		t.Fatal(res.Errors)
	}
	for _, p := range []string{"_semiotics/graph.json", "graph/index.html"} {
		if _, err := os.Stat(filepath.Join(out, SiteDir, p)); err == nil {
			t.Errorf("%s exists with features.graph: false", p)
		}
	}

	// URL-4: a note at the graph URL.
	write(t, repo, "semiotics.yml", "")
	write(t, repo, "Graph.md", "A note named Graph.\n")
	res, _ = runBuild(t, repo, nil)
	if codes(res.Errors)["E-ROUTE"] != 1 || !strings.Contains(res.Errors[0].Message, "graph.path") {
		t.Errorf("want E-ROUTE that names graph.path, got %v", res.Errors)
	}
	write(t, repo, "semiotics.yml", "graph:\n  path: map\n  depth: 2\n")
	res, out = runBuild(t, repo, nil)
	if !res.OK() {
		t.Fatal(res.Errors)
	}
	readOut(t, out, "/map/index.html")
	write(t, repo, "semiotics.yml", "graph:\n  depth: 4\n")
	if res, _ = runBuild(t, repo, nil); codes(res.Errors)["E-CONFIG"] != 1 {
		t.Errorf("graph.depth 4: %v", res.Errors)
	}
}

func sortedCopy(s []string) []string {
	out := append([]string(nil), s...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
