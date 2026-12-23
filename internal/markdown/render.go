package markdown

import (
	"bytes"
	"fmt"
	"html"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/renderer"
	ghtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
)

// MaxEmbedDepth is the maximum embed depth (EMB-7).
const MaxEmbedDepth = 5

// Resolution is the result of a link resolution.
type Resolution struct {
	OK      bool   // the target exists and is published
	Missing bool   // no such file (W-LINK-UNRESOLVED); false: not published
	URL     string // URL path, not escaped
	Key     string // repository path of the target
	IsNote  bool
	Title   string
	// Ambiguous is a message if more than one file agrees (W-LINK-AMBIGUOUS).
	Ambiguous string
	// Unsupported is true for a Canvas or Excalidraw target (HTML-3), and
	// for a base file with features.bases: false (BASE-5).
	Unsupported bool
	// IsBase is true for a base file (section 12.8).
	IsBase bool
}

// BaseRequest asks the host for one base output (section 12.8).
type BaseRequest struct {
	From   string // repository path of the note that contains the base (BASE-18)
	Key    string // repository path of the base file, or "" for a base block
	Source []byte // the YAML of a base block
	Line   int    // file line of the base block or the embed
	View   string // the view of a base embed (#View), or ""
	Seq    int    // the number of the base in the page, from 1 (BASE-37)
}

// Host gives the renderer access to the site.
type Host interface {
	Resolve(from string, kind LinkKind, target string) Resolution
	Doc(key string) *Doc
	Warn(from string, line int, code, msg string)
	Debug(from string, line int, msg string)
	TagURL(name string) string
	ImageSize(key string) (w, h int, ok bool)
	// Base returns the HTML of a base output (section 12.8).
	Base(req BaseRequest) []byte
}

// RenderOptions control one render.
type RenderOptions struct {
	From     string   // repository path of the note
	Stack    []string // notes that embed this one, outermost first
	Embedded bool
	// BaseSeq counts the base outputs of the page (BASE-37). Render makes
	// it if it is nil.
	BaseSeq *int
}

// Render renders a whole note.
func (e *Engine) Render(d *Doc, h Host, o RenderOptions) []byte {
	if o.BaseSeq == nil {
		o.BaseSeq = new(int)
	}
	var buf bytes.Buffer
	r := e.newRenderer(d, h, o)
	if err := r.Render(&buf, d.Source, d.Root); err != nil {
		h.Warn(o.From, 0, "W-RENDER", err.Error())
	}
	return buf.Bytes()
}

// RenderFragment renders the section of a heading or one block (EMB-4).
// With an empty fragment it renders the whole note.
func (e *Engine) RenderFragment(d *Doc, fragment string, h Host, o RenderOptions) ([]byte, bool) {
	if fragment == "" {
		return e.Render(d, h, o), true
	}
	if o.BaseSeq == nil {
		o.BaseSeq = new(int)
	}
	id := FragmentID(fragment)
	r := e.newRenderer(d, h, o)
	var buf bytes.Buffer
	if strings.HasPrefix(id, "block-") {
		var found ast.Node
		_ = ast.Walk(d.Root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if !entering || found != nil {
				return ast.WalkContinue, nil
			}
			if v, ok := n.AttributeString("id"); ok {
				if b, ok := v.([]byte); ok && string(b) == id {
					found = n
					return ast.WalkStop, nil
				}
			}
			return ast.WalkContinue, nil
		})
		if found == nil {
			return nil, false
		}
		if found.Kind() == ast.KindListItem {
			buf.WriteString("<ul>\n")
			_ = r.Render(&buf, d.Source, found)
			buf.WriteString("</ul>\n")
		} else {
			_ = r.Render(&buf, d.Source, found)
		}
		return buf.Bytes(), true
	}
	for c := d.Root.FirstChild(); c != nil; c = c.NextSibling() {
		hd, ok := c.(*ast.Heading)
		if !ok {
			continue
		}
		v, _ := hd.AttributeString("id")
		if b, _ := v.([]byte); string(b) != id {
			continue
		}
		_ = r.Render(&buf, d.Source, hd)
		for s := hd.NextSibling(); s != nil; s = s.NextSibling() {
			if h2, ok := s.(*ast.Heading); ok && h2.Level <= hd.Level {
				break
			}
			if s.Kind() == east.KindFootnoteList {
				break
			}
			_ = r.Render(&buf, d.Source, s)
		}
		return buf.Bytes(), true
	}
	return nil, false
}

