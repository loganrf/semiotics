package markdown

import (
	"bytes"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// ---- Wikilinks and embeds ----

type wikiLinkParser struct{}

func (p *wikiLinkParser) Trigger() []byte { return []byte{'[', '!'} }

func (p *wikiLinkParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	line, seg := block.PeekLine()
	embed := false
	start := 0
	if len(line) > 0 && line[0] == '!' {
		embed = true
		start = 1
	}
	if len(line) < start+4 || line[start] != '[' || line[start+1] != '[' {
		return nil
	}
	rest := line[start+2:]
	end := bytes.Index(rest, []byte("]]"))
	if end <= 0 {
		return nil
	}
	inner := rest[:end]
	if bytes.ContainsAny(inner, "\n[") {
		return nil
	}
	n := &WikiLink{Embed: embed, Offset: seg.Start}
	raw := strings.ReplaceAll(string(inner), `\|`, "|")
	target := raw
	if i := strings.IndexByte(raw, '|'); i >= 0 {
		target = raw[:i]
		n.Label = strings.TrimSpace(raw[i+1:])
		n.HasLabel = true
	}
	if i := strings.IndexByte(target, '#'); i >= 0 {
		n.Fragment = strings.TrimSpace(target[i+1:])
		target = target[:i]
	}
	n.Target = strings.TrimSpace(target)
	if n.Target == "" && n.Fragment == "" {
		return nil
	}
	block.Advance(start + 2 + end + 2)
	return n
}

// ---- Highlight ==text== ----

type highlightDelimiter struct{}

func (p *highlightDelimiter) IsDelimiter(b byte) bool { return b == '=' }
func (p *highlightDelimiter) CanOpenCloser(opener, closer *parser.Delimiter) bool {
	return opener.Char == closer.Char
}
func (p *highlightDelimiter) OnMatch(consumes int) ast.Node { return &Highlight{} }

var defaultHighlightDelimiter = &highlightDelimiter{}

type highlightParser struct{}

func (p *highlightParser) Trigger() []byte { return []byte{'='} }

func (p *highlightParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	before := block.PrecendingCharacter()
	line, segment := block.PeekLine()
	node := parser.ScanDelimiter(line, before, 2, defaultHighlightDelimiter)
	if node == nil || node.OriginalLength != 2 || before == '=' {
		return nil
	}
	node.Segment = segment.WithStop(segment.Start + node.OriginalLength)
	block.Advance(node.OriginalLength)
	pc.PushDelimiter(node)
	return node
}

// ---- Tags #tag ----

type tagParser struct{}

func (p *tagParser) Trigger() []byte { return []byte{'#'} }

func (p *tagParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	before := block.PrecendingCharacter()
	if before != '\n' && before != 0 && !unicode.IsSpace(before) && before != '(' {
		return nil
	}
	line, _ := block.PeekLine()
	name, n := scanTag(line[1:])
	if n == 0 {
		return nil
	}
	block.Advance(1 + n)
	return &Tag{Name: name}
}

// scanTag reads a tag name. It returns the name and its length in bytes.
func scanTag(b []byte) (string, int) {
	i := 0
	nonDigit := false
	for i < len(b) {
		r, size := utf8.DecodeRune(b[i:])
		switch {
		case unicode.IsLetter(r) || r == '_' || r == '-' || r == '/' || unicode.Is(unicode.Mn, r) ||
			(r > 0x2000 && (unicode.Is(unicode.So, r) || unicode.Is(unicode.Sk, r))):
			nonDigit = true
		case unicode.IsDigit(r):
		default:
			goto done
		}
		i += size
	}
done:
	name := strings.Trim(string(b[:i]), "/")
	if !nonDigit || name == "" || strings.Trim(name, "-_/") == "" {
		return "", 0
	}
	// The trailing "/" (if any) is not part of the tag.
	return name, len(strings.TrimRight(string(b[:i]), "/"))
}

// ---- Math ----

type mathInlineParser struct{}

func (p *mathInlineParser) Trigger() []byte { return []byte{'$'} }

func (p *mathInlineParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	line, _ := block.PeekLine()
	if len(line) > 1 && line[1] == '$' {
		// $$...$$ in a paragraph.
		end := bytes.Index(line[2:], []byte("$$"))
		if end <= 0 {
			return nil
		}
		tex := bytes.TrimSpace(line[2 : 2+end])
		if len(tex) == 0 {
			return nil
		}
		block.Advance(2 + end + 2)
		return &MathInline{Display: true, TeX: append([]byte(nil), tex...)}
	}
	// MATH-2: the Pandoc rule.
	if len(line) < 3 || isSpaceByte(line[1]) {
		return nil
	}
	for i := 2; i < len(line); i++ {
		switch line[i] {
		case '\\':
			i++
		case '\n':
			return nil
		case '$':
			if isSpaceByte(line[i-1]) {
				continue
			}
			if i+1 < len(line) && line[i+1] >= '0' && line[i+1] <= '9' {
				continue
			}
			tex := line[1:i]
			block.Advance(i + 1)
			return &MathInline{TeX: append([]byte(nil), tex...)}
		}
	}
	return nil
}

func isSpaceByte(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }

type mathBlockParser struct{}

func (p *mathBlockParser) Trigger() []byte { return []byte{'$'} }

func (p *mathBlockParser) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	line, seg := reader.PeekLine()
	pos := pc.BlockOffset()
	if pos < 0 || pos+1 >= len(line) || line[pos] != '$' || line[pos+1] != '$' {
		return nil, parser.NoChildren
	}
	rest := line[pos+2:]
	trimmed := bytes.TrimRight(rest, " \t\r\n")
	node := &MathBlock{}
	if i := bytes.Index(trimmed, []byte("$$")); i >= 0 {
		// One-line block: $$ x $$. Only if nothing follows.
		if i != len(trimmed)-2 {
			return nil, parser.NoChildren
		}
		start := seg.Start + pos + 2
		node.Lines().Append(text.NewSegment(start, start+i))
		reader.Advance(len(line) - 1)
		pc.Set(mathBlockDoneKey, node)
		return node, parser.NoChildren
	}
	if len(bytes.TrimSpace(rest)) > 0 {
		start := seg.Start + pos + 2
		node.Lines().Append(text.NewSegment(start, seg.Stop))
	}
	reader.Advance(len(line) - 1)
	return node, parser.NoChildren
}

