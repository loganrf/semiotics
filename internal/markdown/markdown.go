// Package markdown renders notes: CommonMark with GFM extensions and the
// Obsidian syntax of spec section 10.
package markdown

import (
	"bytes"
	"path"
	"strings"

	"github.com/loganrf/semiotics/internal/slug"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Options are the Markdown options of semiotics.yml.
type Options struct {
	HardLineBreaks    bool
	RawHTML           bool
	UnsupportedBlocks string // hide | code
	// Bases renders base blocks and base embeds (features.bases, section
	// 12.8). False: base blocks are unsupported blocks (BASE-5).
	Bases bool
}

// LinkKind is the kind of a link.
type LinkKind int

const (
	LinkWiki LinkKind = iota
	LinkEmbed
	LinkMarkdown
	LinkImage
)

// RawLink is a link in a note, before resolution.
type RawLink struct {
	Kind     LinkKind
	Target   string
	Fragment string
	Line     int
}

// Heading is a heading of the note body.
type Heading struct {
	Level int
	Text  string
	ID    string
}

// Doc is a parsed note.
type Doc struct {
	Source      []byte
	Root        ast.Node
	LineBase    int // file line number of the first source line, minus 1
	Headings    []Heading
	HeadingIDs  map[string]bool
	BlockIDs    map[string]bool
	Links       []RawLink
	Tags        []string // inline tags, as written
	HasMath     bool
	HasMermaid  bool
	Unsupported int
	// BaseBlocks counts the code blocks with the language base. They are
	// never shown as code (BASE-2).
	BaseBlocks int
	Summary    string // plain text of the first paragraph
	Text       string // plain text of the body, without embeds
	WordCount  int
	newlines   []int
}

// Line returns the file line number of a byte offset in Source.
func (d *Doc) Line(offset int) int {
	lo, hi := 0, len(d.newlines)
	for lo < hi {
		m := (lo + hi) / 2
		if d.newlines[m] < offset {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return d.LineBase + lo + 1
}

// Engine parses and renders notes. It is safe for concurrent use.
type Engine struct {
	opts   Options
	parser parser.Parser
}

// New makes an engine.
func New(opts Options) *Engine {
	p := parser.NewParser(
		parser.WithBlockParsers(parser.DefaultBlockParsers()...),
		parser.WithInlineParsers(parser.DefaultInlineParsers()...),
		parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
		parser.WithAutoHeadingID(),
	)
	p.AddOptions(
		parser.WithBlockParsers(
			util.Prioritized(&calloutParser{}, 799),
			util.Prioritized(&mathBlockParser{}, 699),
		),
		parser.WithInlineParsers(
			util.Prioritized(&taskParser{}, 50),
			util.Prioritized(&wikiLinkParser{}, 100),
			util.Prioritized(&highlightParser{}, 500),
			util.Prioritized(&tagParser{}, 500),
			util.Prioritized(&mathInlineParser{}, 500),
			util.Prioritized(&caretParser{}, 500),
		),
		parser.WithASTTransformers(util.Prioritized(&transformer{}, 10000)),
	)
	// Table, strikethrough, linkify (GFM without its task list) and footnotes.
	for _, ext := range []interface{ ExtendParser(parser.Parser) }{
		tableExt{}, strikeExt{}, linkifyExt{}, footnoteExt{},
	} {
		ext.ExtendParser(p)
	}
	return &Engine{opts: opts, parser: p}
}

type tableExt struct{}

func (tableExt) ExtendParser(p parser.Parser) {
	p.AddOptions(
		parser.WithParagraphTransformers(util.Prioritized(extension.NewTableParagraphTransformer(), 200)),
		parser.WithASTTransformers(
			util.Prioritized(extension.NewTableASTTransformer(), 0),
		),
	)
}

type strikeExt struct{}

func (strikeExt) ExtendParser(p parser.Parser) {
	p.AddOptions(parser.WithInlineParsers(util.Prioritized(extension.NewStrikethroughParser(), 500)))
}

type linkifyExt struct{}

func (linkifyExt) ExtendParser(p parser.Parser) {
	p.AddOptions(parser.WithInlineParsers(util.Prioritized(extension.NewLinkifyParser(), 999)))
}

type footnoteExt struct{}

func (footnoteExt) ExtendParser(p parser.Parser) {
	p.AddOptions(
		parser.WithBlockParsers(util.Prioritized(extension.NewFootnoteBlockParser(), 999)),
		parser.WithInlineParsers(util.Prioritized(extension.NewFootnoteParser(), 101)),
		parser.WithASTTransformers(util.Prioritized(extension.NewFootnoteASTTransformer(), 999)),
	)
}

var titleKey = parser.NewContextKey()
var docKey = parser.NewContextKey()

// Parse parses a note body. title is the page title (for TITLE-1).
// lineBase is the file line number of the first body line, minus 1.
func (e *Engine) Parse(body []byte, title string, lineBase int) *Doc {
	src := Preprocess(body)
	d := &Doc{
		Source:     src,
		LineBase:   lineBase,
		HeadingIDs: map[string]bool{},
		BlockIDs:   map[string]bool{},
	}
	for i, c := range src {
		if c == '\n' {
			d.newlines = append(d.newlines, i)
		}
	}
	pc := parser.NewContext(parser.WithIDs(newHeadingIDs()))
	pc.Set(titleKey, title)
	pc.Set(docKey, d)
	d.Root = e.parser.Parse(text.NewReader(src), parser.WithContext(pc))
	return d
}

// headingIDs makes heading ids (MD-3).
type headingIDs struct{ used map[string]bool }

func newHeadingIDs() *headingIDs { return &headingIDs{used: map[string]bool{}} }

func (h *headingIDs) Generate(value []byte, kind ast.NodeKind) []byte {
	base := slug.HeadingID(string(value))
	id := base
	for n := 1; h.used[id]; n++ {
		id = base + "-" + itoa(n)
	}
	h.used[id] = true
	return []byte(id)
}

func (h *headingIDs) Put(value []byte) { h.used[string(value)] = true }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// FragmentID returns the HTML id for a link fragment (LINK-2).
func FragmentID(fragment string) string {
	if fragment == "" {
		return ""
	}
	parts := strings.Split(fragment, "#")
	last := strings.TrimSpace(parts[len(parts)-1])
	if strings.HasPrefix(last, "^") {
		return "block-" + strings.TrimPrefix(last, "^")
	}
	return slug.HeadingID(last)
}

// HasAnchor tells if the doc has the heading or the block for an id.
func (d *Doc) HasAnchor(id string) bool {
	if strings.HasPrefix(id, "block-") && d.BlockIDs[strings.TrimPrefix(id, "block-")] {
		return true
	}
	return d.HeadingIDs[id]
}

// ---- transformer ----

type transformer struct{}

var unsupportedLangs = map[string]bool{"dataview": true, "dataviewjs": true, "tasks": true, "query": true}

func (t *transformer) Transform(root *ast.Document, reader text.Reader, pc parser.Context) {
	d, _ := pc.Get(docKey).(*Doc)
	if d == nil {
		return
	}
	src := reader.Source()
	title, _ := pc.Get(titleKey).(string)

	// TITLE-1: remove a first level-1 heading equal to the title.
	if h, ok := root.FirstChild().(*ast.Heading); ok && h.Level == 1 {
		if strings.EqualFold(strings.TrimSpace(PlainText(h, src)), strings.TrimSpace(title)) {
			root.RemoveChild(root, h)
		}
	}

	var blockIDs []*BlockID
	var embeds []*WikiLink
	var tasks []*TaskCheckBox
	var text strings.Builder
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			if n.Kind() == ast.KindParagraph || n.Kind() == ast.KindHeading || n.Kind() == ast.KindListItem {
				text.WriteByte('\n')
			}
			return ast.WalkContinue, nil
		}
		switch v := n.(type) {
		case *ast.Heading:
			id := ""
			if a, ok := v.AttributeString("id"); ok {
				if b, ok := a.([]byte); ok {
					id = string(b)
				}
			}
			d.Headings = append(d.Headings, Heading{Level: v.Level, Text: PlainText(v, src), ID: id})
			d.HeadingIDs[id] = true
		case *BlockID:
			blockIDs = append(blockIDs, v)
		case *WikiLink:
			kind := LinkWiki
			if v.Embed {
				kind = LinkEmbed
				if isNoteTarget(v.Target) || IsBaseTarget(v.Target) {
					embeds = append(embeds, v)
				}
			}
			d.Links = append(d.Links, RawLink{Kind: kind, Target: v.Target, Fragment: v.Fragment, Line: d.Line(v.Offset)})
			if !v.Embed {
				text.WriteString(wikiDisplay(v))
			}
			return ast.WalkSkipChildren, nil
		case *ast.Link:
			if isRelativeURL(string(v.Destination)) {
				target, frag := splitFragment(string(v.Destination))
				d.Links = append(d.Links, RawLink{Kind: LinkMarkdown, Target: target, Fragment: frag, Line: lineOfNode(d, v)})
			}
		case *ast.Image:
			if isRelativeURL(string(v.Destination)) {
				target, _ := splitFragment(string(v.Destination))
				d.Links = append(d.Links, RawLink{Kind: LinkImage, Target: target, Line: lineOfNode(d, v)})
			}
		case *Tag:
			d.Tags = append(d.Tags, v.Name)
			text.WriteString("#" + v.Name)
		case *MathInline:
			d.HasMath = true
			text.Write(v.TeX)
		case *MathBlock:
			d.HasMath = true
		case *TaskCheckBox:
			tasks = append(tasks, v)
		case *ast.FencedCodeBlock:
			lang := strings.ToLower(string(v.Language(src)))
			if lang == "mermaid" {
				d.HasMermaid = true
			}
			if unsupportedLangs[lang] {
				d.Unsupported++
				return ast.WalkSkipChildren, nil
			}
			if lang == "base" {
				// BASE-2, BASE-39: no text of a base in the search index.
				d.BaseBlocks++
				return ast.WalkSkipChildren, nil
			}
			lines := v.Lines()
			for i := 0; i < lines.Len(); i++ {
				seg := lines.At(i)
				text.Write(seg.Value(src))
			}
		case *ast.Text:
			text.Write(v.Segment.Value(src))
			if v.SoftLineBreak() || v.HardLineBreak() {
				text.WriteByte(' ')
			}
		case *ast.String:
			text.Write(v.Value)
		case *ast.CodeSpan:
			for c := v.FirstChild(); c != nil; c = c.NextSibling() {
				if t, ok := c.(*ast.Text); ok {
					text.Write(t.Segment.Value(src))
				}
			}
			return ast.WalkSkipChildren, nil
		case *ast.AutoLink:
			text.Write(v.Label(src))
		case *ast.Paragraph:
			if d.Summary == "" && v.Parent() == root {
				d.Summary = strings.TrimSpace(PlainText(v, src))
			}
		}
		return ast.WalkContinue, nil
	})

	for _, b := range blockIDs {
		liftBlockID(b, d)
	}
	for _, w := range embeds {
		wrapEmbed(w)
	}
	for _, c := range tasks {
		markTask(c)
	}
	d.Text = strings.Join(strings.Fields(text.String()), " ")
	d.WordCount = len(strings.Fields(d.Text))
}

