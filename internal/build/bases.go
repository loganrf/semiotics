package build

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"os"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/loganrf/semiotics/internal/bases"
	"github.com/loganrf/semiotics/internal/content"
	"github.com/loganrf/semiotics/internal/markdown"
	"github.com/loganrf/semiotics/internal/model"
)

// MaxBasesPerPage is the limit of base outputs in one page (section 14.6).
const MaxBasesPerPage = 20

// baseState is one available base file (BASE-3).
type baseState struct {
	f          *content.File
	url        string // base page URL, or "" (BASE-4)
	referenced bool
	folder     *folderState
	html       []byte
	page       *model.Page

	once    sync.Once
	parsed  *bases.Base
	problem *bases.Problem
	hash    string
}

func (st *baseState) load() {
	st.once.Do(func() {
		data, err := os.ReadFile(st.f.Abs)
		if err != nil {
			st.problem = &bases.Problem{Msg: "cannot read the base file"}
			return
		}
		sum := sha256.Sum256(data)
		st.hash = hex.EncodeToString(sum[:])
		st.parsed, st.problem = bases.ParseBase(data, 0)
	})
}

func (b *builder) basesOn() bool { return b.cfg.Features["bases"] }

// findBases makes the base states. With bases.pages: referenced, it finds
// the base files that a published note links to or embeds (BASE-4). It
// runs before assignURLs, so it uses an index without URLs.
func (b *builder) findBases() {
	b.bases = map[string]*baseState{}
	if !b.basesOn() {
		return
	}
	for _, f := range b.vault.Bases {
		st := &baseState{f: f}
		b.bases[f.Path] = st
		b.baseOrder = append(b.baseOrder, st)
	}
	if b.cfg.BasesPages == "none" || len(b.baseOrder) == 0 {
		return
	}
	b.makeIndex()
	for _, ns := range b.order {
		for _, l := range ns.doc.Links {
			e, _ := b.idx.resolve(ns.n.Path, l.Kind, l.Target)
			if e != nil && e.base {
				b.bases[e.key].referenced = true
			}
		}
	}
	b.idx = nil
}

// queryData makes the query data of the build (section 12.8.2). It has
// only published notes, published attachments, and base files (BASE-6,
// BASE-9).
func (b *builder) queryData() *bases.Dataset {
	b.dsOnce.Do(func() {
		files := map[string]*bases.File{}
		private := map[string]bool{}
		for _, p := range b.cfg.BasesPrivateProperties {
			private[strings.ToLower(strings.TrimSpace(p))] = true
		}
		var rows []*bases.File
		for _, ns := range b.order {
			f := bases.NewFile(ns.n.Path, ns.n.Rel)
			f.Size = ns.n.Size
			f.Ctime, f.Mtime = ns.created, ns.updated
			f.URL = ns.url
			f.Title = ns.n.Props.Title
			f.Props = map[string]any{}
			for k, v := range ns.n.FM {
				if private[strings.ToLower(k)] { // BASE-13
					continue
				}
				f.Props[k] = v
				f.PropOrder = append(f.PropOrder, k)
			}
			sort.Strings(f.PropOrder)
			f.Tags = append(append([]string(nil), ns.n.Props.Tags...), ns.doc.Tags...)
			files[ns.n.Path] = f
			rows = append(rows, f)
		}
		fileFor := func(e *entry) *bases.File {
			if e == nil || !e.published {
				return nil // BASE-9: the same as a file that does not exist
			}
			if f, ok := files[e.key]; ok {
				return f
			}
			if e.note {
				return nil
			}
			f := bases.NewFile(e.key, e.rel)
			f.URL = e.url
			f.Title = path.Base(e.rel)
			files[e.key] = f
			return f
		}
		for _, f := range rows {
			ns := b.notes[f.Path]
			for _, l := range ns.doc.Links {
				e, _ := b.idx.resolve(f.Path, l.Kind, l.Target)
				ref := bases.LinkRef{Target: l.Target, File: fileFor(e)}
				if l.Kind == markdown.LinkEmbed || l.Kind == markdown.LinkImage {
					f.Embeds = append(f.Embeds, ref)
				} else {
					f.Links = append(f.Links, ref)
				}
			}
		}
		// BASE-11: backlinks from published notes only.
		for _, src := range rows {
			seen := map[*bases.File]bool{}
			for _, l := range append(append([]bases.LinkRef(nil), src.Links...), src.Embeds...) {
				if l.File == nil || !l.File.IsNote || l.File == src || seen[l.File] {
					continue
				}
				seen[l.File] = true
				l.File.Backlinks = append(l.File.Backlinks, src)
			}
		}
		// Prepare all attachments and base files, so that Resolve does not
		// change the map during the render.
		for _, a := range b.vault.Attachments {
			fileFor(b.idx.byKey[a.Path])
		}
		for _, st := range b.baseOrder {
			fileFor(b.idx.byKey[st.f.Path])
		}
		var mu sync.Mutex
		ds := &bases.Dataset{Rows: rows}
		ds.Resolve = func(from *bases.File, target string) *bases.File {
			fp := ""
			if from != nil {
				fp = from.Path
			}
			e, _ := b.idx.resolve(fp, markdown.LinkWiki, target)
			if e == nil || !e.published {
				return nil
			}
			mu.Lock()
			defer mu.Unlock()
			return files[e.key]
		}
		ds.Hash = b.queryHash(rows, files)
		b.ds = ds
		b.dsFiles = files
	})
	return b.ds
}

