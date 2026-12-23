package bases

import (
	"errors"
	"fmt"
	"html"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/loganrf/semiotics/internal/slug"
	"github.com/yuin/goldmark/util"
)

// Texts of the base output (BASE-24, BASE-27, BASE-29, BASE-35).
const (
	TextError       = "This base cannot be shown."
	TextUnsupported = "This view cannot be shown on the web."
	TextNoResults   = "No results."
)

// supportedLayouts are the layouts of BASE-26.
var supportedLayouts = map[string]bool{"table": true, "cards": true, "list": true, "kanban": true}

// Host gives the renderer access to the site. Each call that changes the
// output goes through it, so that an incremental build can record it.
type Host interface {
	// ImageSize returns the size of a published image attachment (EMB-3).
	ImageSize(key string) (w, h int, ok bool)
	// Reference records a published attachment that a cell uses (BASE-16).
	Reference(key string)
	// Warn writes a warning for the base source.
	Warn(line int, code, msg string)
}

// Request is one base output.
type Request struct {
	Base    *Base     // the parsed base, or nil if Problem is set
	Problem *Problem  // a parse problem (BASE-24)
	Data    *Dataset  // the query data
	This    *File     // BASE-18
	View    string    // a view name from #View, or "" for all views (BASE-34)
	Seq     int       // the number of the base in the page, from 1 (BASE-37)
	SrcURL  string    // URL of the base page, or "" (BASE-36)
	Now     time.Time // BASE-19
	Loc     *time.Location
	Seed    string // BASE-20
	RawHTML bool   // BASE-22
	MaxRows int    // bases.max_rows (BASE-29)
	Line    int    // line of the base source, for warnings
	Host    Host
}

// Result is a base output.
type Result struct {
	HTML []byte
	// UsedNow is true if the output depends on now() or today() (INC-12).
	UsedNow bool
}

// ErrorHTML is the output of a base that cannot be shown (BASE-24).
func ErrorHTML() []byte {
	return []byte(`<div class="base"><p class="base-error">` + TextError + "</p></div>\n")
}

type renderer struct {
	req    Request
	q      *query
	warned map[string]bool
	b      strings.Builder
}

// Render evaluates a base and renders its views (section 12.8).
func Render(req Request) Result {
	if req.Loc == nil {
		req.Loc = time.UTC
	}
	if req.MaxRows <= 0 {
		req.MaxRows = 1000
	}
	if req.Base == nil {
		msg := "the base cannot be shown"
		line := req.Line
		if req.Problem != nil {
			msg = req.Problem.Msg
			if req.Problem.Line > 0 {
				line = req.Problem.Line
			}
		}
		req.Host.Warn(line, "W-BASE", msg+" (BASE-24)")
		return Result{HTML: ErrorHTML()}
	}
	q := &query{ds: req.Data, this: req.This, formulas: req.Base.Formulas, now: req.Now, loc: req.Loc,
		seed: req.Seed, rawHTML: req.RawHTML, rowEnvs: map[*File]*env{}}
	r := &renderer{req: req, q: q, warned: map[string]bool{}}
	if err := r.render(); err != nil {
		req.Host.Warn(req.Line, "W-BASE", err.Error()+" (BASE-25)")
		return Result{HTML: ErrorHTML(), UsedNow: q.usedNow}
	}
	return Result{HTML: []byte(r.b.String()), UsedNow: q.usedNow}
}

func (r *renderer) warnOnce(key, code, msg string) {
	if r.warned[key] {
		return
	}
	r.warned[key] = true
	r.req.Host.Warn(r.req.Line, code, msg)
}

func esc(s string) string { return html.EscapeString(s) }

func escURL(u string) string { return string(util.EscapeHTML(util.URLEscape([]byte(u), false))) }

