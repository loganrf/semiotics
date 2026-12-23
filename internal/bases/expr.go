package bases

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxExprLen is the length limit of one expression (section 14.6).
const MaxExprLen = 4 << 10

type tokKind int

const (
	tEOF tokKind = iota
	tNum
	tStr
	tIdent
	tRegex
	tOp
)

type token struct {
	k   tokKind
	s   string // operator, identifier, or string value
	n   float64
	re  string
	flg string
	pos int
}

// node is a node of an expression tree.
type node interface{}

type (
	litNode    struct{ v Value }
	identNode  struct{ name string }
	memberNode struct {
		x    node
		name string
	}
	indexNode struct{ x, i node }
	callNode  struct {
		fn   node // identNode (global function) or memberNode (method)
		args []node
	}
	unaryNode struct {
		op string
		x  node
	}
	binaryNode struct {
		op   string
		l, r node
	}
	regexNode struct {
		re     *regexp.Regexp
		global bool
	}
	listNode struct{ items []node }
)

// ParseError is an expression syntax error.
type ParseError struct {
	Expr string
	Pos  int
	Msg  string
}

func (e *ParseError) Error() string { return fmt.Sprintf("%s at position %d", e.Msg, e.Pos+1) }

func lex(src string) ([]token, error) {
	var toks []token
	i := 0
	operand := func() bool {
		if len(toks) == 0 {
			return false
		}
		t := toks[len(toks)-1]
		switch t.k {
		case tNum, tStr, tIdent, tRegex:
			return true
		case tOp:
			return t.s == ")" || t.s == "]"
		}
		return false
	}
	for i < len(src) {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(src) && src[i+1] >= '0' && src[i+1] <= '9' && !operand():
			j := i
			for j < len(src) && (src[j] >= '0' && src[j] <= '9' || src[j] == '.') {
				j++
			}
			n, err := strconv.ParseFloat(src[i:j], 64)
			if err != nil {
				return nil, &ParseError{src, i, "a number is not valid"}
			}
			toks = append(toks, token{k: tNum, n: n, pos: i})
			i = j
		case c == '"' || c == '\'':
			var b strings.Builder
			j := i + 1
			closed := false
			for j < len(src) {
				d := src[j]
				if d == '\\' && j+1 < len(src) {
					switch src[j+1] {
					case 'n':
						b.WriteByte('\n')
					case 't':
						b.WriteByte('\t')
					case 'r':
						b.WriteByte('\r')
					default:
						b.WriteByte(src[j+1])
					}
					j += 2
					continue
				}
				if d == c {
					closed = true
					j++
					break
				}
				b.WriteByte(d)
				j++
			}
			if !closed {
				return nil, &ParseError{src, i, "a text value has no closing quote"}
			}
			toks = append(toks, token{k: tStr, s: b.String(), pos: i})
			i = j
		case c == '/' && !operand():
			j := i + 1
			inClass := false
			for j < len(src) {
				d := src[j]
				if d == '\\' {
					j += 2
					continue
				}
				if d == '[' {
					inClass = true
				} else if d == ']' {
					inClass = false
				} else if d == '/' && !inClass {
					break
				}
				j++
			}
			if j >= len(src) {
				return nil, &ParseError{src, i, "a regular expression has no closing /"}
			}
			pat := src[i+1 : j]
			j++
			k := j
			for k < len(src) && (src[k] >= 'a' && src[k] <= 'z') {
				k++
			}
			toks = append(toks, token{k: tRegex, re: pat, flg: src[j:k], pos: i})
			i = k
		case isIdentStart(src, i):
			j := i
			for j < len(src) {
				r, w := utf8.DecodeRuneInString(src[j:])
				if !(r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)) {
					break
				}
				j += w
			}
			toks = append(toks, token{k: tIdent, s: src[i:j], pos: i})
			i = j
		default:
			op := ""
			for _, o := range []string{"&&", "||", "==", "!=", ">=", "<="} {
				if strings.HasPrefix(src[i:], o) {
					op = o
					break
				}
			}
			if op == "" && strings.ContainsRune("+-*/%<>!()[],.?:", rune(c)) {
				op = string(c)
			}
			if op == "" {
				return nil, &ParseError{src, i, fmt.Sprintf("the character %q is not valid", c)}
			}
			toks = append(toks, token{k: tOp, s: op, pos: i})
			i += len(op)
		}
	}
	toks = append(toks, token{k: tEOF, pos: len(src)})
	return toks, nil
}

func isIdentStart(s string, i int) bool {
	r, _ := utf8.DecodeRuneInString(s[i:])
	return r == '_' || r == '$' || unicode.IsLetter(r)
}

type parser struct {
	src  string
	toks []token
	p    int
}

// Parse parses one expression.
func Parse(src string) (node, error) {
	if len(src) > MaxExprLen {
		return nil, &ParseError{src, 0, fmt.Sprintf("the expression is longer than %d bytes", MaxExprLen)}
	}
	toks, err := lex(src)
	if err != nil {
		return nil, err
	}
	ps := &parser{src: src, toks: toks}
	n, err := ps.expr(0)
	if err != nil {
		return nil, err
	}
	if t := ps.peek(); t.k != tEOF {
		return nil, ps.errAt(t, "unexpected text")
	}
	return n, nil
}

func (ps *parser) peek() token { return ps.toks[ps.p] }
func (ps *parser) next() token { t := ps.toks[ps.p]; ps.p++; return t }