// queryHash identifies the query data for incremental builds (INC-11).
func (b *builder) queryHash(rows []*bases.File, files map[string]*bases.File) string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	keys := func(refs []bases.LinkRef) []string {
		out := make([]string, len(refs))
		for i, r := range refs {
			out[i] = r.Target
			if r.File != nil {
				out[i] += "\x00" + r.File.Path
			}
		}
		return out
	}
	for _, f := range rows {
		var back []string
		for _, x := range f.Backlinks {
			back = append(back, x.Path)
		}
		_ = enc.Encode([]any{f.Path, f.Rel, f.URL, f.Title, f.Size, f.Ctime, f.Mtime, f.Tags, f.Props,
			keys(f.Links), keys(f.Embeds), back})
	}
	var others []string
	for k, f := range files {
		if !f.IsNote {
			others = append(others, k+"\x00"+f.URL)
		}
	}
	sort.Strings(others)
	_ = enc.Encode(others)
	return hex.EncodeToString(h.Sum(nil))
}

// baseKey identifies the inputs of one base output, for incremental
// builds (INC-11). srcHash is the hash of a base block, or "" for a base
// file.
func (b *builder) baseKey(from, key, srcHash, view string, seq int) string {
	ds := b.queryData()
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%d\x00", ds.Hash, from, key, view, seq)
	if key != "" {
		if st := b.bases[key]; st != nil {
			st.load()
			fmt.Fprintf(h, "%s\x00%s", st.hash, st.url)
		}
	} else {
		h.Write([]byte(srcHash))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func sourceHash(src []byte) string {
	if src == nil {
		return ""
	}
	s := sha256.Sum256(src)
	return hex.EncodeToString(s[:])
}

// baseHost connects the base renderer to a markdown host, so that an
// incremental build records each lookup.
type baseHost struct {
	h    markdown.Host
	path string
	refs []string
}

func (x *baseHost) ImageSize(key string) (int, int, bool) { return x.h.ImageSize(key) }
func (x *baseHost) Reference(key string)                  { x.refs = append(x.refs, key) }
func (x *baseHost) Warn(line int, code, msg string)       { x.h.Warn(x.path, line, code, msg) }

// Base renders a base output (markdown.Host).
func (b *builder) Base(req markdown.BaseRequest) []byte {
	out, _, _ := b.renderBase(req, b)
	return out
}

// renderBase renders one base output with the host h. It returns the HTML,
// the attachments that the cells use, and if the output uses the build time.
func (b *builder) renderBase(req markdown.BaseRequest, h markdown.Host) ([]byte, []string, bool) {
	warnPath, line := req.From, req.Line
	if req.Key != "" {
		warnPath, line = req.Key, 0
	}
	if req.Seq > MaxBasesPerPage {
		h.Warn(req.From, req.Line, "W-BASE", fmt.Sprintf("the page has more than %d bases: semiotics does not show this base (BASE-25)", MaxBasesPerPage))
		return bases.ErrorHTML(), nil, false
	}
	ds := b.queryData()
	r := bases.Request{
		Data: ds, View: req.View, Seq: req.Seq, Now: b.now, Loc: b.cfg.Timezone,
		RawHTML: b.cfg.RawHTML, MaxRows: b.cfg.BasesMaxRows, Line: line,
		Seed: b.in.Commit + "\x00" + req.From + "\x00" + req.Key + "\x00" + fmt.Sprint(req.Seq),
	}
	b.mu.Lock()
	r.This = b.dsFiles[req.From]
	b.mu.Unlock()
	if req.Key != "" {
		st := b.bases[req.Key]
		if st == nil {
			return bases.ErrorHTML(), nil, false
		}
		st.load()
		r.Base, r.Problem = st.parsed, st.problem
		r.SrcURL = st.url
	} else {
		r.Base, r.Problem = bases.ParseBase(req.Source, req.Line-1)
	}
	host := &baseHost{h: h, path: warnPath}
	r.Host = host
	res := bases.Render(r)
	if len(host.refs) > 0 {
		b.mu.Lock()
		for _, k := range host.refs {
			b.referenced[k] = true // BASE-16
		}
		b.mu.Unlock()
	}
	return res.HTML, host.refs, res.UsedNow
}

// renderBasePages renders the page of each base file with a page (BASE-41).
func (b *builder) renderBasePages() {
	for _, st := range b.baseOrder {
		if st.url == "" {
			continue
		}
		st.html, _, _ = b.renderBase(markdown.BaseRequest{From: st.f.Path, Key: st.f.Path, Seq: 1}, b)
	}
}

// basePages makes the template data of the base pages (BASE-41, BASE-42).
func (b *builder) basePages(site *model.Site) {
	for _, st := range b.baseOrder {
		if st.url == "" {
			continue
		}
		title := strings.TrimSuffix(path.Base(st.f.Rel), path.Ext(st.f.Rel))
		p := &model.Page{
			Kind: "base", Title: title, URL: st.url, Permalink: b.abs(st.url),
			Content: template.HTML(st.html), SourcePath: st.f.Path, Params: map[string]any{},
			NoIndex: !b.cfg.Indexing, HasBases: true,
		}
		// The nearest folder that has a page.
		rel := dirOf(st.f.Rel)
		f := b.folders[rel]
		for f == nil && rel != "" {
			rel = dirOf(rel)
			f = b.folders[rel]
		}
		if f != nil && f.model != nil {
			p.Folder = f.model
			if f.rel == dirOf(st.f.Rel) {
				f.model.Notes = append(f.model.Notes, p)
				b.sortFolderPages(f.model)
			}
			p.Breadcrumbs = append(b.crumbs(f, site), model.Link{Title: title, URL: st.url})
		}
		st.page = p
	}
}

// sortFolderPages sorts a folder list with base pages in it (FOLD-3).
func (b *builder) sortFolderPages(mf *model.Folder) {
	orders := map[*model.Page]*float64{}
	for _, ns := range b.order {
		if ns.page != nil {
			orders[ns.page] = ns.n.Props.Order
		}
	}
	sort.SliceStable(mf.Notes, func(i, j int) bool {
		a, c := mf.Notes[i], mf.Notes[j]
		return orderLess(orders[a], orders[c], a.Title, c.Title)
	})
}

// hasBases tells if rendered HTML contains a base output.
func hasBases(html []byte) bool { return bytes.Contains(html, []byte(`<div class="base"`)) }
