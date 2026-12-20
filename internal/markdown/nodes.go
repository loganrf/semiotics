package markdown

import (
	"github.com/yuin/goldmark/ast"
)

// Node kinds for Obsidian syntax.
var (
	KindWikiLink     = ast.NewNodeKind("WikiLink")
	KindEmbedBlock   = ast.NewNodeKind("EmbedBlock")
	KindCallout      = ast.NewNodeKind("Callout")
	KindCalloutTitle = ast.NewNodeKind("CalloutTitle")
	KindHighlight    = ast.NewNodeKind("Highlight")
	KindTag          = ast.NewNodeKind("Tag")
	KindMathInline   = ast.NewNodeKind("MathInline")
	KindMathBlock    = ast.NewNodeKind("MathBlock")
	KindBlockID      = ast.NewNodeKind("BlockID")
	KindTaskCheckBox = ast.NewNodeKind("ObsidianTaskCheckBox")
)

// WikiLink is [[target#fragment|label]] or ![[...]] (Embed).
type WikiLink struct {
	ast.BaseInline
	Target   string
	Fragment string
	Label    string
	HasLabel bool
	Embed    bool
	Offset   int
}

func (n *WikiLink) Kind() ast.NodeKind { return KindWikiLink }

func (n *WikiLink) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{
		"Target": n.Target, "Fragment": n.Fragment, "Label": n.Label,
	}, nil)
}

// EmbedBlock holds a note embed that stands alone in a paragraph. It
// renders without <p>, so the embed <div> is valid HTML.
type EmbedBlock struct{ ast.BaseBlock }

func (n *EmbedBlock) Kind() ast.NodeKind            { return KindEmbedBlock }
func (n *EmbedBlock) Dump(source []byte, level int) { ast.DumpHelper(n, source, level, nil, nil) }

// Callout is an Obsidian callout (section 10.6).
type Callout struct {
	ast.BaseBlock
	CalloutType string // as written, lowercase
	CalloutKind string // main type
	Fold        byte   // 0, '-' or '+'
}

func (n *Callout) Kind() ast.NodeKind { return KindCallout }

func (n *Callout) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"Type": n.CalloutType, "Fold": string(n.Fold)}, nil)
}

// CalloutTitle is the title line of a callout. It has inline content.
type CalloutTitle struct{ ast.BaseBlock }

func (n *CalloutTitle) Kind() ast.NodeKind            { return KindCalloutTitle }
func (n *CalloutTitle) Dump(source []byte, level int) { ast.DumpHelper(n, source, level, nil, nil) }

// Highlight is ==text==.
type Highlight struct{ ast.BaseInline }

func (n *Highlight) Kind() ast.NodeKind            { return KindHighlight }
func (n *Highlight) Dump(source []byte, level int) { ast.DumpHelper(n, source, level, nil, nil) }

// Tag is #tag.
type Tag struct {
	ast.BaseInline
	Name string // as written, without "#"
}

func (n *Tag) Kind() ast.NodeKind { return KindTag }
func (n *Tag) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"Name": n.Name}, nil)
}

// MathInline is $...$ or $$...$$ in a paragraph.
type MathInline struct {
	ast.BaseInline
	Display bool
	TeX     []byte
}

func (n *MathInline) Kind() ast.NodeKind            { return KindMathInline }
func (n *MathInline) Dump(source []byte, level int) { ast.DumpHelper(n, source, level, nil, nil) }

// MathBlock is a $$ block.
type MathBlock struct{ ast.BaseBlock }

func (n *MathBlock) Kind() ast.NodeKind            { return KindMathBlock }
func (n *MathBlock) IsRaw() bool                   { return true }
func (n *MathBlock) Dump(source []byte, level int) { ast.DumpHelper(n, source, level, nil, nil) }

// BlockID is ^id at the end of a block. The transformer moves it to the
// block as id="block-<id>".
type BlockID struct {
	ast.BaseInline
	ID string
}

func (n *BlockID) Kind() ast.NodeKind { return KindBlockID }
func (n *BlockID) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"ID": n.ID}, nil)
}

// TaskCheckBox is [x] at the start of a list item. Char is the status.
type TaskCheckBox struct {
	ast.BaseInline
	Char string
}

func (n *TaskCheckBox) Kind() ast.NodeKind { return KindTaskCheckBox }
func (n *TaskCheckBox) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"Char": n.Char}, nil)
}