func (e *Engine) newRenderer(d *Doc, h Host, o RenderOptions) renderer.Renderer {
	var hopts []ghtml.Option
	if e.opts.HardLineBreaks {
		hopts = append(hopts, ghtml.WithHardWraps())
	}
	if e.opts.RawHTML {
		hopts = append(hopts, ghtml.WithUnsafe())
	}
	var fopts []extension.FootnoteOption
	if o.Embedded {
		fopts = append(fopts, extension.WithFootnoteIDPrefix("embed-"+strconv.Itoa(len(o.Stack))+"-"))
	}
	nr := &nodeRenderer{e: e, d: d, h: h, o: o, spans: map[ast.Node]bool{}}
	return renderer.NewRenderer(renderer.WithNodeRenderers(
		util.Prioritized(ghtml.NewRenderer(hopts...), 1000),
		util.Prioritized(extension.NewTableHTMLRenderer(extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute)), 500),
		util.Prioritized(extension.NewStrikethroughHTMLRenderer(), 500),
		util.Prioritized(extension.NewFootnoteHTMLRenderer(fopts...), 500),
		util.Prioritized(nr, 100),
	))
}

type nodeRenderer struct {
	e     *Engine
	d     *Doc
	h     Host
	o     RenderOptions
	spans map[ast.Node]bool
}

func (r *nodeRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(KindWikiLink, r.renderWikiLink)
	reg.Register(KindEmbedBlock, r.renderTransparent)
	reg.Register(KindCallout, r.renderCallout)
	reg.Register(KindCalloutTitle, r.renderCalloutTitle)
	reg.Register(KindHighlight, r.renderHighlight)
	reg.Register(KindTag, r.renderTag)
	reg.Register(KindMathInline, r.renderMathInline)
	reg.Register(KindMathBlock, r.renderMathBlock)
	reg.Register(KindBlockID, r.renderNothing)
	reg.Register(KindTaskCheckBox, r.renderTaskCheckBox)
	reg.Register(ast.KindLink, r.renderLink)
	reg.Register(ast.KindImage, r.renderImage)
	reg.Register(ast.KindAutoLink, r.renderAutoLink)
	reg.Register(ast.KindHeading, r.renderHeading)
	reg.Register(ast.KindFencedCodeBlock, r.renderFencedCode)
	if !r.e.opts.RawHTML {
		reg.Register(ast.KindRawHTML, r.renderRawHTMLEscaped)
		reg.Register(ast.KindHTMLBlock, r.renderHTMLBlockEscaped)
	}
}

func (r *nodeRenderer) renderNothing(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	return ast.WalkSkipChildren, nil
}

func (r *nodeRenderer) renderTransparent(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	return ast.WalkContinue, nil
}

func esc(s string) string { return html.EscapeString(s) }

func escURL(u string) string {
	return string(util.EscapeHTML(util.URLEscape([]byte(u), false)))
}

func (r *nodeRenderer) line(offset int) int { return r.d.Line(offset) }

func (r *nodeRenderer) resolve(kind LinkKind, target string, line int) Resolution {
	res := r.h.Resolve(r.o.From, kind, target)
	if res.Ambiguous != "" {
		r.h.Warn(r.o.From, line, "W-LINK-AMBIGUOUS", res.Ambiguous)
	}
	return res
}

func (r *nodeRenderer) report(res Resolution, target string, line int) {
	switch {
	case res.Unsupported && res.IsBase:
		r.h.Warn(r.o.From, line, "W-UNSUPPORTED", fmt.Sprintf("bases are off (features.bases: false): %q is not shown (BASE-5)", target))
	case res.Unsupported:
		r.h.Warn(r.o.From, line, "W-UNSUPPORTED", fmt.Sprintf("Canvas and Excalidraw files are not supported: %q", target))
	case res.Missing:
		r.h.Warn(r.o.From, line, "W-LINK-UNRESOLVED", fmt.Sprintf("no file for %q", target))
	default:
		r.h.Debug(r.o.From, line, fmt.Sprintf("link to a note that is not published: %q", target))
	}
}

func (r *nodeRenderer) unresolved(w util.BufWriter, display string, res Resolution, target string, line int) {
	r.report(res, target, line)
	_, _ = w.WriteString(`<span class="internal-link is-unresolved">` + esc(display) + `</span>`)
}

