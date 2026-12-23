package build

import (
	"html/template"
	"net/url"
	"sort"
	"strings"
	"unicode"

	"github.com/loganrf/semiotics/internal/markdown"
	"github.com/loganrf/semiotics/internal/model"
	"github.com/loganrf/semiotics/internal/theme"
)

func (b *builder) baseURL() string { return b.in.Env.BaseURL() }

// abs returns the absolute, percent-encoded URL of a path (URL-2).
func (b *builder) abs(p string) string {
	if strings.Contains(p, "://") {
		return p
	}
	return b.baseURL() + escapePath(p)
}

func escapePath(p string) string {
	frag := ""
	if i := strings.IndexByte(p, '#'); i >= 0 {
		p, frag = p[:i], p[i:]
	}
	return (&url.URL{Path: p}).EscapedPath() + frag
}

func (b *builder) siteTitle() string {
	if b.cfg.Title != "" {
		return b.cfg.Title
	}
	return b.in.Env.Domain
}

// imageTarget returns the attachment path of an image property, or "" for
// a URL.
func imageTarget(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || strings.Contains(p, "://") {
		return ""
	}
	p = strings.TrimPrefix(p, "!")
	return strings.TrimSuffix(strings.TrimPrefix(p, "[["), "]]")
}

// imageURL resolves an image property: a URL, or an attachment path.
func (b *builder) imageURL(from, p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if strings.Contains(p, "://") {
		return p
	}
	p = imageTarget(p)
	var r markdown.Resolution
	if from == "" {
		if e := b.idx.byKey[p]; e != nil && !e.note {
			b.mu.Lock()
			b.referenced[e.key] = true
			b.mu.Unlock()
			return b.abs(e.url)
		}
		return ""
	}
	r = b.Resolve(from, markdown.LinkImage, p)
	if !r.OK || r.IsNote {
		b.warn(Diagnostic{Code: "W-PROPERTY", Path: from, Message: "image " + p + " does not exist"})
		return ""
	}
	return b.abs(r.URL)
}

func (b *builder) notePage(ns *noteState) *model.Page {
	n := ns.n
	d := ns.doc
	toc := make([]model.Heading, 0, len(d.Headings))
	for _, h := range d.Headings {
		toc = append(toc, model.Heading{Level: h.Level, Text: h.Text, ID: h.ID})
	}
	show := b.cfg.Features["toc"]
	if n.Props.TOC != nil {
		show = *n.Props.TOC
	}
	summary := n.Props.Description
	if summary == "" {
		summary = d.Summary
	}
	minutes := 0
	if d.WordCount > 0 {
		minutes = (d.WordCount + 199) / 200
	}
	img := b.imageURL(n.Path, n.Props.Image)
	if img == "" && b.cfg.Image != "" {
		img = b.imageURL("", b.cfg.Image)
	}
	kind := "note"
	if ns.home {
		kind = "home"
	} else if ns.folderNote != nil {
		kind = "folder"
	}
	params := n.FM
	if params == nil {
		params = map[string]any{}
	}
	return &model.Page{
		Kind:           kind,
		Title:          n.Props.Title,
		URL:            ns.url,
		Permalink:      b.abs(ns.url),
		Description:    n.Props.Description,
		Summary:        theme.Truncate(summary, 300),
		Content:        template.HTML(ns.html),
		TOC:            toc,
		ShowTOC:        show,
		Created:        ns.created,
		Updated:        ns.updated,
		SourcePath:     n.Path,
		CSSClasses:     n.Props.CSSClasses,
		Image:          img,
		NoIndex:        n.Props.NoIndex || !b.cfg.Indexing,
		HasMath:        d.HasMath && b.cfg.Features["math"],
		HasMermaid:     d.HasMermaid && b.cfg.Features["mermaid"],
		HasBases:       hasBases(ns.html),
		WordCount:      d.WordCount,
		ReadingMinutes: minutes,
		Params:         params,
	}
}