func lineOfNode(d *Doc, n ast.Node) int {
	for p := n; p != nil; p = p.Parent() {
		if t, ok := p.(*ast.Text); ok {
			return d.Line(t.Segment.Start)
		}
		if p.Type() == ast.TypeBlock && p.Lines().Len() > 0 {
			return d.Line(p.Lines().At(0).Start)
		}
		if c, ok := p.FirstChild().(*ast.Text); ok {
			return d.Line(c.Segment.Start)
		}
	}
	return d.LineBase + 1
}

// liftBlockID moves ^id to its block as id="block-<id>".
func liftBlockID(b *BlockID, d *Doc) {
	parent := b.Parent()
	if parent == nil {
		return
	}
	parent.RemoveChild(parent, b)
	// Remove the space before ^id.
	if t, ok := parent.LastChild().(*ast.Text); ok {
		v := t.Segment.Value(d.Source)
		trimmed := bytes.TrimRight(v, " \t")
		t.Segment = t.Segment.WithStop(t.Segment.Start + len(trimmed))
		if len(trimmed) == 0 {
			parent.RemoveChild(parent, t)
		}
	}
	target := ast.Node(parent)
	if !hasContent(parent, d.Source) {
		// ^id on its own line: the id belongs to the previous block.
		prev := parent.PreviousSibling()
		gp := parent.Parent()
		if prev == nil {
			if li, ok := gp.(*ast.ListItem); ok {
				prev = li
			}
		}
		if gp != nil && prev != nil {
			gp.RemoveChild(gp, parent)
		}
		if prev == nil {
			return
		}
		target = prev
	} else if li, ok := parent.Parent().(*ast.ListItem); ok && li.FirstChild() == parent {
		target = li
	}
	target.SetAttributeString("id", []byte("block-"+b.ID))
	d.BlockIDs[b.ID] = true
}