// anchor adds a fragment to a URL, if the target has it (LINK-2).
func (r *nodeRenderer) anchor(res Resolution, fragment string, line int) string {
	if fragment == "" {
		return res.URL
	}
	if !res.IsNote {
		return res.URL + "#" + fragment // for example a PDF page: #page=3
	}
	id := FragmentID(fragment)
	d := r.h.Doc(res.Key)
	if res.Key == r.o.From {
		d = r.d
	}
	if d != nil && d.HasAnchor(id) {
		return res.URL + "#" + id
	}
	r.h.Warn(r.o.From, line, "W-LINK-FRAGMENT", fmt.Sprintf("%s has no heading or block %q", res.Key, fragment))
	return res.URL
}

func (r *nodeRenderer) renderWikiLink(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*WikiLink)
	line := r.line(n.Offset)
	display := wikiDisplay(n)
	kind := LinkWiki
	if n.Embed {
		kind = LinkEmbed
	}
	res := r.resolve(kind, n.Target, line)
	label := n.Target
	if n.Target == "" {
		label = "#" + n.Fragment
	}
	if !res.OK {
		if n.Embed && !n.HasLabel {
			display = n.Target
		}
		r.unresolved(w, display, res, label, line)
		return ast.WalkSkipChildren, nil
	}
	if !n.Embed {
		_, _ = w.WriteString(`<a href="` + escURL(r.anchor(res, n.Fragment, line)) + `" class="internal-link">` + esc(display) + `</a>`)
		return ast.WalkSkipChildren, nil
	}
	if res.IsNote {
		r.renderNoteEmbed(w, n, res, line)
		return ast.WalkSkipChildren, nil
	}
	if res.IsBase {
		*r.o.BaseSeq++
		_, _ = w.Write(r.h.Base(BaseRequest{From: r.o.From, Key: res.Key, Line: line, View: n.Fragment, Seq: *r.o.BaseSeq}))
		return ast.WalkSkipChildren, nil
	}
	r.renderFileEmbed(w, n, res)
	return ast.WalkSkipChildren, nil
}

func (r *nodeRenderer) renderNoteEmbed(w util.BufWriter, n *WikiLink, res Resolution, line int) {
	href := r.anchor(res, n.Fragment, line)
	title := res.Title
	if n.HasLabel && n.Label != "" {
		title = n.Label
	} else if n.Fragment != "" {
		title += " > " + strings.ReplaceAll(n.Fragment, "#", " > ")
	}
	link := `<a href="` + escURL(href) + `" class="internal-link">` + esc(title) + `</a>`
	limit := len(r.o.Stack)+1 > MaxEmbedDepth || res.Key == r.o.From
	for _, k := range r.o.Stack {
		limit = limit || k == res.Key
	}
	if limit {
		r.h.Warn(r.o.From, line, "W-EMBED-LIMIT", fmt.Sprintf("embed of %s is too deep or is in a cycle: semiotics shows a link", res.Key))
		_, _ = w.WriteString(link)
		return
	}
	d := r.h.Doc(res.Key)
	if d == nil {
		_, _ = w.WriteString(link)
		return
	}
	stack := append(append([]string(nil), r.o.Stack...), r.o.From)
	body, ok := r.e.RenderFragment(d, n.Fragment, r.h, RenderOptions{From: res.Key, Stack: stack, Embedded: true, BaseSeq: r.o.BaseSeq})
	if !ok {
		_, _ = w.WriteString(link)
		return
	}
	_, _ = w.WriteString(`<div class="embed" data-embed-src="` + escURL(res.URL) + `"><div class="embed-header">` +
		`<a href="` + escURL(href) + `" class="internal-link embed-link">` + esc(title) + `</a></div>` +
		`<div class="embed-content">`)
	_, _ = w.Write(body)
	_, _ = w.WriteString("</div></div>\n")
}

var sizeRE = regexp.MustCompile(`^(\d+)(?:x(\d+))?$`)

var (
	imageExts = map[string]bool{"png": true, "jpg": true, "jpeg": true, "gif": true, "webp": true, "avif": true, "svg": true, "bmp": true}
	audioExts = map[string]bool{"mp3": true, "wav": true, "ogg": true, "m4a": true, "flac": true, "opus": true}
	videoExts = map[string]bool{"mp4": true, "webm": true, "ogv": true, "mov": true}
)

