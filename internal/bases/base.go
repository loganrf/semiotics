package bases

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// MaxSourceSize is the size limit of one base file or base block (section 14.6).
const MaxSourceSize = 256 << 10

// Base is a parsed base (section 12.8.1).
type Base struct {
	Filters      *Filter
	Formulas     map[string]node
	FormulaNames []string
	Display      map[string]string // property key (note.x, formula.x, file.x) -> displayName
	Summaries    map[string]node   // custom summary formulas
	Views        []*View
}

// Filter is a filter tree: an expression, or and/or/not of filters.
type Filter struct {
	Op   string // expr, and, or, not
	Expr node
	Src  string
	Sub  []*Filter
	Line int
}

// View is one view of a base.
type View struct {
	Type          string
	Name          string
	Limit         int
	Filters       *Filter
	GroupBy       string
	GroupDesc     bool
	GroupOrder    []any // nil: automatic order
	HasGroupOrder bool
	Sort          []SortKey
	Order         []string
	Summaries     map[string]string // property -> summary name
	Image         string
	// Options holds all keys of the view, also the keys that semiotics
	// does not use, for later layouts (BASE-43).
	Options map[string]any
}

// SortKey is one sort entry.
type SortKey struct {
	Property string
	Desc     bool
}

// Problem is an error in a base: a YAML error, an unknown key, or an
// expression syntax error (BASE-24).
type Problem struct {
	Line int
	Msg  string
}

func (p *Problem) Error() string { return p.Msg }

func problem(n *yaml.Node, format string, args ...any) *Problem {
	line := 0
	if n != nil {
		line = n.Line
	}
	return &Problem{Line: line, Msg: fmt.Sprintf(format, args...)}
}

// ParseBase parses the YAML of a base file or a base block. lineBase is
// added to the line numbers of problems.
func ParseBase(src []byte, lineBase int) (*Base, *Problem) {
	b, p := parseBase(src)
	if p != nil {
		p.Line += lineBase
	}
	return b, p
}

func parseBase(src []byte) (*Base, *Problem) {
	if len(src) > MaxSourceSize {
		return nil, &Problem{Msg: fmt.Sprintf("the base is larger than %d KiB", MaxSourceSize>>10)}
	}
	b := &Base{Formulas: map[string]node{}, Display: map[string]string{}, Summaries: map[string]node{}}
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, &Problem{Msg: "the YAML is not valid: " + strings.TrimPrefix(err.Error(), "yaml: ")}
	}
	if len(doc.Content) == 0 {
		return b, nil
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		return b, nil
	}
	if root.Kind != yaml.MappingNode {
		return nil, problem(root, "the base must be a mapping of keys")
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		if isNull(v) {
			continue
		}
		var p *Problem
		switch k.Value {
		case "filters":
			b.Filters, p = parseFilter(v)
		case "formulas":
			p = parseNamedExprs(v, "formulas", func(name string, n node) {
				b.Formulas[name] = n
				b.FormulaNames = append(b.FormulaNames, name)
			})
		case "summaries":
			p = parseNamedExprs(v, "summaries", func(name string, n node) { b.Summaries[name] = n })
		case "properties":
			p = parseProperties(v, b.Display)
		case "views":
			if v.Kind != yaml.SequenceNode {
				return nil, problem(v, "views must be a list")
			}
			for _, vn := range v.Content {
				view, p := parseView(vn)
				if p != nil {
					return nil, p
				}
				b.Views = append(b.Views, view)
			}
		default:
			return nil, problem(k, "unknown key %q", k.Value)
		}
		if p != nil {
			return nil, p
		}
	}
	if len(b.Views) == 0 {
		// As Obsidian: a base without views shows one table.
		b.Views = []*View{{Type: "table", Name: "Table", Options: map[string]any{}}}
	}
	return b, nil
}

func isNull(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.Tag == "!!null" }

func parseExpr(n *yaml.Node) (node, *Problem) {
	if n.Kind != yaml.ScalarNode {
		return nil, problem(n, "an expression must be text")
	}
	x, err := Parse(n.Value)
	if err != nil {
		return nil, problem(n, "expression syntax error: %v", err)
	}
	return x, nil
}

func parseFilter(n *yaml.Node) (*Filter, *Problem) {
	switch n.Kind {
	case yaml.ScalarNode:
		x, p := parseExpr(n)
		if p != nil {
			return nil, p
		}
		return &Filter{Op: "expr", Expr: x, Src: n.Value, Line: n.Line}, nil
	case yaml.MappingNode:
		if len(n.Content) != 2 {
			return nil, problem(n, "a filter object must have exactly one key: and, or, or not")
		}
		k, v := n.Content[0], n.Content[1]
		op := k.Value
		if op != "and" && op != "or" && op != "not" {
			return nil, problem(k, "unknown filter key %q: use and, or, or not", op)
		}
		f := &Filter{Op: op, Line: k.Line}
		if isNull(v) {
			return f, nil
		}
		if v.Kind != yaml.SequenceNode {
			return nil, problem(v, "%s must be a list of filters", op)
		}
		for _, c := range v.Content {
			sub, p := parseFilter(c)
			if p != nil {
				return nil, p
			}
			f.Sub = append(f.Sub, sub)
		}
		return f, nil
	}
	return nil, problem(n, "a filter must be text or an object")
}