func (ps *parser) errAt(t token, msg string) error {
	return &ParseError{ps.src, t.pos, msg}
}

func (ps *parser) isOp(s string) bool {
	t := ps.peek()
	return t.k == tOp && t.s == s
}

func (ps *parser) expect(s string) error {
	if !ps.isOp(s) {
		return ps.errAt(ps.peek(), fmt.Sprintf("%q expected", s))
	}
	ps.p++
	return nil
}

var binPrec = map[string]int{
	"||": 1, "&&": 2, "==": 3, "!=": 3, "<": 4, ">": 4, "<=": 4, ">=": 4,
	"+": 5, "-": 5, "*": 6, "/": 6, "%": 6,
}

func (ps *parser) expr(minPrec int) (node, error) {
	l, err := ps.unary()
	if err != nil {
		return nil, err
	}
	for {
		t := ps.peek()
		if t.k != tOp {
			return l, nil
		}
		if t.s == "?" && minPrec == 0 {
			// Conditional: a ? b : c
			ps.p++
			a, err := ps.expr(0)
			if err != nil {
				return nil, err
			}
			if err := ps.expect(":"); err != nil {
				return nil, err
			}
			b, err := ps.expr(0)
			if err != nil {
				return nil, err
			}
			l = callNode{fn: identNode{"if"}, args: []node{l, a, b}}
			continue
		}
		prec, ok := binPrec[t.s]
		if !ok || prec <= minPrec {
			return l, nil
		}
		ps.p++
		r, err := ps.expr(prec)
		if err != nil {
			return nil, err
		}
		l = binaryNode{op: t.s, l: l, r: r}
	}
}

func (ps *parser) unary() (node, error) {
	if ps.isOp("!") || ps.isOp("-") || ps.isOp("+") {
		op := ps.next().s
		x, err := ps.unary()
		if err != nil {
			return nil, err
		}
		return unaryNode{op: op, x: x}, nil
	}
	return ps.postfix()
}

func (ps *parser) postfix() (node, error) {
	x, err := ps.primary()
	if err != nil {
		return nil, err
	}
	for {
		switch {
		case ps.isOp("."):
			ps.p++
			t := ps.next()
			if t.k != tIdent {
				return nil, ps.errAt(t, "a name expected after '.'")
			}
			x = memberNode{x: x, name: t.s}
		case ps.isOp("["):
			ps.p++
			i, err := ps.expr(0)
			if err != nil {
				return nil, err
			}
			if err := ps.expect("]"); err != nil {
				return nil, err
			}
			x = indexNode{x: x, i: i}
		case ps.isOp("("):
			ps.p++
			args, err := ps.args(")")
			if err != nil {
				return nil, err
			}
			switch x.(type) {
			case identNode, memberNode:
			default:
				return nil, ps.errAt(ps.peek(), "only a function or a method can be called")
			}
			x = callNode{fn: x, args: args}
		default:
			return x, nil
		}
	}
}

func (ps *parser) args(end string) ([]node, error) {
	var args []node
	if ps.isOp(end) {
		ps.p++
		return args, nil
	}
	for {
		a, err := ps.expr(0)
		if err != nil {
			return nil, err
		}
		args = append(args, a)
		if ps.isOp(",") {
			ps.p++
			continue
		}
		if err := ps.expect(end); err != nil {
			return nil, err
		}
		return args, nil
	}
}

func (ps *parser) primary() (node, error) {
	t := ps.next()
	switch t.k {
	case tNum:
		return litNode{Num(t.n)}, nil
	case tStr:
		return litNode{Str(t.s)}, nil
	case tRegex:
		re, global, err := compileRegex(t.re, t.flg)
		if err != nil {
			return nil, ps.errAt(t, err.Error())
		}
		return regexNode{re: re, global: global}, nil
	case tIdent:
		switch t.s {
		case "true":
			return litNode{Bool(true)}, nil
		case "false":
			return litNode{Bool(false)}, nil
		case "null", "undefined":
			return litNode{null}, nil
		}
		return identNode{t.s}, nil
	case tOp:
		switch t.s {
		case "(":
			x, err := ps.expr(0)
			if err != nil {
				return nil, err
			}
			if err := ps.expect(")"); err != nil {
				return nil, err
			}
			return x, nil
		case "[":
			items, err := ps.args("]")
			if err != nil {
				return nil, err
			}
			return listNode{items}, nil
		}
	case tEOF:
		return nil, ps.errAt(t, "the expression ends too early")
	}
	return nil, ps.errAt(t, "unexpected "+strconv.Quote(t.s))
}

// compileRegex compiles a JavaScript regular expression with RE2 (BASE-21).
func compileRegex(pat, flags string) (*regexp.Regexp, bool, error) {
	prefix := ""
	global := false
	for _, f := range flags {
		switch f {
		case 'i':
			prefix += "i"
		case 'm':
			prefix += "m"
		case 's':
			prefix += "s"
		case 'g':
			global = true
		case 'u', 'y', 'd', 'v':
		default:
			return nil, false, fmt.Errorf("the regular expression flag %q is not valid", f)
		}
	}
	if prefix != "" {
		pat = "(?" + prefix + ")" + pat
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return nil, false, fmt.Errorf("the regular expression is not supported (RE2 syntax): %v", err)
	}
	return re, global, nil
}
