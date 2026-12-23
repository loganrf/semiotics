package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/loganrf/semiotics/internal/slug"
	"go.yaml.in/yaml/v3"
)

// SiteFile is the name of the repository configuration file.
const SiteFile = "semiotics.yml"

// Site is the resolved site configuration: semiotics.yml, the environment
// overrides, and the defaults (section 6.1).
type Site struct {
	ContentRoot string // repository-relative, clean, "." for the root
	Home        string // repository-relative path, or empty for automatic

	Title       string
	Description string
	Language    string
	Author      string
	Timezone    *time.Location
	TimezoneID  string
	Image       string
	Indexing    bool

	ThemePath string // repository-relative or absolute container path; empty: built-in
	CustomCSS string // repository-relative
	Params    map[string]any

	PublishMode        string // all | opt-in
	PublishInclude     []string
	PublishExclude     []string
	PublishAttachments string // referenced | all

	HardLineBreaks    bool
	RawHTML           bool
	UnsupportedBlocks string // hide | code

	Lowercase bool
	TagsPath  string

	Features map[string]bool

	FeedInclude []string
	FeedSort    string // updated | created
	FeedLimit   int
	FeedContent string // summary | full

	GraphPath  string // URL prefix of the global graph page (GRAPH-4)
	GraphDepth int    // depth of the local graph (GRAPH-5)

	// Bases (section 12.8).
	BasesPages             string   // referenced | none (BASE-4)
	BasesMaxRows           int      // rows in a view without a limit (BASE-29)
	BasesPrivateProperties []string // properties that a base must not read (BASE-13)
}

// Problem is a configuration error or warning with its location.
type Problem struct {
	Key     string
	Line    int
	Message string
}

func (p Problem) Error() string {
	if p.Line > 0 {
		return fmt.Sprintf("%s (line %d): %s", p.Key, p.Line, p.Message)
	}
	return fmt.Sprintf("%s: %s", p.Key, p.Message)
}

// FeatureNames are the keys of features in semiotics.yml.
var FeatureNames = []string{"backlinks", "toc", "search", "feed", "math", "mermaid", "graph", "bases"}

// schema describes semiotics.yml. A leaf is a kind name.
var schema = map[string]any{
	"content_root": "string",
	"home":         "string",
	"site": map[string]any{
		"title": "string", "description": "string", "language": "string",
		"author": "string", "timezone": "string", "image": "string", "indexing": "bool",
	},
	"theme": map[string]any{
		"path": "string", "custom_css": "string", "params": "map",
	},
	"publish": map[string]any{
		"mode": "string", "include": "list", "exclude": "list", "attachments": "string",
	},
	"markdown": map[string]any{
		"hard_line_breaks": "bool", "raw_html": "bool", "unsupported_blocks": "string",
	},
	"urls": map[string]any{
		"lowercase": "bool", "tags_path": "string",
	},
	"features": map[string]any{
		"backlinks": "bool", "toc": "bool", "search": "bool", "feed": "bool", "math": "bool", "mermaid": "bool",
		"graph": "bool", "bases": "bool",
	},
	"bases": map[string]any{
		"pages": "string", "max_rows": "int", "private_properties": "list",
	},
	"graph": map[string]any{
		"path": "string", "depth": "int",
	},
	"feed": map[string]any{
		"include": "list", "sort": "string", "limit": "int", "content": "string",
	},
}

// DefaultSite returns the defaults of section 6.4.
func DefaultSite() *Site {
	s := &Site{
		ContentRoot:        ".",
		Language:           "en",
		Timezone:           time.UTC,
		TimezoneID:         "UTC",
		Indexing:           true,
		Params:             map[string]any{},
		PublishMode:        "all",
		PublishAttachments: "referenced",
		HardLineBreaks:     true,
		RawHTML:            true,
		UnsupportedBlocks:  "hide",
		Lowercase:          true,
		TagsPath:           "tags",
		Features:           map[string]bool{},
		FeedInclude:        []string{"**"},
		FeedSort:           "updated",
		FeedLimit:          20,
		FeedContent:        "summary",
		GraphPath:          "graph",
		GraphDepth:         1,
		BasesPages:         "referenced",
		BasesMaxRows:       1000,
	}
	for _, f := range FeatureNames {
		s.Features[f] = true
	}
	return s
}