var mathBlockDoneKey = parser.NewContextKey()

func (p *mathBlockParser) Continue(node ast.Node, reader text.Reader, pc parser.Context) parser.State {
	if done, _ := pc.Get(mathBlockDoneKey).(ast.Node); done == node {
		pc.Set(mathBlockDoneKey, nil)
		return parser.Close
	}
	line, seg := reader.PeekLine()
	if line == nil {
		return parser.Close
	}
	trimmed := bytes.TrimRight(line, " \t\r\n")
	if bytes.HasSuffix(trimmed, []byte("$$")) {
		body := trimmed[:len(trimmed)-2]
		if len(bytes.TrimSpace(body)) > 0 {
			node.Lines().Append(text.NewSegment(seg.Start, seg.Start+len(body)))
		}
		reader.Advance(len(line) - 1)
		return parser.Close
	}
	node.Lines().Append(seg)
	reader.Advance(len(line) - 1)
	return parser.Continue | parser.NoChildren
}

func (p *mathBlockParser) Close(node ast.Node, reader text.Reader, pc parser.Context) {}
func (p *mathBlockParser) CanInterruptParagraph() bool                                { return true }
func (p *mathBlockParser) CanAcceptIndentedLine() bool                                { return false }

// ---- Callouts ----

var calloutRE = regexp.MustCompile(`^\[!([^\]\s]+)\]([+-]?)[ \t]*`)

type calloutParser struct{}

func (p *calloutParser) Trigger() []byte { return []byte{'>'} }

// quoteMarker returns the position after "> " if the line starts a quote.
func quoteMarker(line []byte, offset int) (int, bool) {
	w, pos := util.IndentWidthN(line, offset, 4)
	if w > 3 || pos >= len(line) || line[pos] != '>' {
		return 0, false
	}
	pos++
	if pos < len(line) && (line[pos] == ' ' || line[pos] == '\t') {
		pos++
	}
	return pos, true
}

