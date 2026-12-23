package bases

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

func argN(args []Value, i int) Value {
	if i < len(args) {
		return args[i]
	}
	return null
}

// global evaluates a global function (Appendix B).
func (e *env) global(name string, argNodes []node) (Value, error) {
	if name == "if" {
		if len(argNodes) < 2 {
			return null, errf("if() needs 2 or 3 arguments")
		}
		c, err := e.eval(argNodes[0])
		if err != nil {
			return null, err
		}
		if c.Truthy() {
			return e.eval(argNodes[1])
		}
		if len(argNodes) > 2 {
			return e.eval(argNodes[2])
		}
		return null, nil
	}
	args, err := e.evalArgs(argNodes)
	if err != nil {
		return null, err
	}
	a0 := argN(args, 0)
	switch name {
	case "now":
		e.q.usedNow = true
		return dateVal(e.q.now.In(e.q.loc), true), nil
	case "today":
		e.q.usedNow = true
		n := e.q.now.In(e.q.loc)
		return dateVal(time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, e.q.loc), false), nil
	case "date":
		if a0.K == KDate {
			return a0, nil
		}
		d, ok := parseDateIn(a0.String(), e.q.loc)
		if !ok {
			return null, errf("date(): %q is not a date", a0.String())
		}
		return d, nil
	case "duration":
		d, ok := toDuration(a0)
		if !ok {
			return null, errf("duration(): %q is not a duration", a0.String())
		}
		return Value{K: KDuration, D: d}, nil
	case "number":
		switch a0.K {
		case KBool:
			n, _ := toNumber(a0)
			return Num(n), nil
		case KDate:
			return Num(float64(a0.T.UnixMilli())), nil
		case KDuration:
			return Num(durMillis(a0.D)), nil
		case KNumber:
			return a0, nil
		case KString:
			s := strings.TrimSpace(a0.S)
			if n, err := strconv.ParseFloat(s, 64); err == nil {
				return Num(n), nil
			}
		}
		return null, errf("number(): %q is not a number", a0.String())
	case "list":
		if a0.K == KList {
			return a0, nil
		}
		if a0.K == KNull {
			return List(nil), nil
		}
		return List([]Value{a0}), nil
	case "max", "min":
		if len(args) == 1 && a0.K == KList {
			args = a0.L
		}
		var best float64
		found := false
		for _, a := range args {
			n, ok := toNumber(a)
			if !ok || a.K == KNull {
				continue
			}
			if !found || (name == "max" && n > best) || (name == "min" && n < best) {
				best, found = n, true
			}
		}
		if !found {
			return null, nil
		}
		return Num(best), nil
	case "file":
		switch a0.K {
		case KFile:
			return a0, nil
		case KLink:
			return fileVal(a0.Link.File), nil
		}
		f := e.resolve(a0.String())
		if f == nil {
			return null, nil
		}
		return fileVal(f), nil
	case "link":
		disp := ""
		if len(args) > 1 {
			disp = args[1].String()
		}
		switch a0.K {
		case KFile:
			if a0.F == nil {
				return null, nil
			}
			return Value{K: KLink, Link: &LinkVal{Target: a0.F.Basename, Display: disp, File: a0.F}}, nil
		case KLink:
			l := *a0.Link
			if disp != "" {
				l.Display = disp
			}
			return Value{K: KLink, Link: &l}, nil
		}
		t := a0.String()
		if m := wikiRE.FindStringSubmatch(strings.TrimSpace(t)); m != nil {
			t = m[1]
		}
		return e.linkTo(e.thisOrRow(), t, disp), nil
	case "image":
		src := ""
		switch a0.K {
		case KFile:
			if a0.F == nil {
				return null, nil
			}
			return Value{K: KImage, F: a0.F}, nil
		case KLink:
			if a0.Link.File != nil {
				return Value{K: KImage, F: a0.Link.File}, nil
			}
			src = a0.Link.URL
		default:
			src = strings.TrimSpace(a0.String())
		}
		if strings.Contains(src, "://") {
			return Value{K: KImage, S: src}, nil
		}
		if m := wikiRE.FindStringSubmatch(src); m != nil {
			src = m[1]
		}
		if f := e.resolve(src); f != nil {
			return Value{K: KImage, F: f}, nil
		}
		return null, nil
	case "icon":
		return Value{K: KIcon, S: a0.String()}, nil
	case "html":
		if !e.q.rawHTML {
			return Str(a0.String()), nil // BASE-22: the text is escaped
		}
		return Value{K: KHTML, S: a0.String()}, nil
	case "escapeHTML":
		return Str(html.EscapeString(a0.String())), nil
	case "random":
		// BASE-20: a value from the commit, the base, and the row.
		key := e.q.seed
		if e.row != nil {
			key += "\x00" + e.row.Path
		}
		e.q.steps++
		key += "\x00" + strconv.FormatInt(e.q.steps, 10)
		sum := sha256.Sum256([]byte(key))
		return Num(float64(binary.BigEndian.Uint64(sum[:8])>>11) / (1 << 53)), nil
	}
	return null, errf("the function %s() does not exist", name)
}