// LoadSite reads semiotics.yml from the repository root (if it exists) and
// applies the environment overrides. It returns errors (CFG-4) and warnings (CFG-5).
func LoadSite(repoRoot string, env *Env) (*Site, []Problem, []Problem) {
	s := DefaultSite()
	var errs, warns []Problem
	data, err := os.ReadFile(path.Join(repoRoot, SiteFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, Problem{Key: SiteFile, Message: err.Error()})
		return s, errs, warns
	}
	if err == nil && len(bytes.TrimSpace(data)) > 0 {
		e, w := parseSite(data, s)
		errs = append(errs, e...)
		warns = append(warns, w...)
	}
	if env != nil {
		if env.ContentRoot != "" {
			s.ContentRoot = env.ContentRoot
		}
		if env.HomeNote != "" {
			s.Home = env.HomeNote
		}
		if env.ThemePath != "" {
			s.ThemePath = env.ThemePath
		}
	}
	errs = append(errs, s.validate()...)
	return s, errs, warns
}

func parseSite(data []byte, s *Site) (errs, warns []Problem) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return []Problem{{Key: SiteFile, Message: "not valid YAML: " + err.Error()}}, nil
	}
	if len(doc.Content) == 0 {
		return nil, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return []Problem{{Key: SiteFile, Line: root.Line, Message: "the file must be a mapping of keys to values"}}, nil
	}
	checkNode(root, schema, "", &errs, &warns)
	if len(errs) > 0 {
		return errs, warns
	}
	var raw struct {
		ContentRoot *string `yaml:"content_root"`
		Home        *string `yaml:"home"`
		Site        struct {
			Title, Description, Language, Author, Timezone, Image *string
			Indexing                                              *bool
		} `yaml:"site"`
		Theme struct {
			Path      *string        `yaml:"path"`
			CustomCSS *string        `yaml:"custom_css"`
			Params    map[string]any `yaml:"params"`
		} `yaml:"theme"`
		Publish struct {
			Mode        *string  `yaml:"mode"`
			Include     []string `yaml:"include"`
			Exclude     []string `yaml:"exclude"`
			Attachments *string  `yaml:"attachments"`
		} `yaml:"publish"`
		Markdown struct {
			HardLineBreaks    *bool   `yaml:"hard_line_breaks"`
			RawHTML           *bool   `yaml:"raw_html"`
			UnsupportedBlocks *string `yaml:"unsupported_blocks"`
		} `yaml:"markdown"`
		URLs struct {
			Lowercase *bool   `yaml:"lowercase"`
			TagsPath  *string `yaml:"tags_path"`
		} `yaml:"urls"`
		Features map[string]bool `yaml:"features"`
		Feed     struct {
			Include []string `yaml:"include"`
			Sort    *string  `yaml:"sort"`
			Limit   *int     `yaml:"limit"`
			Content *string  `yaml:"content"`
		} `yaml:"feed"`
		Graph struct {
			Path  *string `yaml:"path"`
			Depth *int    `yaml:"depth"`
		} `yaml:"graph"`
		Bases struct {
			Pages             *string  `yaml:"pages"`
			MaxRows           *int     `yaml:"max_rows"`
			PrivateProperties []string `yaml:"private_properties"`
		} `yaml:"bases"`
	}
	if err := root.Decode(&raw); err != nil {
		return []Problem{{Key: SiteFile, Message: err.Error()}}, warns
	}
	setStr := func(dst *string, v *string) {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	setBool := func(dst *bool, v *bool) {
		if v != nil {
			*dst = *v
		}
	}
	setStr(&s.ContentRoot, raw.ContentRoot)
	setStr(&s.Home, raw.Home)
	setStr(&s.Title, raw.Site.Title)
	setStr(&s.Description, raw.Site.Description)
	setStr(&s.Language, raw.Site.Language)
	setStr(&s.Author, raw.Site.Author)
	setStr(&s.TimezoneID, raw.Site.Timezone)
	setStr(&s.Image, raw.Site.Image)
	setBool(&s.Indexing, raw.Site.Indexing)
	setStr(&s.ThemePath, raw.Theme.Path)
	setStr(&s.CustomCSS, raw.Theme.CustomCSS)
	if raw.Theme.Params != nil {
		s.Params = raw.Theme.Params
	}
	setStr(&s.PublishMode, raw.Publish.Mode)
	if raw.Publish.Include != nil {
		s.PublishInclude = raw.Publish.Include
	}
	if raw.Publish.Exclude != nil {
		s.PublishExclude = raw.Publish.Exclude
	}
	setStr(&s.PublishAttachments, raw.Publish.Attachments)
	setBool(&s.HardLineBreaks, raw.Markdown.HardLineBreaks)
	setBool(&s.RawHTML, raw.Markdown.RawHTML)
	setStr(&s.UnsupportedBlocks, raw.Markdown.UnsupportedBlocks)
	setBool(&s.Lowercase, raw.URLs.Lowercase)
	setStr(&s.TagsPath, raw.URLs.TagsPath)
	for k, v := range raw.Features {
		s.Features[k] = v
	}
	if raw.Feed.Include != nil {
		s.FeedInclude = raw.Feed.Include
	}
	setStr(&s.FeedSort, raw.Feed.Sort)
	if raw.Feed.Limit != nil {
		s.FeedLimit = *raw.Feed.Limit
	}
	setStr(&s.FeedContent, raw.Feed.Content)
	setStr(&s.GraphPath, raw.Graph.Path)
	if raw.Graph.Depth != nil {
		s.GraphDepth = *raw.Graph.Depth
	}
	setStr(&s.BasesPages, raw.Bases.Pages)
	if raw.Bases.MaxRows != nil {
		s.BasesMaxRows = *raw.Bases.MaxRows
	}
	if raw.Bases.PrivateProperties != nil {
		s.BasesPrivateProperties = raw.Bases.PrivateProperties
	}
	return errs, warns
}

