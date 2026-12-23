package bases

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
)

// MaxSteps is the evaluation step limit of one base (section 14.6).
const MaxSteps = 10_000_000

// errLimit is the error when a base goes above a limit (BASE-25).
var errLimit = errors.New("the base goes above the evaluation step limit")

// evalError is a formula error (BASE-23).
type evalError struct{ msg string }

func (e *evalError) Error() string { return e.msg }

func errf(format string, args ...any) error { return &evalError{fmt.Sprintf(format, args...)} }

// Internal kinds for the names "note" and "formula".
const (
	kNoteNS Kind = 100 + iota
	kFormulaNS
)

// env is the state of one evaluation.
type env struct {
	q        *query
	row      *File
	vars     map[string]Value
	formulas map[string]Value // results for row
	busy     map[string]bool  // formulas in evaluation, to find cycles
}

// query is the state that all evaluations of one base share.
type query struct {
	ds       *Dataset
	this     *File
	formulas map[string]node
	steps    int64
	now      time.Time
	usedNow  bool
	loc      *time.Location
	seed     string
	rawHTML  bool
	// rowEnvs keeps the formula results of each row.
	rowEnvs map[*File]*env
}

func (q *query) envFor(row *File) *env {
	if e, ok := q.rowEnvs[row]; ok {
		return e
	}
	e := &env{q: q, row: row, formulas: map[string]Value{}, busy: map[string]bool{}}
	q.rowEnvs[row] = e
	return e
}

func (e *env) step() error {
	e.q.steps++
	if e.q.steps > MaxSteps {
		return errLimit
	}
	return nil
}

func (e *env) with(vars map[string]Value) *env {
	n := *e
	m := map[string]Value{}
	for k, v := range e.vars {
		m[k] = v
	}
	for k, v := range vars {
		m[k] = v
	}
	n.vars = m
	return &n
}

// formula evaluates a formula for the row of the env.
func (e *env) formula(name string) (Value, error) {
	if v, ok := e.formulas[name]; ok {
		return v, nil
	}
	n, ok := e.q.formulas[name]
	if !ok {
		return null, nil // as Obsidian: an undefined formula is empty
	}
	if e.busy[name] {
		return null, errf("formula %q refers to itself", name)
	}
	e.busy[name] = true
	base := &env{q: e.q, row: e.row, formulas: e.formulas, busy: e.busy}
	v, err := base.eval(n)
	delete(e.busy, name)
	if err != nil {
		return null, err
	}
	e.formulas[name] = v
	return v, nil
}

func (e *env) eval(n node) (Value, error) {
	if err := e.step(); err != nil {
		return null, err
	}
	switch x := n.(type) {
	case litNode:
		return x.v, nil
	case regexNode:
		return Value{K: KRegexp, RE: x.re, Global: x.global}, nil
	case listNode:
		out := make([]Value, 0, len(x.items))
		for _, it := range x.items {
			v, err := e.eval(it)
			if err != nil {
				return null, err
			}
			out = append(out, v)
		}
		return List(out), nil
	case identNode:
		return e.ident(x.name)
	case memberNode:
		obj, err := e.eval(x.x)
		if err != nil {
			return null, err
		}
		return e.member(obj, x.name)
	case indexNode:
		obj, err := e.eval(x.x)
		if err != nil {
			return null, err
		}
		i, err := e.eval(x.i)
		if err != nil {
			return null, err
		}
		return e.index(obj, i)
	case unaryNode:
		v, err := e.eval(x.x)
		if err != nil {
			return null, err
		}
		switch x.op {
		case "!":
			return Bool(!v.Truthy()), nil
		case "-":
			if v.K != KNumber {
				if n, ok := toNumber(v); ok {
					return Num(-n), nil
				}
				return null, errf("cannot negate a %s", v.K)
			}
			return Num(-v.N), nil
		case "+":
			n, _ := toNumber(v)
			return Num(n), nil
		}
	case binaryNode:
		return e.binary(x)
	case callNode:
		return e.call(x)
	}
	return null, errf("expression not supported")
}

func (e *env) ident(name string) (Value, error) {
	if v, ok := e.vars[name]; ok {
		return v, nil
	}
	switch name {
	case "file":
		if e.row == nil {
			return null, nil
		}
		return fileVal(e.row), nil
	case "note":
		return Value{K: kNoteNS, F: e.row}, nil
	case "formula":
		return Value{K: kFormulaNS}, nil
	case "this":
		if e.q.this == nil {
			return null, nil
		}
		return Value{K: kCtx, F: e.q.this}, nil
	}
	return e.prop(e.row, name), nil
}