func parseNamedExprs(n *yaml.Node, key string, add func(string, node)) *Problem {
	if n.Kind != yaml.MappingNode {
		return problem(n, "%s must be a mapping", key)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if isNull(v) {
			continue
		}
		x, p := parseExpr(v)
		if p != nil {
			return p
		}
		add(k.Value, x)
	}
	return nil
}

func parseProperties(n *yaml.Node, out map[string]string) *Problem {
	if n.Kind != yaml.MappingNode {
		return problem(n, "properties must be a mapping")
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if v.Kind != yaml.MappingNode {
			continue
		}
		for j := 0; j+1 < len(v.Content); j += 2 {
			if v.Content[j].Value == "displayName" && v.Content[j+1].Kind == yaml.ScalarNode {
				if d := strings.TrimSpace(v.Content[j+1].Value); d != "" {
					out[k.Value] = d
				}
			}
		}
	}
	return nil
}

func parseView(n *yaml.Node) (*View, *Problem) {
	if n.Kind != yaml.MappingNode {
		return nil, problem(n, "a view must be a mapping")
	}
	v := &View{Options: map[string]any{}}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, val := n.Content[i], n.Content[i+1]
		var raw any
		_ = val.Decode(&raw)
		v.Options[k.Value] = raw
		if isNull(val) {
			continue
		}
		switch k.Value {
		case "type":
			v.Type = strings.TrimSpace(val.Value)
		case "name":
			v.Name = strings.TrimSpace(val.Value)
		case "limit":
			var l int
			if err := val.Decode(&l); err != nil || l < 0 {
				return nil, problem(val, "limit must be a positive integer")
			}
			v.Limit = l
		case "filters":
			f, p := parseFilter(val)
			if p != nil {
				return nil, p
			}
			v.Filters = f
		case "groupBy":
			switch val.Kind {
			case yaml.ScalarNode:
				v.GroupBy = strings.TrimSpace(val.Value)
			case yaml.MappingNode:
				for j := 0; j+1 < len(val.Content); j += 2 {
					switch val.Content[j].Value {
					case "property":
						v.GroupBy = strings.TrimSpace(val.Content[j+1].Value)
					case "direction":
						v.GroupDesc = val.Content[j+1].Value == "DESC"
					}
				}
			}
		case "groupOrder":
			if val.Kind == yaml.SequenceNode {
				v.HasGroupOrder = true
				for _, c := range val.Content {
					var x any
					_ = c.Decode(&x)
					v.GroupOrder = append(v.GroupOrder, x)
				}
			}
		case "sort":
			if val.Kind != yaml.SequenceNode {
				continue // as Obsidian: a sort that is not a list is ignored
			}
			for _, c := range val.Content {
				if c.Kind != yaml.MappingNode {
					continue
				}
				sk := SortKey{}
				dir := ""
				for j := 0; j+1 < len(c.Content); j += 2 {
					switch c.Content[j].Value {
					case "property":
						sk.Property = strings.TrimSpace(c.Content[j+1].Value)
					case "direction":
						dir = c.Content[j+1].Value
					}
				}
				if sk.Property == "" || (dir != "ASC" && dir != "DESC") {
					continue // as Obsidian: an entry with another direction is ignored
				}
				sk.Desc = dir == "DESC"
				v.Sort = append(v.Sort, sk)
			}
		case "order":
			if val.Kind != yaml.SequenceNode {
				return nil, problem(val, "order must be a list")
			}
			for _, c := range val.Content {
				if c.Kind == yaml.ScalarNode && strings.TrimSpace(c.Value) != "" {
					v.Order = append(v.Order, strings.TrimSpace(c.Value))
				}
			}
		case "summaries":
			if val.Kind != yaml.MappingNode {
				return nil, problem(val, "summaries must be a mapping")
			}
			v.Summaries = map[string]string{}
			for j := 0; j+1 < len(val.Content); j += 2 {
				v.Summaries[val.Content[j].Value] = strings.TrimSpace(val.Content[j+1].Value)
			}
		case "image":
			v.Image = strings.TrimSpace(val.Value)
		}
	}
	if v.Type == "" {
		v.Type = "table"
	}
	if v.Name == "" {
		v.Name = strings.ToUpper(v.Type[:1]) + v.Type[1:]
	}
	return v, nil
}