// FileKind returns image, audio, video, pdf, or file for a path.
func FileKind(p string) string {
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(p)), ".")
	switch {
	case imageExts[ext]:
		return "image"
	case audioExts[ext]:
		return "audio"
	case videoExts[ext]:
		return "video"
	case ext == "pdf":
		return "pdf"
	}
	return "file"
}

func (r *nodeRenderer) renderFileEmbed(w util.BufWriter, n *WikiLink, res Resolution) {
	name := path.Base(res.Key)
	src := escURL(res.URL)
	switch FileKind(res.Key) {
	case "image":
		alt, width, height := "", 0, 0
		if n.HasLabel {
			parts := strings.Split(n.Label, "|")
			if m := sizeRE.FindStringSubmatch(strings.TrimSpace(parts[len(parts)-1])); m != nil {
				width, _ = strconv.Atoi(m[1])
				height, _ = strconv.Atoi(m[2])
				parts = parts[:len(parts)-1]
			}
			alt = strings.TrimSpace(strings.Join(parts, "|"))
		}
		if iw, ih, ok := r.h.ImageSize(res.Key); ok {
			switch {
			case width == 0 && height == 0:
				width, height = iw, ih
			case height == 0 && iw > 0:
				height = (width*ih + iw/2) / iw
			}
		}
		_, _ = w.WriteString(`<img src="` + src + `" alt="` + esc(alt) + `"`)
		if width > 0 {
			_, _ = w.WriteString(` width="` + strconv.Itoa(width) + `"`)
		}
		if height > 0 {
			_, _ = w.WriteString(` height="` + strconv.Itoa(height) + `"`)
		}
		_, _ = w.WriteString(` loading="lazy" decoding="async">`)
	case "audio":
		_, _ = w.WriteString(`<audio controls preload="metadata" src="` + src + `"></audio>`)
	case "video":
		_, _ = w.WriteString(`<video controls preload="metadata" src="` + src + `"></video>`)
	case "pdf":
		frame := src
		if n.Fragment != "" {
			frame = escURL(res.URL + "#" + n.Fragment)
		}
		_, _ = w.WriteString(`<span class="embed-pdf"><iframe src="` + frame + `" title="` + esc(name) +
			`" loading="lazy"></iframe><a href="` + src + `" class="internal-link">` + esc(name) + `</a></span>`)
	default:
		label := name
		if n.HasLabel && n.Label != "" {
			label = n.Label
		}
		_, _ = w.WriteString(`<a href="` + src + `" class="internal-link embed-file">` + esc(label) + `</a>`)
	}
}

func (r *nodeRenderer) renderCallout(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	n := node.(*Callout)
	tag := "div"
	if n.Fold != 0 {
		tag = "details"
	}
	if entering {
		_, _ = w.WriteString("<" + tag + ` class="callout" data-callout="` + esc(n.CalloutType) + `" data-callout-kind="` + n.CalloutKind + `"`)
		if n.Fold == '+' {
			_, _ = w.WriteString(" open")
		}
		_, _ = w.WriteString(">\n")
		return ast.WalkContinue, nil
	}
	_, _ = w.WriteString("</div></" + tag + ">\n")
	return ast.WalkContinue, nil
}

func (r *nodeRenderer) renderCalloutTitle(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	c, _ := node.Parent().(*Callout)
	tag := "div"
	if c != nil && c.Fold != 0 {
		tag = "summary"
	}
	if entering {
		_, _ = w.WriteString("<" + tag + ` class="callout-title">`)
		if !node.HasChildren() && c != nil {
			t := c.CalloutType
			if t != "" {
				t = strings.ToUpper(t[:1]) + t[1:]
			}
			_, _ = w.WriteString(esc(t))
		}
		return ast.WalkContinue, nil
	}
	_, _ = w.WriteString("</" + tag + ">\n" + `<div class="callout-content">` + "\n")
	return ast.WalkContinue, nil
}

func (r *nodeRenderer) renderHighlight(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		_, _ = w.WriteString("<mark>")
	} else {
		_, _ = w.WriteString("</mark>")
	}
	return ast.WalkContinue, nil
}

func (r *nodeRenderer) renderTag(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*Tag)
	_, _ = w.WriteString(`<a href="` + escURL(r.h.TagURL(n.Name)) + `" class="tag">#` + esc(n.Name) + `</a>`)
	return ast.WalkSkipChildren, nil
}