// makeSite makes the template data for all pages.
func (b *builder) makeSite() *model.Site {
	site := &model.Site{
		Title:       b.siteTitle(),
		Description: b.cfg.Description,
		Language:    b.cfg.Language,
		Author:      b.cfg.Author,
		BaseURL:     b.baseURL(),
		Features:    b.cfg.Features,
		TagsURL:     b.tagsPrefix(),
		Build:       b.buildInfo(),
		Timezone:    b.cfg.Timezone,
		Params:      map[string]any{},
	}
	if b.cfg.Features["search"] {
		site.SearchURL = "/_semiotics/search.json"
	}
	if b.cfg.Features["feed"] {
		site.FeedURL = "/feed.xml"
	}
	if b.cfg.Features["graph"] {
		site.GraphURL = b.graphPrefix()
		site.GraphDataURL = "/_semiotics/graph.json"
		site.GraphDepth = b.cfg.GraphDepth
	}

	for _, ns := range b.order {
		ns.page = b.notePage(ns)
	}

	// Folders.
	var mkFolder func(f *folderState, parent *model.Folder) *model.Folder
	mkFolder = func(f *folderState, parent *model.Folder) *model.Folder {
		mf := &model.Folder{URL: f.url, Path: f.rel, Parent: parent}
		if f.rel == "" {
			mf.Title = site.Title
		} else {
			mf.Title = lastSegment(f.rel)
		}
		if f.note != nil {
			mf.Index = f.note.page
			if f.rel != "" {
				mf.Title = f.note.page.Title
			}
		}
		f.model = mf
		sortNotes(f.notes)
		for _, ns := range f.notes {
			ns.page.Folder = mf
			mf.Notes = append(mf.Notes, ns.page)
		}
		sortFolders(f.folders)
		for _, c := range f.folders {
			mf.Folders = append(mf.Folders, mkFolder(c, mf))
		}
		return mf
	}
	site.Root = mkFolder(b.root, nil)

	// Folder pages and the home page.
	for rel, f := range b.folders {
		var p *model.Page
		if f.note != nil {
			p = f.note.page
		} else {
			p = &model.Page{Kind: "folder", Title: f.model.Title, URL: f.url, Permalink: b.abs(f.url),
				Params: map[string]any{}, NoIndex: !b.cfg.Indexing}
			if rel == "" {
				p.Kind = "home"
			}
		}
		p.Folder = f.model
		if rel == "" {
			p.Kind = "home"
			p.URL = "/"
			p.Permalink = b.abs("/")
		} else {
			p.Kind = "folder"
		}
		f.page = p
	}
	if b.home != nil {
		b.home.page.Folder = site.Root
	}
	site.Home = b.root.page

	// Breadcrumbs.
	crumbsTo := func(f *folderState) []model.Link { return b.crumbs(f, site) }
	for _, ns := range b.order {
		if ns.home || ns.folderNote != nil {
			continue
		}
		ns.page.Breadcrumbs = append(crumbsTo(ns.folder), model.Link{Title: ns.page.Title, URL: ns.page.URL})
	}
	for rel, f := range b.folders {
		if rel == "" {
			f.page.Breadcrumbs = []model.Link{{Title: f.page.Title, URL: "/"}}
			continue
		}
		f.page.Breadcrumbs = crumbsTo(f)
	}

	b.basePages(site)
	b.backlinks()
	site.Tags = b.tags(site)

	// Recent notes (newest update first).
	var recent []*model.Page
	for _, ns := range b.order {
		if !ns.updated.IsZero() {
			recent = append(recent, ns.page)
		}
	}
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].Updated.After(recent[j].Updated) })
	if len(recent) > 10 {
		recent = recent[:10]
	}
	site.Recent = recent
	return site
}

// crumbs returns the breadcrumbs from the home page to a folder (PAGE-3).
func (b *builder) crumbs(f *folderState, site *model.Site) []model.Link {
	var chain []*folderState
	for x := f; x != nil && x.rel != ""; x = x.parent {
		chain = append([]*folderState{x}, chain...)
	}
	out := []model.Link{{Title: site.Home.Title, URL: "/"}}
	for _, x := range chain {
		out = append(out, model.Link{Title: x.model.Title, URL: x.url})
	}
	return out
}

// backlinks applies PAGE-1. It also makes the outlinks and the graph edges
// (GRAPH-1, GRAPH-2).
func (b *builder) backlinks() {
	seen := map[[2]*noteState]bool{}
	id := map[*noteState]int{}
	for i, ns := range b.order {
		id[ns] = i
	}
	for _, src := range b.order {
		for _, l := range src.doc.Links {
			kind := l.Kind
			e, _ := b.idx.resolve(src.n.Path, kind, l.Target)
			if e == nil || !e.note || !e.published || e.key == src.n.Path {
				continue
			}
			dst := b.notes[e.key]
			if dst == nil || seen[[2]*noteState{src, dst}] {
				continue
			}
			seen[[2]*noteState{src, dst}] = true
			dst.page.Backlinks = append(dst.page.Backlinks, src.page)
			src.page.Outlinks = append(src.page.Outlinks, dst.page)
			b.edges = append(b.edges, [2]int{id[src], id[dst]})
		}
	}
	for _, ns := range b.order {
		for _, l := range [][]*model.Page{ns.page.Backlinks, ns.page.Outlinks} {
			sort.SliceStable(l, func(i, j int) bool { return naturalLess(l[i].Title, l[j].Title) })
		}
	}
}