// prop converts a frontmatter value of a file.
func (e *env) prop(f *File, name string) Value {
	v, ok := f.prop(name)
	if !ok {
		return null
	}
	return e.fromYAML(f, v)
}

var wikiRE = regexp.MustCompile(`^!?\[\[([^\]|#]*)(#[^\]|]*)?(?:\|([^\]]*))?\]\]$`)

// fromYAML converts a frontmatter value to a value.
func (e *env) fromYAML(f *File, v any) Value {
	switch x := v.(type) {
	case nil:
		return null
	case bool:
		return Bool(x)
	case int:
		return Num(float64(x))
	case int64:
		return Num(float64(x))
	case uint64:
		return Num(float64(x))
	case float64:
		return Num(x)
	case time.Time:
		return dateVal(x.In(e.q.loc), x.Hour() != 0 || x.Minute() != 0 || x.Second() != 0)
	case string:
		s := strings.TrimSpace(x)
		if m := wikiRE.FindStringSubmatch(s); m != nil {
			return e.linkTo(f, m[1], m[3])
		}
		if d, ok := parseDateIn(s, e.q.loc); ok && looksLikeDate(s) {
			return d
		}
		return Str(x)
	case []any:
		out := make([]Value, len(x))
		for i, it := range x {
			out[i] = e.fromYAML(f, it)
		}
		return List(out)
	case map[string]any:
		o := &Object{M: map[string]Value{}}
		for k := range x {
			o.Keys = append(o.Keys, k)
		}
		sort.Strings(o.Keys)
		for _, k := range o.Keys {
			o.M[k] = e.fromYAML(f, x[k])
		}
		return Value{K: KObject, O: o}
	}
	return Str(fmt.Sprint(v))
}