func (r *renderer) render() error {
	base := r.req.Base
	views := base.Views
	if r.req.View != "" {
		var found *View
		for _, v := range views {
			if strings.EqualFold(v.Name, r.req.View) {
				found = v
				break
			}
		}
		if found == nil {
			r.req.Host.Warn(r.req.Line, "W-LINK-FRAGMENT", fmt.Sprintf("the base has no view %q: semiotics shows the first view (BASE-34)", r.req.View))
			found = views[0]
		}
		views = []*View{found}
	}
	r.b.WriteString(`<div class="base"`)
	if r.req.SrcURL != "" {
		r.b.WriteString(` data-base-src="` + escURL(r.req.SrcURL) + `"`)
	}
	if len(views) > 1 {
		r.b.WriteString(` data-base-views="` + strconv.Itoa(len(views)) + `"`)
	}
	r.b.WriteString(">\n")
	used := map[string]int{}
	for _, v := range views {
		s := slug.HeadingID(v.Name)
		if s == "" {
			s = "view"
		}
		used[s]++
		if used[s] > 1 {
			s += "-" + strconv.Itoa(used[s])
		}
		id := "base-" + strconv.Itoa(r.req.Seq) + "-" + s
		if err := r.view(v, id); err != nil {
			return err
		}
	}
	r.b.WriteString("</div>\n")
	return nil
}

// column is one item of order.
type column struct {
	key   string // as written
	kind  string // file, formula, note
	name  string
	label string
}

func (r *renderer) columns(v *View) []column {
	keys := v.Order
	if len(keys) == 0 {
		keys = []string{"file.name"}
	}
	out := make([]column, 0, len(keys))
	for _, k := range keys {
		out = append(out, r.column(k))
	}
	return out
}

var fileLabels = map[string]string{
	"name": "file name", "basename": "file base name", "path": "file path", "folder": "folder",
	"ext": "file extension", "size": "file size", "ctime": "created time", "mtime": "modified time",
	"tags": "tags", "links": "links", "embeds": "embeds", "backlinks": "backlinks", "properties": "properties",
	"file": "file",
}

func (r *renderer) column(k string) column {
	c := column{key: k, kind: "note", name: k}
	if p, rest, ok := strings.Cut(k, "."); ok {
		switch p {
		case "file", "formula", "note":
			c.kind, c.name = p, rest
		}
	}
	disp := r.req.Base.Display
	full := c.kind + "." + c.name
	switch {
	case disp[full] != "":
		c.label = disp[full]
	case disp[k] != "":
		c.label = disp[k]
	case c.kind == "file":
		c.label = fileLabels[c.name]
		if c.label == "" {
			c.label = c.name
		}
	default:
		c.label = c.name
	}
	return c
}

// value returns the value of a column for a row.
func (r *renderer) value(row *File, c column) (Value, error) {
	e := r.q.envFor(row)
	switch c.kind {
	case "file":
		return e.fileField(row, c.name)
	case "formula":
		return e.formula(c.name)
	}
	return e.prop(row, c.name), nil
}

// cellValue returns the value of a column, or a formula error (BASE-23).
func (r *renderer) cellValue(row *File, c column) (Value, bool, error) {
	v, err := r.value(row, c)
	if err != nil {
		if errors.Is(err, errLimit) {
			return null, false, err
		}
		r.warnOnce("formula\x00"+c.key, "W-BASE", fmt.Sprintf("%s: %v (BASE-23)", c.key, err))
		return null, false, nil
	}
	return v, true, nil
}

// match evaluates a filter tree for a row (BASE-7).
func (r *renderer) match(f *Filter, row *File) (bool, error) {
	if f == nil {
		return true, nil
	}
	switch f.Op {
	case "expr":
		v, err := r.q.envFor(row).eval(f.Expr)
		if err != nil {
			if errors.Is(err, errLimit) {
				return false, err
			}
			r.warnOnce("filter\x00"+f.Src, "W-BASE", fmt.Sprintf("filter %q: %v", f.Src, err))
			return false, nil
		}
		return v.Truthy(), nil
	case "and":
		for _, s := range f.Sub {
			ok, err := r.match(s, row)
			if err != nil || !ok {
				return false, err
			}
		}
		return true, nil
	case "or":
		for _, s := range f.Sub {
			ok, err := r.match(s, row)
			if err != nil || ok {
				return ok, err
			}
		}
		return len(f.Sub) == 0, nil
	case "not":
		for _, s := range f.Sub {
			ok, err := r.match(s, row)
			if err != nil || ok {
				return false, err
			}
		}
		return true, nil
	}
	return false, nil
}