func (r *nodeRenderer) renderMathInline(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*MathInline)
	if n.Display {
		_, _ = w.WriteString(`<span class="math math-display">\[` + esc(string(n.TeX)) + `\]</span>`)
	} else {
		_, _ = w.WriteString(`<span class="math math-inline">\(` + esc(string(n.TeX)) + `\)</span>`)
	}
	return ast.WalkSkipChildren, nil
}

func (r *nodeRenderer) renderMathBlock(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	var b bytes.Buffer
	lines := node.Lines()
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		b.Write(seg.Value(src))
	}
	_, _ = w.WriteString(`<div class="math math-display">\[` + esc(strings.TrimSpace(b.String())) + `\]</div>` + "\n")
	return ast.WalkSkipChildren, nil
}

func (r *nodeRenderer) renderTaskCheckBox(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*TaskCheckBox)
	_, _ = w.WriteString(`<input type="checkbox" disabled`)
	if strings.TrimSpace(n.Char) != "" {
		_, _ = w.WriteString(" checked")
	}
	_, _ = w.WriteString(` data-task="` + esc(n.Char) + `" aria-label="` + esc(taskLabel(n.Char)) + `"> `)
	return ast.WalkSkipChildren, nil
}

// taskLabel gives a task checkbox an accessible name. The names agree with
// the names in the built-in theme.
func taskLabel(c string) string {
	switch c {
	case " ", "":
		return "Not done"
	case "x", "X":
		return "Done"
	case "-":
		return "Cancelled"
	case "/":
		return "In progress"
	case ">":
		return "Forwarded"
	case "<":
		return "Scheduled"
	case "!":
		return "Important"
	case "?":
		return "Question"
	case "*":
		return "Star"
	}
	return "Status " + c
}

func (r *nodeRenderer) renderLink(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	n := node.(*ast.Link)
	if !entering {
		if r.spans[n] {
			_, _ = w.WriteString("</span>")
		} else {
			_, _ = w.WriteString("</a>")
		}
		return ast.WalkContinue, nil
	}
	dest := string(n.Destination)
	class := ""
	if isRelativeURL(dest) {
		target, frag := splitFragment(dest)
		if t, err := url.PathUnescape(target); err == nil {
			target = t
		}
		line := lineOfNode(r.d, n)
		res := r.resolve(LinkMarkdown, target, line)
		if !res.OK {
			r.spans[n] = true
			r.report(res, target, line)
			_, _ = w.WriteString(`<span class="internal-link is-unresolved">`)
			return ast.WalkContinue, nil
		}
		dest = r.anchor(res, frag, line)
		class = "internal-link"
	} else if strings.Contains(dest, "://") || strings.HasPrefix(dest, "mailto:") {
		class = "external-link"
	}
	_, _ = w.WriteString(`<a href="`)
	if r.e.opts.RawHTML || !ghtml.IsDangerousURL([]byte(dest)) {
		_, _ = w.WriteString(escURL(dest))
	}
	_ = w.WriteByte('"')
	if class != "" {
		_, _ = w.WriteString(` class="` + class + `"`)
	}
	if class == "external-link" {
		_, _ = w.WriteString(` rel="noopener"`)
	}
	if n.Title != nil {
		_, _ = w.WriteString(` title="` + esc(string(n.Title)) + `"`)
	}
	_ = w.WriteByte('>')
	return ast.WalkContinue, nil
}

func (r *nodeRenderer) renderImage(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.Image)
	dest := string(n.Destination)
	alt := PlainText(n, src)
	width, height := 0, 0
	if isRelativeURL(dest) {
		target, _ := splitFragment(dest)
		if t, err := url.PathUnescape(target); err == nil {
			target = t
		}
		line := lineOfNode(r.d, n)
		res := r.resolve(LinkImage, target, line)
		if !res.OK {
			display := alt
			if display == "" {
				display = target
			}
			r.unresolved(w, display, res, target, line)
			return ast.WalkSkipChildren, nil
		}
		dest = res.URL
		if iw, ih, ok := r.h.ImageSize(res.Key); ok {
			width, height = iw, ih
		}
	}
	_, _ = w.WriteString(`<img src="`)
	if r.e.opts.RawHTML || !ghtml.IsDangerousURL([]byte(dest)) {
		_, _ = w.WriteString(escURL(dest))
	}
	_, _ = w.WriteString(`" alt="` + esc(alt) + `"`)
	if n.Title != nil {
		_, _ = w.WriteString(` title="` + esc(string(n.Title)) + `"`)
	}
	if width > 0 && height > 0 {
		_, _ = w.WriteString(` width="` + strconv.Itoa(width) + `" height="` + strconv.Itoa(height) + `"`)
	}
	_, _ = w.WriteString(` loading="lazy" decoding="async">`)
	return ast.WalkSkipChildren, nil
}