func (e *env) thisOrRow() *File {
	if e.row != nil {
		return e.row
	}
	return e.q.this
}

func (e *env) resolve(target string) *File {
	if e.q.ds == nil || e.q.ds.Resolve == nil {
		return nil
	}
	return e.q.ds.Resolve(e.thisOrRow(), strings.TrimSpace(target))
}

// method evaluates a method of a value (Appendix B).
func (e *env) method(recv Value, name string, argNodes []node) (Value, error) {
	// Methods with an expression argument.
	if recv.K == KList {
		switch name {
		case "filter", "map":
			if len(argNodes) != 1 {
				return null, errf("%s() needs 1 argument", name)
			}
			out := []Value{}
			child := e.with(nil)
			for i, v := range recv.L {
				child.vars["value"], child.vars["index"] = v, Num(float64(i))
				r, err := child.eval(argNodes[0])
				if err != nil {
					return null, err
				}
				if name == "map" {
					out = append(out, r)
				} else if r.Truthy() {
					out = append(out, v)
				}
			}
			return List(out), nil
		case "reduce":
			if len(argNodes) != 2 {
				return null, errf("reduce() needs 2 arguments")
			}
			acc, err := e.eval(argNodes[1])
			if err != nil {
				return null, err
			}
			child := e.with(nil)
			for i, v := range recv.L {
				child.vars["value"], child.vars["index"], child.vars["acc"] = v, Num(float64(i)), acc
				acc, err = child.eval(argNodes[0])
				if err != nil {
					return null, err
				}
			}
			return acc, nil
		}
	}
	args, err := e.evalArgs(argNodes)
	if err != nil {
		return null, err
	}
	a0 := argN(args, 0)

	// Methods of all types.
	switch name {
	case "isTruthy":
		return Bool(recv.Truthy()), nil
	case "toString":
		return Str(recv.String()), nil
	case "isType":
		t := strings.ToLower(a0.String())
		k := recv.K
		if k == kCtx {
			k = KFile
		}
		return Bool(k.String() == t || (t == "bool" && k == KBool) || (t == "array" && k == KList)), nil
	case "isEmpty":
		return Bool(recv.isEmpty()), nil
	}
	if recv.K == KNull {
		return null, nil // a method of an empty value is empty, as in Obsidian
	}

	switch recv.K {
	case KString, KHTML:
		return e.stringMethod(recv.S, name, args)
	case KNumber:
		n := recv.N
		switch name {
		case "abs":
			return Num(math.Abs(n)), nil
		case "ceil":
			return Num(math.Ceil(n)), nil
		case "floor":
			return Num(math.Floor(n)), nil
		case "round":
			d, _ := toNumber(a0)
			p := math.Pow(10, math.Trunc(d))
			return Num(math.Floor(n*p+0.5) / p), nil
		case "toFixed":
			d, _ := toNumber(a0)
			if d < 0 || d > 100 {
				return null, errf("toFixed(): precision %v is not valid", d)
			}
			return Str(strconv.FormatFloat(n, 'f', int(d), 64)), nil
		}
	case KDate:
		switch name {
		case "date":
			t := recv.T
			return dateVal(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location()), false), nil
		case "time":
			return Str(recv.T.Format("15:04:05")), nil
		case "format":
			return Str(momentFormat(recv.T, a0.String())), nil
		case "relative":
			e.q.usedNow = true
			return Str(relative(recv.T, e.q.now)), nil
		}
	case KList:
		return e.listMethod(recv.L, name, args)
	case KObject:
		switch name {
		case "keys":
			out := []Value{}
			for _, k := range recv.O.Keys {
				out = append(out, Str(k))
			}
			return List(out), nil
		case "values":
			out := []Value{}
			for _, k := range recv.O.Keys {
				out = append(out, recv.O.M[k])
			}
			return List(out), nil
		}
	case KLink:
		switch name {
		case "asFile":
			return fileVal(recv.Link.File), nil
		case "linksTo":
			f := e.fileArg(a0)
			return Bool(f != nil && recv.Link.File == f), nil
		}
	case KFile, kCtx:
		return e.fileMethod(recv.F, name, args)
	case KRegexp:
		if name == "matches" {
			return Bool(recv.RE.MatchString(a0.String())), nil
		}
	}
	return null, errf("the %s type has no method %s()", recv.K, name)
}