var dateLikeRE = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}([T ]\d{2}:\d{2}(:\d{2}(\.\d+)?)?(Z|[+-]\d{2}:?\d{2})?)?$`)

func looksLikeDate(s string) bool { return dateLikeRE.MatchString(s) }

// linkTo makes a link from the file from to a target (BASE-9, BASE-10).
func (e *env) linkTo(from *File, target, display string) Value {
	target = strings.TrimSpace(target)
	lv := &LinkVal{Target: target, Display: strings.TrimSpace(display)}
	if strings.Contains(target, "://") {
		lv.URL = target
	} else if e.q.ds != nil && e.q.ds.Resolve != nil {
		lv.File = e.q.ds.Resolve(from, target)
	}
	return Value{K: KLink, Link: lv}
}

func (e *env) member(obj Value, name string) (Value, error) {
	switch obj.K {
	case kNoteNS:
		return e.prop(obj.F, name), nil
	case kFormulaNS:
		return e.formula(name)
	case kCtx:
		switch name {
		case "file":
			return fileVal(obj.F), nil
		case "note":
			return Value{K: kNoteNS, F: obj.F}, nil
		}
		return e.prop(obj.F, name), nil
	case KFile:
		return e.fileField(obj.F, name)
	case KLink:
		if name == "file" {
			return fileVal(obj.Link.File), nil
		}
		return null, nil
	case KDate:
		t := obj.T
		switch name {
		case "year":
			return Num(float64(t.Year())), nil
		case "month":
			return Num(float64(t.Month())), nil
		case "day":
			return Num(float64(t.Day())), nil
		case "hour":
			return Num(float64(t.Hour())), nil
		case "minute":
			return Num(float64(t.Minute())), nil
		case "second":
			return Num(float64(t.Second())), nil
		case "millisecond":
			return Num(float64(t.Nanosecond() / 1e6)), nil
		}
	case KDuration:
		ms := durMillis(obj.D)
		div := map[string]float64{"days": 86400000, "hours": 3600000, "minutes": 60000, "seconds": 1000, "milliseconds": 1,
			"weeks": 7 * 86400000}
		if d, ok := div[name]; ok {
			return Num(math.Trunc(ms / d)), nil
		}
		switch name {
		case "months":
			return Num(float64(obj.D.Months)), nil
		case "years":
			return Num(float64(obj.D.Months / 12)), nil
		}
	case KString, KHTML:
		if name == "length" {
			return Num(float64(len([]rune(obj.S)))), nil
		}
	case KList:
		if name == "length" {
			return Num(float64(len(obj.L))), nil
		}
	case KObject:
		if obj.O != nil {
			if v, ok := obj.O.M[name]; ok {
				return v, nil
			}
		}
		return null, nil
	case KNull:
		return null, nil
	}
	return null, nil
}

func (e *env) fileField(f *File, name string) (Value, error) {
	if f == nil {
		return null, nil
	}
	date := func(t time.Time) Value {
		if t.IsZero() {
			return null
		}
		return dateVal(t.In(e.q.loc), true)
	}
	links := func(refs []LinkRef) Value {
		out := make([]Value, 0, len(refs))
		for _, r := range refs {
			out = append(out, Value{K: KLink, Link: &LinkVal{Target: r.Target, Display: r.Display, File: r.File}})
		}
		return List(out)
	}
	switch name {
	case "name":
		return Str(f.Name), nil
	case "basename":
		return Str(f.Basename), nil
	case "path":
		return Str(f.Rel), nil
	case "folder":
		return Str(f.Folder), nil
	case "ext":
		return Str(f.Ext), nil
	case "size":
		return Num(float64(f.Size)), nil
	case "ctime":
		return date(f.Ctime), nil
	case "mtime":
		return date(f.Mtime), nil
	case "tags":
		out := make([]Value, 0, len(f.Tags))
		for _, t := range f.Tags {
			out = append(out, Str("#"+strings.TrimPrefix(t, "#")))
		}
		return List(out), nil
	case "links":
		return links(f.Links), nil
	case "embeds":
		return links(f.Embeds), nil
	case "backlinks":
		out := make([]Value, 0, len(f.Backlinks))
		for _, b := range f.Backlinks {
			out = append(out, Value{K: KLink, Link: &LinkVal{Target: b.Basename, File: b}})
		}
		return List(out), nil
	case "properties":
		o := &Object{M: map[string]Value{}}
		o.Keys = append(o.Keys, f.PropOrder...)
		for _, k := range o.Keys {
			o.M[k] = e.prop(f, k)
		}
		return Value{K: KObject, O: o}, nil
	case "file":
		return fileVal(f), nil
	}
	return null, nil
}

func (e *env) index(obj, i Value) (Value, error) {
	switch obj.K {
	case KList:
		n, ok := toNumber(i)
		if !ok {
			return null, nil
		}
		k := int(n)
		if k < 0 {
			k += len(obj.L)
		}
		if k < 0 || k >= len(obj.L) {
			return null, nil
		}
		return obj.L[k], nil
	case KString:
		r := []rune(obj.S)
		n, ok := toNumber(i)
		if !ok || int(n) < 0 || int(n) >= len(r) {
			return null, nil
		}
		return Str(string(r[int(n)])), nil
	}
	return e.member(obj, i.String())
}

func toNumber(v Value) (float64, bool) {
	switch v.K {
	case KNumber:
		return v.N, true
	case KBool:
		if v.B {
			return 1, true
		}
		return 0, true
	case KString:
		var f float64
		if _, err := fmt.Sscanf(strings.TrimSpace(v.S), "%g", &f); err == nil {
			return f, true
		}
	case KNull:
		return 0, true
	case KDate:
		return float64(v.T.UnixMilli()), true
	case KDuration:
		return durMillis(v.D), true
	}
	return math.NaN(), false
}

func (e *env) binary(x binaryNode) (Value, error) {
	l, err := e.eval(x.l)
	if err != nil {
		return null, err
	}
	switch x.op {
	case "&&":
		if !l.Truthy() {
			return l, nil
		}
		return e.eval(x.r)
	case "||":
		if l.Truthy() {
			return l, nil
		}
		return e.eval(x.r)
	}
	r, err := e.eval(x.r)
	if err != nil {
		return null, err
	}
	switch x.op {
	case "==":
		return Bool(equal(l, r)), nil
	case "!=":
		return Bool(!equal(l, r)), nil
	case "<", ">", "<=", ">=":
		if l.K == KNull || r.K == KNull {
			return Bool(false), nil
		}
		c, ok := compare(l, r)
		if !ok {
			return Bool(false), nil
		}
		switch x.op {
		case "<":
			return Bool(c < 0), nil
		case ">":
			return Bool(c > 0), nil
		case "<=":
			return Bool(c <= 0), nil
		}
		return Bool(c >= 0), nil
	case "+":
		return e.add(l, r)
	case "-":
		return e.sub(l, r)
	case "*", "/", "%":
		a, ok1 := toNumber(l)
		b, ok2 := toNumber(r)
		if !ok1 || !ok2 {
			return null, errf("cannot use %s with a %s and a %s", x.op, l.K, r.K)
		}
		switch x.op {
		case "*":
			return Num(a * b), nil
		case "/":
			return Num(a / b), nil
		}
		return Num(math.Mod(a, b)), nil
	}
	return null, errf("operator %s not supported", x.op)
}

func (e *env) add(l, r Value) (Value, error) {
	switch {
	case l.K == KDate:
		d, ok := toDuration(r)
		if !ok {
			return null, errf("cannot add a %s to a date", r.K)
		}
		return addDuration(l, d, 1), nil
	case l.K == KDuration && r.K == KDate:
		return addDuration(r, l.D, 1), nil
	case l.K == KDuration && r.K == KDuration:
		return Value{K: KDuration, D: Duration{l.D.Months + r.D.Months, l.D.Millis + r.D.Millis}}, nil
	case l.K == KNumber && r.K == KNumber:
		return Num(l.N + r.N), nil
	case l.K == KList && r.K == KList:
		return List(append(append([]Value(nil), l.L...), r.L...)), nil
	case l.K == KString || r.K == KString || l.K == KHTML || r.K == KHTML:
		return Str(l.String() + r.String()), nil
	case l.K == KNull && r.K == KNumber, l.K == KNumber && r.K == KNull,
		l.K == KBool || r.K == KBool:
		a, _ := toNumber(l)
		b, _ := toNumber(r)
		return Num(a + b), nil
	}
	return Str(l.String() + r.String()), nil
}

func (e *env) sub(l, r Value) (Value, error) {
	switch {
	case l.K == KDate && r.K == KDate:
		return Value{K: KDuration, D: Duration{Millis: float64(l.T.Sub(r.T).Milliseconds())}}, nil
	case l.K == KDate && r.K == KString:
		if d, ok := parseDateIn(r.S, e.q.loc); ok && looksLikeDate(r.S) {
			return Value{K: KDuration, D: Duration{Millis: float64(l.T.Sub(d.T).Milliseconds())}}, nil
		}
		d, ok := toDuration(r)
		if !ok {
			return null, errf("cannot subtract %q from a date", r.S)
		}
		return addDuration(l, d, -1), nil
	case l.K == KDate:
		d, ok := toDuration(r)
		if !ok {
			return null, errf("cannot subtract a %s from a date", r.K)
		}
		return addDuration(l, d, -1), nil
	case l.K == KDuration && r.K == KDuration:
		return Value{K: KDuration, D: Duration{l.D.Months - r.D.Months, l.D.Millis - r.D.Millis}}, nil
	}
	a, ok1 := toNumber(l)
	b, ok2 := toNumber(r)
	if !ok1 || !ok2 {
		return null, errf("cannot subtract a %s from a %s", r.K, l.K)
	}
	return Num(a - b), nil
}

func toDuration(v Value) (Duration, bool) {
	switch v.K {
	case KDuration:
		return v.D, true
	case KString:
		return parseDuration(v.S)
	case KNumber:
		return Duration{Millis: v.N}, true
	}
	return Duration{}, false
}

func addDuration(d Value, dur Duration, sign int) Value {
	t := d.T.AddDate(0, sign*dur.Months, 0)
	t = t.Add(time.Duration(float64(sign)*dur.Millis) * time.Millisecond)
	hasTime := d.HasTime || math.Mod(dur.Millis, 86400000) != 0
	return dateVal(t, hasTime)
}

// call evaluates a function call or a method call.
func (e *env) call(x callNode) (Value, error) {
	switch fn := x.fn.(type) {
	case identNode:
		if _, isVar := e.vars[fn.name]; !isVar {
			return e.global(fn.name, x.args)
		}
		return null, errf("%s is not a function", fn.name)
	case memberNode:
		recv, err := e.eval(fn.x)
		if err != nil {
			return null, err
		}
		return e.method(recv, fn.name, x.args)
	}
	return null, errf("not a function")
}

func (e *env) evalArgs(args []node) ([]Value, error) {
	out := make([]Value, len(args))
	for i, a := range args {
		v, err := e.eval(a)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}
