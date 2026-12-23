// Package bases evaluates Obsidian Bases (spec section 12.8) and renders
// their views to static HTML. It reads only the query data that the build
// gives it (BASE-7, SEC-11): it has no access to files, the vault, or the
// network.
package bases

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Kind is the type of a value.
type Kind int

// Value kinds. The names agree with the types of the Obsidian Help.
const (
	KNull Kind = iota
	KBool
	KNumber
	KString
	KDate
	KDuration
	KList
	KObject
	KLink
	KFile
	KRegexp
	KImage
	KHTML
	KIcon
	kCtx // "this": a file with its properties
)

var kindNames = map[Kind]string{
	KNull: "null", KBool: "boolean", KNumber: "number", KString: "string", KDate: "date",
	KDuration: "duration", KList: "list", KObject: "object", KLink: "link", KFile: "file",
	KRegexp: "regexp", KImage: "image", KHTML: "html", KIcon: "icon", kCtx: "file",
}

func (k Kind) String() string { return kindNames[k] }

// Duration is a calendar duration: months and milliseconds.
type Duration struct {
	Months int
	Millis float64
}

// Object is a map with its key order.
type Object struct {
	Keys []string
	M    map[string]Value
}

// LinkVal is a link: a target and a display text. File is nil if the
// target is not a published file (BASE-9).
type LinkVal struct {
	Target  string
	Display string
	File    *File
	URL     string // for a link to a URL
}

// Value is one value of the expression language.
type Value struct {
	K       Kind
	B       bool
	N       float64
	S       string // string, HTML, icon name, image source
	T       time.Time
	HasTime bool
	D       Duration
	L       []Value
	O       *Object
	Link    *LinkVal
	F       *File
	RE      *regexp.Regexp
	Global  bool // regexp with the g flag
}

var null = Value{}

func Bool(b bool) Value     { return Value{K: KBool, B: b} }
func Num(n float64) Value   { return Value{K: KNumber, N: n} }
func Str(s string) Value    { return Value{K: KString, S: s} }
func List(l []Value) Value  { return Value{K: KList, L: l} }
func fileVal(f *File) Value { return Value{K: KFile, F: f} }
func dateVal(t time.Time, hasTime bool) Value {
	return Value{K: KDate, T: t, HasTime: hasTime}
}

// Truthy is the truth value of a value.
func (v Value) Truthy() bool {
	switch v.K {
	case KNull:
		return false
	case KBool:
		return v.B
	case KNumber:
		return v.N != 0 && !math.IsNaN(v.N)
	case KString, KHTML:
		return v.S != ""
	case KList:
		return len(v.L) > 0
	case KObject:
		return v.O != nil && len(v.O.Keys) > 0
	case KDate:
		return !v.T.IsZero()
	}
	return true
}

// isEmpty is the result of isEmpty() and of the summary "Empty".
func (v Value) isEmpty() bool {
	switch v.K {
	case KNull:
		return true
	case KString, KHTML:
		return strings.TrimSpace(v.S) == ""
	case KList:
		return len(v.L) == 0
	case KObject:
		return v.O == nil || len(v.O.Keys) == 0
	case KNumber:
		return math.IsNaN(v.N)
	case KDate:
		return v.T.IsZero()
	}
	return false
}