type group struct {
	key   string
	value Value
	rows  []*File
}

func groupKey(v Value) string {
	if v.isEmpty() {
		return "\x00none"
	}
	if v.K == KLink && v.Link.File != nil {
		return "file\x00" + v.Link.File.Path
	}
	return strings.ToLower(v.String())
}

func (r *renderer) view(v *View, id string) error {
	r.b.WriteString(`<section class="base-view" data-base-layout="` + esc(v.Type) + `" id="` + esc(id) + `">` + "\n")
	r.b.WriteString(`<h3 class="base-view-title">` + esc(v.Name) + "</h3>\n")
	defer r.b.WriteString("</section>\n")
	if !supportedLayouts[v.Type] {
		// BASE-27, BASE-43: no data of the rows in the output.
		r.warnOnce("layout\x00"+v.Type, "W-UNSUPPORTED", fmt.Sprintf("the %q layout of view %q cannot be shown on the web (BASE-27)", v.Type, v.Name))
		r.b.WriteString(`<p class="base-unsupported">` + TextUnsupported + "</p>\n")
		return nil
	}

	// Rows (BASE-6, BASE-7).
	var rows []*File
	for _, row := range r.req.Data.Rows {
		ok, err := r.match(r.req.Base.Filters, row)
		if err != nil {
			return err
		}
		if ok {
			ok, err = r.match(v.Filters, row)
			if err != nil {
				return err
			}
		}
		if ok {
			rows = append(rows, row)
		}
	}

	// Sort (BASE-28).
	type sortCol struct {
		c    column
		desc bool
	}
	var keys []sortCol
	for _, s := range v.Sort {
		keys = append(keys, sortCol{r.column(s.Property), s.Desc})
	}
	vals := map[*File][]Value{}
	for _, row := range rows {
		vs := make([]Value, len(keys))
		for i, k := range keys {
			x, _, err := r.cellValue(row, k.c)
			if err != nil {
				return err
			}
			vs[i] = x
		}
		vals[row] = vs
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		for k, sk := range keys {
			c := sortCompare(vals[a][k], vals[b][k])
			if c != 0 && sk.desc && !vals[a][k].isEmpty() && !vals[b][k].isEmpty() {
				c = -c
			}
			if c != 0 {
				return c < 0
			}
		}
		if len(keys) == 0 {
			if c := naturalCompare(a.Name, b.Name); c != 0 {
				return c < 0
			}
		}
		return a.Path < b.Path
	})

	cols := r.columns(v)
	// Summaries use the rows before the limit (BASE-33).
	var summaries []string
	if v.Type == "table" && len(v.Summaries) > 0 {
		summaries = make([]string, len(cols))
		for i, c := range cols {
			name, ok := v.Summaries[c.key]
			if !ok {
				name, ok = v.Summaries[c.kind+"."+c.name]
			}
			if !ok {
				continue
			}
			s, err := r.summary(name, c, rows)
			if err != nil {
				return err
			}
			summaries[i] = s
		}
	}

	// Limit (BASE-29).
	limit := v.Limit
	if limit <= 0 || limit > r.req.MaxRows {
		limit = r.req.MaxRows
	}
	more := 0
	if len(rows) > limit {
		more = len(rows) - limit
		rows = rows[:limit]
	}

	// Groups (BASE-32).
	var groups []*group
	grouped := v.GroupBy != ""
	if grouped {
		gc := r.column(v.GroupBy)
		byKey := map[string]*group{}
		for _, row := range rows {
			x, _, err := r.cellValue(row, gc)
			if err != nil {
				return err
			}
			k := groupKey(x)
			g := byKey[k]
			if g == nil {
				g = &group{key: k, value: x}
				byKey[k] = g
				groups = append(groups, g)
			}
			g.rows = append(g.rows, row)
		}
		if v.HasGroupOrder {
			var ordered []*group
			for _, o := range v.GroupOrder {
				k := "\x00none"
				if o != nil {
					k = groupKey(r.q.envFor(nil).fromYAML(nil, o))
				}
				if g := byKey[k]; g != nil {
					ordered = append(ordered, g)
					delete(byKey, k)
				} else if v.Type == "kanban" {
					val := null
					if o != nil {
						val = r.q.envFor(nil).fromYAML(nil, o)
					}
					ordered = append(ordered, &group{key: k, value: val})
				}
			}
			groups = ordered
		} else {
			sort.SliceStable(groups, func(i, j int) bool {
				c := sortCompare(groups[i].value, groups[j].value)
				if v.GroupDesc && !groups[i].value.isEmpty() && !groups[j].value.isEmpty() {
					c = -c
				}
				return c < 0
			})
		}
	} else {
		groups = []*group{{rows: rows}}
	}

	total := 0
	for _, g := range groups {
		total += len(g.rows)
	}
	if total == 0 && v.Type != "kanban" {
		r.b.WriteString(`<p class="base-empty">` + TextNoResults + "</p>\n")
		return nil
	}
	var err error
	switch v.Type {
	case "table":
		err = r.table(cols, groups, grouped, summaries)
	case "cards":
		err = r.cards(v, cols, groups, grouped)
	case "list":
		err = r.list(v, cols, groups, grouped)
	case "kanban":
		err = r.kanban(v, cols, groups, grouped)
	}
	if err != nil {
		return err
	}
	if more > 0 {
		word := "results are"
		if more == 1 {
			word = "result is"
		}
		r.b.WriteString(fmt.Sprintf(`<p class="base-more">%d more %s not shown.</p>`+"\n", more, word))
	}
	return nil
}