// fileArg converts a file, a link, or a path to a published file.
func (e *env) fileArg(v Value) *File {
	switch v.K {
	case KFile, kCtx:
		return v.F
	case KLink:
		return v.Link.File
	case KNull:
		return nil
	}
	s := strings.TrimSpace(v.String())
	if m := wikiRE.FindStringSubmatch(s); m != nil {
		s = m[1]
	}
	return e.resolve(s)
}

func (e *env) fileMethod(f *File, name string, args []Value) (Value, error) {
	if f == nil {
		return null, nil
	}
	a0 := argN(args, 0)
	switch name {
	case "asLink":
		disp := ""
		if len(args) > 0 {
			disp = a0.String()
		}
		return Value{K: KLink, Link: &LinkVal{Target: f.Basename, Display: disp, File: f}}, nil
	case "hasLink":
		// BASE-10: compare resolved targets only.
		other := e.fileArg(a0)
		if other == nil {
			return Bool(false), nil
		}
		for _, l := range f.Links {
			if l.File == other {
				return Bool(true), nil
			}
		}
		for _, l := range f.Embeds {
			if l.File == other {
				return Bool(true), nil
			}
		}
		return Bool(false), nil
	case "hasProperty":
		_, ok := f.prop(a0.String())
		return Bool(ok), nil
	case "hasTag":
		for _, a := range args {
			if f.hasTag(a.String()) {
				return Bool(true), nil
			}
		}
		return Bool(false), nil
	case "inFolder":
		return Bool(f.inFolder(a0.String())), nil
	}
	return null, errf("the file type has no method %s()", name)
}

func (e *env) stringMethod(s, name string, args []Value) (Value, error) {
	a0 := argN(args, 0)
	all := func(any bool) Value {
		for _, a := range args {
			c := strings.Contains(s, a.String())
			if any && c {
				return Bool(true)
			}
			if !any && !c {
				return Bool(false)
			}
		}
		return Bool(!any)
	}
	switch name {
	case "contains":
		return Bool(strings.Contains(s, a0.String())), nil
	case "containsAll":
		return all(false), nil
	case "containsAny":
		return all(true), nil
	case "startsWith":
		return Bool(strings.HasPrefix(s, a0.String())), nil
	case "endsWith":
		return Bool(strings.HasSuffix(s, a0.String())), nil
	case "lower":
		return Str(strings.ToLower(s)), nil
	case "upper":
		return Str(strings.ToUpper(s)), nil
	case "title":
		return Str(titleCase(s)), nil
	case "trim":
		return Str(strings.TrimSpace(s)), nil
	case "reverse":
		r := []rune(s)
		for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
			r[i], r[j] = r[j], r[i]
		}
		return Str(string(r)), nil
	case "repeat":
		n, _ := toNumber(a0)
		if n < 0 || float64(len(s))*n > 1<<20 {
			return null, errf("repeat(): the count %v is not valid", n)
		}
		if err := e.stepN(int64(n)); err != nil {
			return null, err
		}
		return Str(strings.Repeat(s, int(n))), nil
	case "slice":
		r := []rune(s)
		i, j := sliceBounds(len(r), args)
		return Str(string(r[i:j])), nil
	case "replace":
		repl := argN(args, 1).String()
		if a0.K == KRegexp {
			if a0.Global {
				return Str(a0.RE.ReplaceAllString(s, jsReplacement(repl))), nil
			}
			loc := a0.RE.FindStringSubmatchIndex(s)
			if loc == nil {
				return Str(s), nil
			}
			var dst []byte
			dst = a0.RE.ExpandString(dst, jsReplacement(repl), s, loc)
			return Str(s[:loc[0]] + string(dst) + s[loc[1]:]), nil
		}
		return Str(strings.ReplaceAll(s, a0.String(), repl)), nil
	case "split":
		var parts []string
		limit := -1
		if len(args) > 1 {
			n, _ := toNumber(args[1])
			limit = int(n)
		}
		if a0.K == KRegexp {
			parts = a0.RE.Split(s, -1)
		} else {
			parts = strings.Split(s, a0.String())
		}
		if limit >= 0 && limit < len(parts) {
			parts = parts[:limit]
		}
		out := make([]Value, len(parts))
		for i, p := range parts {
			out[i] = Str(p)
		}
		return List(out), nil
	}
	return null, errf("the string type has no method %s()", name)
}