func hasContent(n ast.Node, src []byte) bool {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if t, ok := c.(*ast.Text); ok && len(bytes.TrimSpace(t.Segment.Value(src))) == 0 {
			continue
		}
		return true
	}
	return false
}

// wrapEmbed changes a paragraph that holds only a note embed into an EmbedBlock.
func wrapEmbed(w *WikiLink) {
	p, ok := w.Parent().(*ast.Paragraph)
	if !ok || p.FirstChild() != w || p.LastChild() != w {
		return
	}
	gp := p.Parent()
	if gp == nil {
		return
	}
	eb := &EmbedBlock{}
	gp.ReplaceChild(gp, p, eb)
	eb.AppendChild(eb, w)
}

func markTask(c *TaskCheckBox) {
	for p := c.Parent(); p != nil; p = p.Parent() {
		if li, ok := p.(*ast.ListItem); ok {
			li.SetAttributeString("class", []byte("task-list-item"))
			li.SetAttributeString("data-task", []byte(c.Char))
			return
		}
	}
}

// IsBaseTarget tells if a link target is a base file (section 12.8).
func IsBaseTarget(t string) bool { return strings.EqualFold(path.Ext(t), ".base") }

func isNoteTarget(t string) bool {
	ext := strings.ToLower(path.Ext(t))
	return ext == "" || ext == ".md" || !knownExt(ext)
}