func groupTitle(g *group) string {
	if g.value.isEmpty() {
		return "None"
	}
	return g.value.String()
}

func (r *renderer) cell(row *File, c column, first bool) (string, error) {
	v, ok, err := r.cellValue(row, c)
	if err != nil {
		return "", err
	}
	if !ok {
		return `<span class="base-error">Error</span>`, nil
	}
	if c.kind == "file" && (c.name == "name" || c.name == "basename") {
		// BASE-31: the name is a link to the note.
		text := row.Basename
		if c.name == "name" && !row.IsNote {
			text = row.Name
		}
		if row.URL != "" {
			return `<a href="` + escURL(row.URL) + `" class="internal-link">` + esc(text) + `</a>`, nil
		}
		return esc(text), nil
	}
	return r.html(v), nil
}

func (r *renderer) table(cols []column, groups []*group, grouped bool, summaries []string) error {
	r.b.WriteString(`<div class="table-wrap"><table class="base-table">` + "\n<thead><tr>")
	for _, c := range cols {
		r.b.WriteString(`<th scope="col">` + esc(c.label) + "</th>")
	}
	r.b.WriteString("</tr></thead>\n")
	for _, g := range groups {
		r.b.WriteString("<tbody>\n")
		if grouped {
			r.b.WriteString(`<tr class="base-group"><th scope="rowgroup" colspan="` + strconv.Itoa(len(cols)) + `">` +
				esc(groupTitle(g)) + ` <span class="base-group-count">` + strconv.Itoa(len(g.rows)) + "</span></th></tr>\n")
		}
		for _, row := range g.rows {
			r.b.WriteString("<tr>")
			for i, c := range cols {
				s, err := r.cell(row, c, i == 0)
				if err != nil {
					return err
				}
				r.b.WriteString("<td>" + s + "</td>")
			}
			r.b.WriteString("</tr>\n")
		}
		r.b.WriteString("</tbody>\n")
	}
	if summaries != nil {
		r.b.WriteString(`<tfoot><tr>`)
		for _, s := range summaries {
			r.b.WriteString("<td>" + s + "</td>")
		}
		r.b.WriteString("</tr></tfoot>\n")
	}
	r.b.WriteString("</table></div>\n")
	return nil
}