func (p *calloutParser) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	line, seg := reader.PeekLine()
	pos, ok := quoteMarker(line, reader.LineOffset())
	if !ok {
		return nil, parser.NoChildren
	}
	m := calloutRE.FindSubmatchIndex(line[pos:])
	if m == nil {
		return nil, parser.NoChildren
	}
	typ := strings.ToLower(string(line[pos+m[2] : pos+m[3]]))
	n := &Callout{CalloutType: typ, CalloutKind: calloutKind(typ)}
	if m[5] > m[4] {
		n.Fold = line[pos+m[4]]
	}
	titleStart := pos + m[1]
	titleEnd := len(line)
	for titleEnd > titleStart && (line[titleEnd-1] == '\n' || line[titleEnd-1] == '\r' || line[titleEnd-1] == ' ') {
		titleEnd--
	}
	title := &CalloutTitle{}
	if titleEnd > titleStart {
		title.Lines().Append(text.NewSegment(seg.Start+titleStart, seg.Start+titleEnd))
	}
	n.AppendChild(n, title)
	adv := len(line)
	if adv > 0 && line[adv-1] == '\n' {
		adv--
	}
	reader.Advance(adv)
	return n, parser.HasChildren
}

func (p *calloutParser) Continue(node ast.Node, reader text.Reader, pc parser.Context) parser.State {
	line, _ := reader.PeekLine()
	if line == nil {
		return parser.Close
	}
	w, pos := util.IndentWidthN(line, reader.LineOffset(), 4)
	if w > 3 || pos >= len(line) || line[pos] != '>' {
		return parser.Close
	}
	pos++
	if pos >= len(line) || line[pos] == '\n' {
		reader.Advance(pos)
		return parser.Continue | parser.HasChildren
	}
	reader.Advance(pos)
	if line[pos] == ' ' || line[pos] == '\t' {
		padding := 0
		if line[pos] == '\t' {
			padding = util.TabWidth(reader.LineOffset()) - 1
		}
		reader.AdvanceAndSetPadding(1, padding)
	}
	return parser.Continue | parser.HasChildren
}

func (p *calloutParser) Close(node ast.Node, reader text.Reader, pc parser.Context) {}
func (p *calloutParser) CanInterruptParagraph() bool                                { return true }
func (p *calloutParser) CanAcceptIndentedLine() bool                                { return false }

var calloutAliases = map[string]string{
	"note": "note", "abstract": "abstract", "summary": "abstract", "tldr": "abstract",
	"info": "info", "todo": "todo", "tip": "tip", "hint": "tip", "important": "tip",
	"success": "success", "check": "success", "done": "success",
	"question": "question", "help": "question", "faq": "question",
	"warning": "warning", "caution": "warning", "attention": "warning",
	"failure": "failure", "fail": "failure", "missing": "failure",
	"danger": "danger", "error": "danger", "bug": "bug", "example": "example",
	"quote": "quote", "cite": "quote",
}

func calloutKind(t string) string {
	if k, ok := calloutAliases[t]; ok {
		return k
	}
	return "note"
}

// ---- ^block-id at the end of a block ----

var blockIDRE = regexp.MustCompile(`^\^([A-Za-z0-9-]+)[ \t]*\r?\n?$`)

type caretParser struct{}

func (p *caretParser) Trigger() []byte { return []byte{'^'} }

func (p *caretParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	before := block.PrecendingCharacter()
	if before != '\n' && before != 0 && !unicode.IsSpace(before) {
		return nil
	}
	line, _ := block.PeekLine()
	m := blockIDRE.FindSubmatch(line)
	if m == nil {
		return nil
	}
	// Only on the last line of the block.
	l, pos := block.Position()
	block.AdvanceLine()
	next, _ := block.PeekLine()
	block.SetPosition(l, pos)
	if next != nil {
		return nil
	}
	n := len(line)
	if line[n-1] == '\n' {
		n--
	}
	block.Advance(n)
	return &BlockID{ID: string(m[1])}
}

// ---- Task list check boxes with any status character ----

var taskRE = regexp.MustCompile(`^\[([^\]\n])\](?:[ \t]+|$)`)

type taskParser struct{}

func (p *taskParser) Trigger() []byte { return []byte{'['} }

func (p *taskParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	if parent.Parent() == nil || parent.Parent().FirstChild() != parent || parent.HasChildren() {
		return nil
	}
	if _, ok := parent.Parent().(*ast.ListItem); !ok {
		return nil
	}
	line, _ := block.PeekLine()
	m := taskRE.FindSubmatchIndex(line)
	if m == nil {
		return nil
	}
	c := string(line[m[2]:m[3]])
	block.Advance(m[1])
	return &TaskCheckBox{Char: c}
}