// checkNode compares a mapping node with the schema. Unknown keys are
// warnings (CFG-5). Values with an incorrect type are errors (CFG-4).
func checkNode(n *yaml.Node, sch map[string]any, prefix string, errs, warns *[]Problem) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		key := prefix + k.Value
		want, ok := sch[k.Value]
		if !ok {
			*warns = append(*warns, Problem{Key: key, Line: k.Line, Message: "unknown key (W-CONFIG-KEY)"})
			continue
		}
		if v.Kind == yaml.ScalarNode && v.Tag == "!!null" {
			continue
		}
		switch w := want.(type) {
		case map[string]any:
			if v.Kind != yaml.MappingNode {
				*errs = append(*errs, Problem{Key: key, Line: v.Line, Message: "must be a mapping"})
				continue
			}
			checkNode(v, w, key+".", errs, warns)
		case string:
			if msg := checkKind(v, w); msg != "" {
				*errs = append(*errs, Problem{Key: key, Line: v.Line, Message: msg})
			}
		}
	}
}

func checkKind(v *yaml.Node, kind string) string {
	switch kind {
	case "string":
		if v.Kind != yaml.ScalarNode || (v.Tag != "!!str" && v.Tag != "!!int" && v.Tag != "!!float") {
			return "must be text"
		}
	case "bool":
		if v.Kind != yaml.ScalarNode || v.Tag != "!!bool" {
			return "must be true or false"
		}
	case "int":
		if v.Kind != yaml.ScalarNode || v.Tag != "!!int" {
			return "must be an integer"
		}
	case "list":
		if v.Kind != yaml.SequenceNode {
			return "must be a list"
		}
		for _, c := range v.Content {
			if c.Kind != yaml.ScalarNode {
				return "must be a list of text values"
			}
		}
	case "map":
		if v.Kind != yaml.MappingNode {
			return "must be a mapping"
		}
	}
	return ""
}

func oneOf(key, v string, allowed ...string) *Problem {
	for _, a := range allowed {
		if v == a {
			return nil
		}
	}
	return &Problem{Key: key, Message: fmt.Sprintf("%q must be one of: %s", v, strings.Join(allowed, ", "))}
}