func (r *renderer) groupStart(g *group, grouped bool) {
	if grouped {
		r.b.WriteString(`<section class="base-group"><h4 class="base-group-title">` + esc(groupTitle(g)) +
			` <span class="base-group-count">` + strconv.Itoa(len(g.rows)) + "</span></h4>\n")
	}
}

func (r *renderer) groupEnd(grouped bool) {
	if grouped {
		r.b.WriteString("</section>\n")
	}
}

// card writes one card: the image, the first property as the title, and
// the other properties.
func (r *renderer) card(v *View, cols []column, row *File) error {
	r.b.WriteString(`<li class="base-card">`)
	if v.Image != "" {
		x, ok, err := r.cellValue(row, r.column(v.Image))
		if err != nil {
			return err
		}
		if ok {
			if img := r.imageHTML(x); img != "" {
				r.b.WriteString(`<div class="base-card-image">` + img + `</div>`)
			}
		}
	}
	for i, c := range cols {
		s, err := r.cell(row, c, i == 0)
		if err != nil {
			return err
		}
		if i == 0 {
			r.b.WriteString(`<div class="base-card-title">` + s + `</div>`)
			if len(cols) > 1 {
				r.b.WriteString(`<dl class="base-card-props">`)
			}
			continue
		}
		r.b.WriteString(`<div><dt>` + esc(c.label) + `</dt><dd>` + s + `</dd></div>`)
	}
	if len(cols) > 1 {
		r.b.WriteString(`</dl>`)
	}
	r.b.WriteString("</li>\n")
	return nil
}

func (r *renderer) cards(v *View, cols []column, groups []*group, grouped bool) error {
	for _, g := range groups {
		r.groupStart(g, grouped)
		r.b.WriteString(`<ul class="base-cards">` + "\n")
		for _, row := range g.rows {
			if err := r.card(v, cols, row); err != nil {
				return err
			}
		}
		r.b.WriteString("</ul>\n")
		r.groupEnd(grouped)
	}
	return nil
}

func (r *renderer) list(v *View, cols []column, groups []*group, grouped bool) error {
	tag := "ul"
	if m, ok := v.Options["markers"].(string); ok && strings.HasPrefix(strings.ToLower(m), "number") {
		tag = "ol"
	}
	for _, g := range groups {
		r.groupStart(g, grouped)
		r.b.WriteString("<" + tag + ` class="base-list">` + "\n")
		for _, row := range g.rows {
			r.b.WriteString("<li>")
			for i, c := range cols {
				s, err := r.cell(row, c, i == 0)
				if err != nil {
					return err
				}
				if i == 0 {
					r.b.WriteString(s)
					continue
				}
				if s != "" {
					r.b.WriteString(` <span class="base-list-prop">` + s + `</span>`)
				}
			}
			r.b.WriteString("</li>\n")
		}
		r.b.WriteString("</" + tag + ">\n")
		r.groupEnd(grouped)
	}
	return nil
}

func (r *renderer) kanban(v *View, cols []column, groups []*group, grouped bool) error {
	r.b.WriteString(`<div class="base-kanban">` + "\n")
	for _, g := range groups {
		r.b.WriteString(`<section class="base-kanban-column">`)
		if grouped {
			r.b.WriteString(`<h4 class="base-group-title">` + esc(groupTitle(g)) +
				` <span class="base-group-count">` + strconv.Itoa(len(g.rows)) + "</span></h4>")
		}
		r.b.WriteString("\n" + `<ul class="base-cards">` + "\n")
		for _, row := range g.rows {
			if err := r.card(v, cols, row); err != nil {
				return err
			}
		}
		r.b.WriteString("</ul></section>\n")
	}
	r.b.WriteString("</div>\n")
	return nil
}