func (e *env) stepN(n int64) error {
	e.q.steps += n
	if e.q.steps > MaxSteps {
		return errLimit
	}
	return nil
}

// jsReplacement changes $1 and $& to the Go template syntax.
func jsReplacement(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '$' && i+1 < len(s) {
			n := s[i+1]
			switch {
			case n == '$':
				b.WriteString("$$")
				i++
				continue
			case n == '&':
				b.WriteString("${0}")
				i++
				continue
			case n >= '0' && n <= '9':
				j := i + 1
				for j < len(s) && s[j] >= '0' && s[j] <= '9' && j < i+3 {
					j++
				}
				b.WriteString("${" + s[i+1:j] + "}")
				i = j - 1
				continue
			}
		}
		if c == '$' {
			b.WriteString("$$")
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func titleCase(s string) string {
	r := []rune(s)
	start := true
	for i, c := range r {
		if unicode.IsSpace(c) {
			start = true
			continue
		}
		if start {
			r[i] = unicode.ToUpper(c)
		} else {
			r[i] = unicode.ToLower(c)
		}
		start = false
	}
	return string(r)
}

func sliceBounds(n int, args []Value) (int, int) {
	norm := func(v Value, def int) int {
		if v.K == KNull {
			return def
		}
		f, _ := toNumber(v)
		i := int(f)
		if i < 0 {
			i += n
		}
		if i < 0 {
			i = 0
		}
		if i > n {
			i = n
		}
		return i
	}
	i := norm(argN(args, 0), 0)
	j := norm(argN(args, 1), n)
	if j < i {
		j = i
	}
	return i, j
}

func (e *env) listMethod(l []Value, name string, args []Value) (Value, error) {
	a0 := argN(args, 0)
	has := func(v Value) bool {
		for _, x := range l {
			if equal(x, v) {
				return true
			}
		}
		return false
	}
	if err := e.stepN(int64(len(l))); err != nil {
		return null, err
	}
	switch name {
	case "contains":
		return Bool(has(a0)), nil
	case "containsAll":
		for _, a := range args {
			if !has(a) {
				return Bool(false), nil
			}
		}
		return Bool(true), nil
	case "containsAny":
		for _, a := range args {
			if has(a) {
				return Bool(true), nil
			}
		}
		return Bool(false), nil
	case "flat":
		var out []Value
		for _, x := range l {
			if x.K == KList {
				out = append(out, x.L...)
			} else {
				out = append(out, x)
			}
		}
		return List(out), nil
	case "join":
		parts := make([]string, len(l))
		for i, x := range l {
			parts[i] = x.String()
		}
		return Str(strings.Join(parts, a0.String())), nil
	case "reverse":
		out := make([]Value, len(l))
		for i, x := range l {
			out[len(l)-1-i] = x
		}
		return List(out), nil
	case "slice":
		i, j := sliceBounds(len(l), args)
		return List(append([]Value(nil), l[i:j]...)), nil
	case "sort":
		return List(sortValues(l)), nil
	case "unique":
		return List(uniqueValues(l)), nil
	}
	return null, errf("the list type has no method %s()", name)
}

// ---- dates and durations ----

var dateLayouts = []string{
	"2006-01-02T15:04:05.999999999Z07:00",
	"2006-01-02T15:04:05Z07:00",
	"2006-01-02T15:04Z07:00",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04:05",
	"2006-01-02T15:04",
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
	"2006-01-02",
	"2006-01",
	"2006",
}

func parseDate(s string) (Value, bool) { return parseDateIn(s, time.UTC) }

// parseDateIn parses a date. A date without a time zone uses loc (FM-3).
func parseDateIn(s string, loc *time.Location) (Value, bool) {
	s = strings.TrimSpace(s)
	for _, l := range dateLayouts {
		var t time.Time
		var err error
		if strings.Contains(l, "Z07") {
			t, err = time.Parse(l, s)
			if err == nil {
				t = t.In(loc)
			}
		} else {
			t, err = time.ParseInLocation(l, s, loc)
		}
		if err == nil {
			return dateVal(t, strings.Contains(l, "15")), true
		}
	}
	return null, false
}

var durRE = regexp.MustCompile(`(?i)([+-]?\s*\d+(?:\.\d+)?)\s*(years?|y|months?|M|weeks?|w|days?|d|hours?|h|minutes?|m|seconds?|s|milliseconds?|ms)\b`)

// parseDuration parses a duration text, for example "1 day" or "2w 3d".
func parseDuration(s string) (Duration, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Duration{}, false
	}
	ms := durRE.FindAllStringSubmatchIndex(s, -1)
	if ms == nil {
		return Duration{}, false
	}
	var d Duration
	rest := s
	for _, m := range ms {
		numText := strings.ReplaceAll(s[m[2]:m[3]], " ", "")
		unit := s[m[4]:m[5]]
		n, err := strconv.ParseFloat(numText, 64)
		if err != nil {
			return Duration{}, false
		}
		rest = strings.Replace(rest, s[m[0]:m[1]], "", 1)
		lu := strings.ToLower(unit)
		switch {
		case unit == "M" || strings.HasPrefix(lu, "month"):
			d.Months += int(n)
		case lu == "y" || strings.HasPrefix(lu, "year"):
			d.Months += int(n * 12)
		case lu == "w" || strings.HasPrefix(lu, "week"):
			d.Millis += n * 7 * 86400000
		case lu == "d" || strings.HasPrefix(lu, "day"):
			d.Millis += n * 86400000
		case lu == "h" || strings.HasPrefix(lu, "hour"):
			d.Millis += n * 3600000
		case lu == "ms" || strings.HasPrefix(lu, "milli"):
			d.Millis += n
		case lu == "m" || strings.HasPrefix(lu, "minute"):
			d.Millis += n * 60000
		case lu == "s" || strings.HasPrefix(lu, "second"):
			d.Millis += n * 1000
		}
	}
	if strings.Trim(rest, " ,") != "" {
		return Duration{}, false
	}
	return d, true
}

// momentFormat formats a date with the Moment.js tokens that Obsidian uses.
func momentFormat(t time.Time, f string) string {
	if f == "" {
		f = "YYYY-MM-DDTHH:mm:ssZ"
	}
	tokens := []string{"YYYY", "YY", "MMMM", "MMM", "MM", "M", "DDDD", "DDD", "DD", "Do", "D",
		"dddd", "ddd", "dd", "d", "HH", "H", "hh", "h", "mm", "m", "ss", "s", "SSS", "A", "a",
		"ZZ", "Z", "X", "x", "Q", "WW", "W", "E", "e"}
	var b strings.Builder
	for i := 0; i < len(f); {
		if f[i] == '[' {
			j := strings.IndexByte(f[i:], ']')
			if j > 0 {
				b.WriteString(f[i+1 : i+j])
				i += j + 1
				continue
			}
		}
		matched := ""
		for _, tok := range tokens {
			if strings.HasPrefix(f[i:], tok) {
				matched = tok
				break
			}
		}
		if matched == "" {
			b.WriteByte(f[i])
			i++
			continue
		}
		h12 := t.Hour() % 12
		if h12 == 0 {
			h12 = 12
		}
		_, week := t.ISOWeek()
		switch matched {
		case "YYYY":
			fmt.Fprintf(&b, "%04d", t.Year())
		case "YY":
			fmt.Fprintf(&b, "%02d", t.Year()%100)
		case "MMMM":
			b.WriteString(t.Month().String())
		case "MMM":
			b.WriteString(t.Month().String()[:3])
		case "MM":
			fmt.Fprintf(&b, "%02d", int(t.Month()))
		case "M":
			fmt.Fprintf(&b, "%d", int(t.Month()))
		case "DDDD":
			fmt.Fprintf(&b, "%03d", t.YearDay())
		case "DDD":
			fmt.Fprintf(&b, "%d", t.YearDay())
		case "DD":
			fmt.Fprintf(&b, "%02d", t.Day())
		case "Do":
			b.WriteString(ordinal(t.Day()))
		case "D":
			fmt.Fprintf(&b, "%d", t.Day())
		case "dddd":
			b.WriteString(t.Weekday().String())
		case "ddd":
			b.WriteString(t.Weekday().String()[:3])
		case "dd":
			b.WriteString(t.Weekday().String()[:2])
		case "d", "e":
			fmt.Fprintf(&b, "%d", int(t.Weekday()))
		case "E":
			wd := int(t.Weekday())
			if wd == 0 {
				wd = 7
			}
			fmt.Fprintf(&b, "%d", wd)
		case "HH":
			fmt.Fprintf(&b, "%02d", t.Hour())
		case "H":
			fmt.Fprintf(&b, "%d", t.Hour())
		case "hh":
			fmt.Fprintf(&b, "%02d", h12)
		case "h":
			fmt.Fprintf(&b, "%d", h12)
		case "mm":
			fmt.Fprintf(&b, "%02d", t.Minute())
		case "m":
			fmt.Fprintf(&b, "%d", t.Minute())
		case "ss":
			fmt.Fprintf(&b, "%02d", t.Second())
		case "s":
			fmt.Fprintf(&b, "%d", t.Second())
		case "SSS":
			fmt.Fprintf(&b, "%03d", t.Nanosecond()/1e6)
		case "A":
			b.WriteString(map[bool]string{true: "PM", false: "AM"}[t.Hour() >= 12])
		case "a":
			b.WriteString(map[bool]string{true: "pm", false: "am"}[t.Hour() >= 12])
		case "ZZ":
			b.WriteString(t.Format("-0700"))
		case "Z":
			b.WriteString(t.Format("-07:00"))
		case "X":
			fmt.Fprintf(&b, "%d", t.Unix())
		case "x":
			fmt.Fprintf(&b, "%d", t.UnixMilli())
		case "Q":
			fmt.Fprintf(&b, "%d", (int(t.Month())-1)/3+1)
		case "WW":
			fmt.Fprintf(&b, "%02d", week)
		case "W":
			fmt.Fprintf(&b, "%d", week)
		}
		i += len(matched)
	}
	return b.String()
}

func ordinal(n int) string {
	suf := "th"
	switch {
	case n%100 >= 11 && n%100 <= 13:
	case n%10 == 1:
		suf = "st"
	case n%10 == 2:
		suf = "nd"
	case n%10 == 3:
		suf = "rd"
	}
	return strconv.Itoa(n) + suf
}

// relative gives the text of date.relative(), with the thresholds of
// Moment.js fromNow().
func relative(t, now time.Time) string {
	d := now.Sub(t)
	future := d < 0
	if future {
		d = -d
	}
	s := d.Seconds()
	var text string
	switch {
	case s < 45:
		text = "a few seconds"
	case s < 90:
		text = "a minute"
	case s < 45*60:
		text = fmt.Sprintf("%d minutes", int(math.Round(s/60)))
	case s < 90*60:
		text = "an hour"
	case s < 22*3600:
		text = fmt.Sprintf("%d hours", int(math.Round(s/3600)))
	case s < 36*3600:
		text = "a day"
	case s < 26*86400:
		text = fmt.Sprintf("%d days", int(math.Round(s/86400)))
	case s < 45*86400:
		text = "a month"
	case s < 320*86400:
		text = fmt.Sprintf("%d months", int(math.Round(s/(30.4375*86400))))
	case s < 548*86400:
		text = "a year"
	default:
		text = fmt.Sprintf("%d years", int(math.Round(s/(365.25*86400))))
	}
	if future {
		return "in " + text
	}
	return text + " ago"
}