// tags makes the tag tree (TAG-1, TAG-2, TAG-4).
func (b *builder) tags(site *model.Site) []*model.Tag {
	type tagState struct {
		tag       *model.Tag
		spellings map[string]int
		pages     map[*model.Page]bool
	}
	all := map[string]*tagState{}
	get := func(key string) *tagState {
		if t, ok := all[key]; ok {
			return t
		}
		t := &tagState{tag: &model.Tag{Name: key, URL: b.tagURL(key)}, spellings: map[string]int{}, pages: map[*model.Page]bool{}}
		all[key] = t
		return t
	}
	for _, ns := range b.order {
		var spellings []string
		spellings = append(spellings, ns.n.Props.Tags...)
		spellings = append(spellings, ns.doc.Tags...)
		own := map[string]bool{}
		for _, s := range spellings {
			s = strings.Trim(strings.TrimPrefix(strings.TrimSpace(s), "#"), "/")
			if s == "" {
				continue
			}
			key := strings.ToLower(s)
			segs := strings.Split(s, "/")
			for i := range segs {
				prefix := strings.Join(segs[:i+1], "/")
				t := get(strings.ToLower(prefix))
				t.spellings[prefix]++
				t.pages[ns.page] = true
			}
			if !own[key] {
				own[key] = true
				ns.page.Tags = append(ns.page.Tags, get(key).tag)
			}
		}
	}
	var keys []string
	for k := range all {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []*model.Tag
	for _, k := range keys {
		t := all[k]
		best, bestN := "", -1
		var sp []string
		for s := range t.spellings {
			sp = append(sp, s)
		}
		sort.Strings(sp)
		for _, s := range sp {
			if t.spellings[s] > bestN {
				best, bestN = s, t.spellings[s]
			}
		}
		t.tag.Title = best
		for p := range t.pages {
			t.tag.Pages = append(t.tag.Pages, p)
		}
		pages := t.tag.Pages
		sort.SliceStable(pages, func(i, j int) bool {
			if !pages[i].Updated.Equal(pages[j].Updated) {
				return pages[i].Updated.After(pages[j].Updated)
			}
			return naturalLess(pages[i].Title, pages[j].Title)
		})
		t.tag.Count = len(pages)
		if i := strings.LastIndexByte(k, '/'); i >= 0 {
			parent := all[k[:i]]
			t.tag.Parent = parent.tag
			parent.tag.Children = append(parent.tag.Children, t.tag)
		}
		out = append(out, t.tag)
	}
	return out
}

func sortNotes(ns []*noteState) {
	sort.SliceStable(ns, func(i, j int) bool {
		return orderLess(ns[i].n.Props.Order, ns[j].n.Props.Order, ns[i].n.Props.Title, ns[j].n.Props.Title)
	})
}

func sortFolders(fs []*folderState) {
	title := func(f *folderState) (string, *float64) {
		if f.note != nil {
			return f.note.n.Props.Title, f.note.n.Props.Order
		}
		return lastSegment(f.rel), nil
	}
	sort.SliceStable(fs, func(i, j int) bool {
		ti, oi := title(fs[i])
		tj, oj := title(fs[j])
		return orderLess(oi, oj, ti, tj)
	})
}

// orderLess applies FOLD-3: order first, then the title in natural order.
func orderLess(oa, ob *float64, ta, tb string) bool {
	switch {
	case oa != nil && ob != nil && *oa != *ob:
		return *oa < *ob
	case oa != nil && ob == nil:
		return true
	case oa == nil && ob != nil:
		return false
	}
	return naturalLess(ta, tb)
}

// naturalLess compares text without case, with digit runs as numbers.
func naturalLess(a, b string) bool {
	ar, br := []rune(strings.ToLower(a)), []rune(strings.ToLower(b))
	i, j := 0, 0
	for i < len(ar) && j < len(br) {
		if unicode.IsDigit(ar[i]) && unicode.IsDigit(br[j]) {
			si, sj := i, j
			for i < len(ar) && unicode.IsDigit(ar[i]) {
				i++
			}
			for j < len(br) && unicode.IsDigit(br[j]) {
				j++
			}
			na := strings.TrimLeft(string(ar[si:i]), "0")
			nb := strings.TrimLeft(string(br[sj:j]), "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			continue
		}
		if ar[i] != br[j] {
			return ar[i] < br[j]
		}
		i++
		j++
	}
	if len(ar)-i != len(br)-j {
		return len(ar)-i < len(br)-j
	}
	return a < b
}