func (s *Site) validate() []Problem {
	var errs []Problem
	add := func(p *Problem) {
		if p != nil {
			errs = append(errs, *p)
		}
	}
	add(oneOf("publish.mode", s.PublishMode, "all", "opt-in"))
	add(oneOf("publish.attachments", s.PublishAttachments, "referenced", "all"))
	add(oneOf("markdown.unsupported_blocks", s.UnsupportedBlocks, "hide", "code"))
	add(oneOf("feed.sort", s.FeedSort, "updated", "created"))
	add(oneOf("feed.content", s.FeedContent, "summary", "full"))
	add(oneOf("bases.pages", s.BasesPages, "referenced", "none"))
	if s.BasesMaxRows < 1 || s.BasesMaxRows > 10000 {
		errs = append(errs, Problem{Key: "bases.max_rows", Message: fmt.Sprintf("%d must be 1 to 10000", s.BasesMaxRows)})
	}
	if s.FeedLimit < 0 {
		errs = append(errs, Problem{Key: "feed.limit", Message: "must not be negative"})
	}
	if s.TimezoneID == "" {
		s.TimezoneID = "UTC"
	}
	loc, err := time.LoadLocation(s.TimezoneID)
	if err != nil {
		errs = append(errs, Problem{Key: "site.timezone", Message: fmt.Sprintf("%q is not an IANA time zone", s.TimezoneID)})
	} else {
		s.Timezone = loc
	}
	tp := strings.Trim(s.TagsPath, "/")
	if tp == "" || strings.Contains(tp, "/") || slug.Segment(tp, false) != tp || strings.HasPrefix(tp, "_") {
		errs = append(errs, Problem{Key: "urls.tags_path", Message: fmt.Sprintf("%q must be one URL segment of letters, digits, '-' or '_', and must not start with '_'", s.TagsPath)})
	} else {
		s.TagsPath = tp
	}
	gp := strings.Trim(s.GraphPath, "/")
	if gp == "" || strings.Contains(gp, "/") || slug.Segment(gp, false) != gp || strings.HasPrefix(gp, "_") {
		errs = append(errs, Problem{Key: "graph.path", Message: fmt.Sprintf("%q must be one URL segment of letters, digits, '-' or '_', and must not start with '_'", s.GraphPath)})
	} else if gp == s.TagsPath {
		errs = append(errs, Problem{Key: "graph.path", Message: "must not be the same as urls.tags_path"})
	} else {
		s.GraphPath = gp
	}
	if s.GraphDepth < 1 || s.GraphDepth > 3 {
		errs = append(errs, Problem{Key: "graph.depth", Message: fmt.Sprintf("%d must be 1, 2, or 3", s.GraphDepth)})
	}
	cr, err := CleanRel(s.ContentRoot)
	if err != nil {
		errs = append(errs, Problem{Key: "content_root", Message: err.Error()})
	} else {
		s.ContentRoot = cr
	}
	if s.Home != "" {
		h, err := CleanRel(s.Home)
		if err != nil || h == "." {
			errs = append(errs, Problem{Key: "home", Message: "must be a path in the repository"})
		} else {
			s.Home = h
		}
	}
	if s.CustomCSS != "" {
		c, err := CleanRel(s.CustomCSS)
		if err != nil || c == "." {
			errs = append(errs, Problem{Key: "theme.custom_css", Message: "must be a path in the repository"})
		} else {
			s.CustomCSS = c
		}
	}
	if s.ThemePath != "" && !strings.HasPrefix(s.ThemePath, "/") {
		t, err := CleanRel(s.ThemePath)
		if err != nil {
			errs = append(errs, Problem{Key: "theme.path", Message: err.Error()})
		} else {
			s.ThemePath = t
		}
	}
	var unknown []string
	for k := range s.Features {
		known := false
		for _, f := range FeatureNames {
			known = known || f == k
		}
		if !known {
			unknown = append(unknown, k)
		}
	}
	sort.Strings(unknown)
	for _, k := range unknown {
		delete(s.Features, k)
	}
	return errs
}

// CleanRel cleans a repository-relative path. It refuses paths that go
// above the repository root (SEC-3).
func CleanRel(p string) (string, error) {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	if strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("%q must be relative to the repository root", p)
	}
	c := path.Clean("/" + p)
	if c == "/" {
		return ".", nil
	}
	rel := strings.TrimPrefix(c, "/")
	if strings.HasPrefix(p, "..") || strings.Contains(p, "/../") || strings.HasSuffix(p, "/..") {
		// path.Clean with a leading "/" removes "..", so check the raw text.
		depth := 0
		for _, seg := range strings.Split(p, "/") {
			switch seg {
			case "..":
				depth--
			case ".", "":
			default:
				depth++
			}
			if depth < 0 {
				return "", fmt.Errorf("%q goes above the repository root", p)
			}
		}
	}
	return rel, nil
}
