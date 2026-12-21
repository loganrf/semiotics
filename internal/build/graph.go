package build

import (
	"encoding/json"
	"sort"
)

type graphNode struct {
	ID     int      `json:"id"`
	URL    string   `json:"url"`
	Title  string   `json:"title"`
	Tags   []string `json:"tags"`
	Folder string   `json:"folder"`
}

type graphEdge struct {
	Source int `json:"source"`
	Target int `json:"target"`
}

// graphData makes /_semiotics/graph.json (GRAPH-1 to GRAPH-3). It has only
// published notes, and only links between them.
func (b *builder) graphData() []byte {
	out := struct {
		Nodes []graphNode `json:"nodes"`
		Edges []graphEdge `json:"edges"`
	}{Nodes: make([]graphNode, 0, len(b.order)), Edges: make([]graphEdge, 0, len(b.edges))}
	for i, ns := range b.order {
		n := graphNode{ID: i, URL: escapePath(ns.page.URL), Title: ns.page.Title, Tags: []string{}}
		for _, t := range ns.page.Tags {
			n.Tags = append(n.Tags, t.Name)
		}
		if ns.folder != nil {
			n.Folder = escapePath(ns.folder.url)
		}
		out.Nodes = append(out.Nodes, n)
	}
	edges := append([][2]int(nil), b.edges...)
	sort.Slice(edges, func(i, j int) bool {
		if edges[i][0] != edges[j][0] {
			return edges[i][0] < edges[j][0]
		}
		return edges[i][1] < edges[j][1]
	})
	for _, e := range edges {
		out.Edges = append(out.Edges, graphEdge{Source: e[0], Target: e[1]})
	}
	data, _ := json.Marshal(out)
	return data
}