func (r *nodeRenderer) renderAutoLink(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.AutoLink)
	u := string(n.URL(src))
	label := string(n.Label(src))
	if n.AutoLinkType == ast.AutoLinkEmail && !strings.HasPrefix(strings.ToLower(u), "mailto:") {
		u = "mailto:" + u
	}
	_, _ = w.WriteString(`<a href="` + escURL(u) + `" class="external-link" rel="noopener">` + esc(label) + `</a>`)
	return ast.WalkSkipChildren, nil
}

func (r *nodeRenderer) renderHeading(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	n := node.(*ast.Heading)
	lvl := strconv.Itoa(n.Level)
	if !entering {
		_, _ = w.WriteString("</h" + lvl + ">\n")
		return ast.WalkContinue, nil
	}
	_, _ = w.WriteString("<h" + lvl)
	for _, a := range n.Attributes() {
		name := string(a.Name)
		if name == "id" && r.o.Embedded {
			continue // EMB-6
		}
		var v string
		switch val := a.Value.(type) {
		case []byte:
			v = string(val)
		default:
			v = fmt.Sprint(val)
		}
		_, _ = w.WriteString(" " + name + `="` + esc(v) + `"`)
	}
	_ = w.WriteByte('>')
	return ast.WalkContinue, nil
}

func (r *nodeRenderer) renderFencedCode(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.FencedCodeBlock)
	lang := strings.ToLower(string(n.Language(src)))
	var code bytes.Buffer
	lines := n.Lines()
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		code.Write(seg.Value(src))
	}
	switch {
	case lang == "mermaid":
		_, _ = w.WriteString(`<pre class="mermaid">` + esc(code.String()) + "</pre>\n")
		return ast.WalkSkipChildren, nil
	case unsupportedLangs[lang] && r.e.opts.UnsupportedBlocks != "code":
		return ast.WalkSkipChildren, nil // HTML-2
	case lang == "base":
		// HTML-4, BASE-2: a base block never shows as code.
		if !r.e.opts.Bases {
			return ast.WalkSkipChildren, nil // BASE-5
		}
		*r.o.BaseSeq++
		_, _ = w.Write(r.h.Base(BaseRequest{From: r.o.From, Source: code.Bytes(), Line: lineOfNode(r.d, n), Seq: *r.o.BaseSeq}))
		return ast.WalkSkipChildren, nil
	}
	lexer := lexers.Get(lang)
	if lexer == nil {
		lexer = lexers.Fallback
	}
	attr := ""
	if lang != "" {
		attr = ` data-lang="` + esc(lang) + `"`
	}
	_, _ = w.WriteString(`<div class="code-block"` + attr + ">")
	it, err := lexer.Tokenise(nil, code.String())
	if err == nil {
		var out bytes.Buffer
		f := chromahtml.New(chromahtml.WithClasses(true))
		if err = f.Format(&out, styles.Fallback, it); err == nil {
			_, _ = w.Write(out.Bytes())
		}
	}
	if err != nil {
		_, _ = w.WriteString(`<pre class="chroma"><code>` + esc(code.String()) + "</code></pre>")
	}
	_, _ = w.WriteString("</div>\n")
	return ast.WalkSkipChildren, nil
}

func (r *nodeRenderer) renderRawHTMLEscaped(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.RawHTML)
	for i := 0; i < n.Segments.Len(); i++ {
		seg := n.Segments.At(i)
		_, _ = w.WriteString(esc(string(seg.Value(src))))
	}
	return ast.WalkSkipChildren, nil
}

func (r *nodeRenderer) renderHTMLBlockEscaped(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.HTMLBlock)
	var b bytes.Buffer
	for i := 0; i < n.Lines().Len(); i++ {
		seg := n.Lines().At(i)
		b.Write(seg.Value(src))
	}
	if n.HasClosure() {
		b.Write(n.ClosureLine.Value(src))
	}
	_, _ = w.WriteString("<p>" + esc(strings.TrimSpace(b.String())) + "</p>\n")
	return ast.WalkSkipChildren, nil
}