// html writes a cell value (BASE-30).
func (r *renderer) html(v Value) string {
	switch v.K {
	case KNull:
		return ""
	case KBool:
		label, checked := "false", ""
		if v.B {
			label, checked = "true", " checked"
		}
		return `<input type="checkbox" disabled` + checked + ` aria-label="` + label + `">`
	case KNumber:
		return esc(formatNumber(v.N))
	case KDate:
		dt := v.T.Format("2006-01-02")
		if v.HasTime {
			dt = v.T.Format(time.RFC3339)
		}
		return `<time datetime="` + dt + `">` + esc(formatDate(v)) + `</time>`
	case KList:
		parts := make([]string, 0, len(v.L))
		for _, x := range v.L {
			if s := r.html(x); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ", ")
	case KLink:
		return r.linkHTML(v.Link)
	case KFile, kCtx:
		if v.F == nil {
			return ""
		}
		return r.linkHTML(&LinkVal{Target: v.F.Basename, File: v.F})
	case KImage:
		return r.imageHTML(v)
	case KHTML:
		return v.S // BASE-22: only with markdown.raw_html: true
	case KIcon:
		return `<span class="base-icon" data-icon="` + esc(v.S) + `">` + esc(v.S) + `</span>`
	}
	return esc(v.String())
}

func (r *renderer) linkHTML(l *LinkVal) string {
	text := l.Display
	if text == "" {
		text = l.Target
		if l.File != nil && strings.EqualFold(text, l.File.Rel) {
			text = l.File.Basename
		}
	}
	switch {
	case l.File != nil && l.File.URL != "":
		if !l.File.IsNote && !l.File.IsBase {
			r.req.Host.Reference(l.File.Path)
		}
		return `<a href="` + escURL(l.File.URL) + `" class="internal-link">` + esc(text) + `</a>`
	case l.URL != "" && safeURL(l.URL):
		return `<a href="` + escURL(l.URL) + `" class="external-link" rel="noopener">` + esc(text) + `</a>`
	}
	// LINK-6: the same output for a file that does not exist and a file
	// that is not published.
	return `<span class="internal-link is-unresolved">` + esc(text) + `</span>`
}

func safeURL(u string) bool {
	l := strings.ToLower(strings.TrimSpace(u))
	return strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://")
}

// imageHTML writes an image (BASE-30). A link or a file is an image only
// if it is an image attachment.
func (r *renderer) imageHTML(v Value) string {
	var f *File
	src := ""
	switch v.K {
	case KImage:
		f = v.F
		src = v.S
	case KLink:
		f = v.Link.File
		src = v.Link.URL
	case KFile:
		f = v.F
	case KString:
		s := strings.TrimSpace(v.S)
		if safeURL(s) {
			src = s
		} else if s != "" {
			f = r.q.envFor(nil).resolve(s)
		}
	default:
		return ""
	}
	if f != nil {
		if f.IsNote || f.IsBase || f.URL == "" || !isImage(f.Ext) {
			return ""
		}
		r.req.Host.Reference(f.Path)
		attrs := ""
		if w, h, ok := r.req.Host.ImageSize(f.Path); ok {
			attrs = fmt.Sprintf(` width="%d" height="%d"`, w, h)
		}
		return `<img src="` + escURL(f.URL) + `" alt=""` + attrs + ` loading="lazy" decoding="async">`
	}
	if src != "" && safeURL(src) {
		return `<img src="` + escURL(src) + `" alt="" loading="lazy" decoding="async">`
	}
	return ""
}

func isImage(ext string) bool {
	switch ext {
	case "png", "jpg", "jpeg", "gif", "webp", "avif", "svg", "bmp":
		return true
	}
	return false
}