// knownExt tells if an extension is a file type, so that "v1.2" is a note.
func knownExt(ext string) bool {
	ext = strings.TrimPrefix(ext, ".")
	if len(ext) == 0 || len(ext) > 5 {
		return false
	}
	for _, r := range ext {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return false
		}
	}
	// A number only ("v1.2") is not a file type.
	return strings.Trim(ext, "0123456789") != ""
}

func isRelativeURL(u string) bool {
	if u == "" || strings.HasPrefix(u, "#") || strings.HasPrefix(u, "/") || strings.HasPrefix(u, "//") {
		return false
	}
	if i := strings.IndexByte(u, ':'); i > 0 {
		scheme := u[:i]
		ok := true
		for _, r := range scheme {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.') {
				ok = false
			}
		}
		if ok && !strings.ContainsAny(scheme, "/") {
			return false // a URL with a scheme
		}
	}
	return true
}

func splitFragment(u string) (string, string) {
	if i := strings.IndexByte(u, '#'); i >= 0 {
		return u[:i], u[i+1:]
	}
	return u, ""
}

// wikiDisplay is the display text of a wikilink (LINK-3).
func wikiDisplay(w *WikiLink) string {
	if w.HasLabel && w.Label != "" {
		return w.Label
	}
	t := w.Target
	if strings.EqualFold(path.Ext(t), ".md") {
		t = t[:len(t)-3]
	}
	if w.Fragment == "" {
		return t
	}
	frag := strings.ReplaceAll(w.Fragment, "#", " > ")
	if t == "" {
		return frag
	}
	return t + " > " + frag
}

// PlainText returns the text of a node without markup.
func PlainText(n ast.Node, src []byte) string {
	var b strings.Builder
	var walk func(ast.Node)
	walk = func(n ast.Node) {
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			switch v := c.(type) {
			case *ast.Text:
				b.Write(v.Segment.Value(src))
				if v.SoftLineBreak() || v.HardLineBreak() {
					b.WriteByte(' ')
				}
			case *ast.String:
				b.Write(v.Value)
			case *WikiLink:
				if !v.Embed {
					b.WriteString(wikiDisplay(v))
				}
			case *Tag:
				b.WriteString("#" + v.Name)
			case *MathInline:
				b.Write(v.TeX)
			case *ast.AutoLink:
				b.Write(v.Label(src))
			case *east.FootnoteLink, *BlockID, *TaskCheckBox:
			default:
				walk(c)
			}
		}
	}
	walk(n)
	return strings.TrimSpace(b.String())
}