// formatNumber writes a number as JavaScript does for usual values.
func formatNumber(n float64) string {
	switch {
	case math.IsNaN(n):
		return "NaN"
	case math.IsInf(n, 1):
		return "Infinity"
	case math.IsInf(n, -1):
		return "-Infinity"
	}
	if n == math.Trunc(n) && math.Abs(n) < 1e21 {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	s := strconv.FormatFloat(n, 'g', -1, 64)
	if strings.Contains(s, "e") {
		// JavaScript: 1e+21, 1e-7
		mant, exp, _ := strings.Cut(s, "e")
		if !strings.HasPrefix(exp, "-") && !strings.HasPrefix(exp, "+") {
			exp = "+" + exp
		}
		exp = strings.Replace(strings.Replace(exp, "+0", "+", 1), "-0", "-", 1)
		return mant + "e" + exp
	}
	return s
}

func formatDate(v Value) string {
	if v.HasTime {
		return v.T.Format("2006-01-02 15:04")
	}
	return v.T.Format("2006-01-02")
}

// formatDuration writes a duration in the largest units, for example
// "3 days" or "1 month 2 days".
func formatDuration(d Duration) string {
	var parts []string
	unit := func(n int64, one, many string) {
		if n == 0 {
			return
		}
		if n == 1 || n == -1 {
			parts = append(parts, fmt.Sprintf("%d %s", n, one))
		} else {
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	y, m := d.Months/12, d.Months%12
	unit(int64(y), "year", "years")
	unit(int64(m), "month", "months")
	ms := int64(d.Millis)
	days := ms / 86400000
	ms -= days * 86400000
	h := ms / 3600000
	ms -= h * 3600000
	mi := ms / 60000
	ms -= mi * 60000
	s := ms / 1000
	unit(days, "day", "days")
	unit(h, "hour", "hours")
	unit(mi, "minute", "minutes")
	unit(s, "second", "seconds")
	if len(parts) == 0 {
		return "0 seconds"
	}
	return strings.Join(parts, " ")
}

// String is the text of a value, as toString() gives it.
func (v Value) String() string {
	switch v.K {
	case KNull:
		return ""
	case KBool:
		if v.B {
			return "true"
		}
		return "false"
	case KNumber:
		return formatNumber(v.N)
	case KString, KHTML, KIcon, KImage:
		return v.S
	case KDate:
		return formatDate(v)
	case KDuration:
		return formatDuration(v.D)
	case KList:
		parts := make([]string, len(v.L))
		for i, x := range v.L {
			parts[i] = x.String()
		}
		return strings.Join(parts, ", ")
	case KObject:
		if v.O == nil {
			return "{}"
		}
		parts := make([]string, 0, len(v.O.Keys))
		for _, k := range v.O.Keys {
			parts = append(parts, k+": "+v.O.M[k].String())
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case KLink:
		if v.Link.Display != "" {
			return v.Link.Display
		}
		return v.Link.Target
	case KFile, kCtx:
		if v.F == nil {
			return ""
		}
		return v.F.Basename
	case KRegexp:
		return "/" + v.RE.String() + "/"
	}
	return ""
}

// equal compares two values for == and for list functions.
func equal(a, b Value) bool {
	if a.K == KNull || b.K == KNull {
		return a.K == b.K || (a.K == KNull && b.isEmpty()) || (b.K == KNull && a.isEmpty())
	}
	a, b = coerce(a, b)
	if a.K != b.K {
		return false
	}
	switch a.K {
	case KBool:
		return a.B == b.B
	case KNumber:
		return a.N == b.N
	case KString, KHTML, KIcon, KImage:
		return a.S == b.S
	case KDate:
		return a.T.Equal(b.T)
	case KDuration:
		return a.D == b.D
	case KList:
		if len(a.L) != len(b.L) {
			return false
		}
		for i := range a.L {
			if !equal(a.L[i], b.L[i]) {
				return false
			}
		}
		return true
	case KLink:
		if a.Link.File != nil || b.Link.File != nil {
			return a.Link.File == b.Link.File
		}
		return strings.EqualFold(a.Link.Target, b.Link.Target)
	case KFile, kCtx:
		return a.F == b.F
	}
	return false
}

// coerce makes two values comparable: a date and a date text, a link and a
// file, a number and a number text.
func coerce(a, b Value) (Value, Value) {
	if a.K == b.K {
		return a, b
	}
	switch {
	case a.K == KDate && b.K == KString:
		if d, ok := parseDate(b.S); ok {
			return a, d
		}
	case a.K == KString && b.K == KDate:
		if d, ok := parseDate(a.S); ok {
			return d, b
		}
	case a.K == KNumber && b.K == KString:
		if n, err := strconv.ParseFloat(strings.TrimSpace(b.S), 64); err == nil {
			return a, Num(n)
		}
	case a.K == KString && b.K == KNumber:
		if n, err := strconv.ParseFloat(strings.TrimSpace(a.S), 64); err == nil {
			return Num(n), b
		}
	case a.K == KLink && (b.K == KFile || b.K == kCtx):
		return fileVal(a.Link.File), Value{K: KFile, F: b.F}
	case (a.K == KFile || a.K == kCtx) && b.K == KLink:
		return Value{K: KFile, F: a.F}, fileVal(b.Link.File)
	case a.K == kCtx && b.K == KFile, a.K == KFile && b.K == kCtx:
		return Value{K: KFile, F: a.F}, Value{K: KFile, F: b.F}
	case a.K == KLink && b.K == KString:
		return Str(a.Link.Target), b
	case a.K == KString && b.K == KLink:
		return a, Str(b.Link.Target)
	}
	return a, b
}

// compare orders two values. ok is false if they cannot be ordered.
func compare(a, b Value) (int, bool) {
	a, b = coerce(a, b)
	if a.K != b.K {
		return 0, false
	}
	switch a.K {
	case KNumber:
		return cmpFloat(a.N, b.N), true
	case KString, KHTML:
		return strings.Compare(a.S, b.S), true
	case KDate:
		return a.T.Compare(b.T), true
	case KDuration:
		return cmpFloat(durMillis(a.D), durMillis(b.D)), true
	case KBool:
		switch {
		case a.B == b.B:
			return 0, true
		case !a.B:
			return -1, true
		}
		return 1, true
	case KLink:
		return strings.Compare(strings.ToLower(a.String()), strings.ToLower(b.String())), true
	case KFile:
		return strings.Compare(a.F.Path, b.F.Path), true
	}
	return 0, false
}

func cmpFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func durMillis(d Duration) float64 { return float64(d.Months)*30*86400000 + d.Millis }

// sortCompare is the order of sort and of groups: empty values come last,
// text in natural order without case (FOLD-3).
func sortCompare(a, b Value) int {
	ae, be := a.isEmpty(), b.isEmpty()
	switch {
	case ae && be:
		return 0
	case ae:
		return 1
	case be:
		return -1
	}
	if a.K == KList && b.K == KList {
		return naturalCompare(a.String(), b.String())
	}
	if c, ok := compare(a, b); ok {
		if a.K == KString || a.K == KLink {
			return naturalCompare(a.String(), b.String())
		}
		return c
	}
	return naturalCompare(a.String(), b.String())
}

// naturalCompare compares text without case, with digit runs as numbers.
func naturalCompare(a, b string) int {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for a != "" && b != "" {
		ad, bd := isDigit(a[0]), isDigit(b[0])
		if ad && bd {
			na, ra := digitRun(a)
			nb, rb := digitRun(b)
			ta, tb := strings.TrimLeft(na, "0"), strings.TrimLeft(nb, "0")
			if len(ta) != len(tb) {
				if len(ta) < len(tb) {
					return -1
				}
				return 1
			}
			if c := strings.Compare(ta, tb); c != 0 {
				return c
			}
			a, b = ra, rb
			continue
		}
		if a[0] != b[0] {
			ra, rb := []rune(a), []rune(b)
			if ra[0] < rb[0] {
				return -1
			}
			if ra[0] > rb[0] {
				return 1
			}
		}
		a, b = a[1:], b[1:]
	}
	return cmpFloat(float64(len(a)), float64(len(b)))
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func digitRun(s string) (string, string) {
	i := 0
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	return s[:i], s[i:]
}

// uniqueValues removes equal values and keeps the first of each.
func uniqueValues(l []Value) []Value {
	var out []Value
	seen := map[string]bool{}
	for _, v := range l {
		k := v.K.String() + "\x00" + strings.ToLower(v.String())
		if v.K == KFile && v.F != nil {
			k = "file\x00" + v.F.Path
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, v)
	}
	return out
}

func sortValues(l []Value) []Value {
	out := append([]Value(nil), l...)
	sort.SliceStable(out, func(i, j int) bool { return sortCompare(out[i], out[j]) < 0 })
	return out
}