// summary calculates one summary of a column (BASE-33).
func (r *renderer) summary(name string, c column, rows []*File) (string, error) {
	var vals []Value
	for _, row := range rows {
		v, ok, err := r.cellValue(row, c)
		if err != nil {
			return "", err
		}
		if ok {
			vals = append(vals, v)
		}
	}
	if expr, ok := r.req.Base.Summaries[name]; ok {
		e := (&env{q: r.q, formulas: map[string]Value{}, busy: map[string]bool{}}).with(map[string]Value{"values": List(vals)})
		v, err := e.eval(expr)
		if err != nil {
			if errors.Is(err, errLimit) {
				return "", err
			}
			r.warnOnce("summary\x00"+name, "W-BASE", fmt.Sprintf("summary %q: %v (BASE-23)", name, err))
			return `<span class="base-error">Error</span>`, nil
		}
		return summaryHTML(name, r.html(v)), nil
	}
	v, ok := defaultSummary(name, vals)
	if !ok {
		r.warnOnce("summary\x00"+name, "W-BASE", fmt.Sprintf("the summary %q does not exist (BASE-23)", name))
		return `<span class="base-error">Error</span>`, nil
	}
	return summaryHTML(name, r.html(v)), nil
}

func summaryHTML(name, value string) string {
	return `<span class="base-summary-label">` + esc(name) + `</span> <span class="base-summary-value">` + value + `</span>`
}

func round(n float64, digits int) float64 {
	p := math.Pow(10, float64(digits))
	return math.Round(n*p) / p
}

// defaultSummary calculates a default summary of Obsidian.
func defaultSummary(name string, vals []Value) (Value, bool) {
	var nums []float64
	var dates []time.Time
	for _, v := range vals {
		switch v.K {
		case KNumber:
			if !math.IsNaN(v.N) {
				nums = append(nums, v.N)
			}
		case KDate:
			dates = append(dates, v.T)
		}
	}
	sort.Float64s(nums)
	sort.Slice(dates, func(i, j int) bool { return dates[i].Before(dates[j]) })
	sum := 0.0
	for _, n := range nums {
		sum += n
	}
	numOr := func(f func() float64) Value {
		if len(nums) == 0 {
			return null
		}
		return Num(f())
	}
	switch name {
	case "Average":
		return numOr(func() float64 { return round(sum/float64(len(nums)), 3) }), true
	case "Sum":
		return numOr(func() float64 { return sum }), true
	case "Min":
		return numOr(func() float64 { return nums[0] }), true
	case "Max":
		return numOr(func() float64 { return nums[len(nums)-1] }), true
	case "Median":
		return numOr(func() float64 {
			m := len(nums) / 2
			if len(nums)%2 == 0 {
				return (nums[m-1] + nums[m]) / 2
			}
			return nums[m]
		}), true
	case "Stddev":
		return numOr(func() float64 {
			mean := sum / float64(len(nums))
			ss := 0.0
			for _, n := range nums {
				ss += (n - mean) * (n - mean)
			}
			return round(math.Sqrt(ss/float64(len(nums))), 3)
		}), true
	case "Range":
		if len(dates) > 0 && len(nums) == 0 {
			return Value{K: KDuration, D: Duration{Millis: float64(dates[len(dates)-1].Sub(dates[0]).Milliseconds())}}, true
		}
		return numOr(func() float64 { return nums[len(nums)-1] - nums[0] }), true
	case "Earliest", "Latest":
		if len(dates) == 0 {
			return null, true
		}
		t := dates[0]
		if name == "Latest" {
			t = dates[len(dates)-1]
		}
		return dateVal(t, true), true
	case "Checked", "Unchecked":
		n := 0
		for _, v := range vals {
			if v.K == KBool && v.B == (name == "Checked") {
				n++
			}
		}
		return Num(float64(n)), true
	case "Empty", "Filled":
		n := 0
		for _, v := range vals {
			if v.isEmpty() == (name == "Empty") {
				n++
			}
		}
		return Num(float64(n)), true
	case "Unique":
		var filled []Value
		for _, v := range vals {
			if !v.isEmpty() {
				filled = append(filled, v)
			}
		}
		return Num(float64(len(uniqueValues(filled)))), true
	}
	return null, false
}
