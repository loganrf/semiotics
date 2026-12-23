// Package model holds the template data (spec section 13.4). The template
// data is a public interface (THM-8): do not remove or rename fields
// without a new major version.
package model

import (
	"html/template"
	"time"
)

// Data is the root value of each template.
type Data struct {
	Site *Site
	Page *Page
}

// Site holds values for all pages.
type Site struct {
	Title       string
	Description string
	Language    string
	Author      string
	BaseURL     string // scheme://domain, without a final slash
	Home        *Page
	Root        *Folder
	Tags        []*Tag // all tags at all levels, sorted by name
	Recent      []*Page
	Params      map[string]any
	Features    map[string]bool // backlinks, toc, search, feed, math, mermaid
	CustomCSS   string          // URL of the custom CSS file, or empty
	SearchURL   string          // URL of the search index, or empty if search is off
	FeedURL     string          // URL of the feed, or empty if the feed is off
	TagsURL     string          // URL of the tag list
	// Graph view (section 12.7). Empty URLs if features.graph is false.
	GraphURL     string // URL of the global graph page
	GraphDataURL string // URL of graph.json
	GraphDepth   int    // graph.depth
	Build        BuildInfo
	Timezone     *time.Location
}

// BuildInfo identifies the build.
type BuildInfo struct {
	ID      string
	Commit  string
	Time    time.Time
	Version string
}

// Page is one page of the site.
type Page struct {
	Kind           string // home, note, folder, tag, tags, graph, base, 404
	Title          string
	URL            string // path, for example /projects/my-note/
	Permalink      string // absolute URL
	Description    string
	Summary        string // plain text: description, or the first paragraph
	Content        template.HTML
	TOC            []Heading
	ShowTOC        bool // features.toc and the toc property
	Tags           []*Tag
	Backlinks      []*Page
	Outlinks       []*Page // published notes that the note links to or embeds
	Created        time.Time
	Updated        time.Time
	Folder         *Folder
	Tag            *Tag
	Breadcrumbs    []Link
	SourcePath     string
	CSSClasses     []string
	Image          string
	NoIndex        bool
	HasMath        bool
	HasMermaid     bool
	HasBases       bool // the content has a base output (section 12.8). Added in v1.4.
	WordCount      int
	ReadingMinutes int
	Params         map[string]any
}

// Heading is one item of the table of contents.
type Heading struct {
	Level int
	Text  string
	ID    string
}

// Link is a title and a URL.
type Link struct {
	Title string
	URL   string
}

// Folder is a folder of the content root.
type Folder struct {
	Title   string
	URL     string
	Path    string // repository path
	Notes   []*Page
	Folders []*Folder
	Index   *Page // the folder note, or nil
	Parent  *Folder
}

// Tag is a tag with its pages.
type Tag struct {
	Name     string // full name, lowercase, for example a/b
	Title    string // spelling for display
	URL      string
	Pages    []*Page // with the pages of the tags below this tag
	Children []*Tag
	Count    int
	Parent   *Tag
}
