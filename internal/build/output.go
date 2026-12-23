package build

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/loganrf/semiotics/internal/content"
	"github.com/loganrf/semiotics/internal/model"
	"github.com/loganrf/semiotics/internal/theme"
	"github.com/loganrf/semiotics/internal/version"
)

// Manifest describes a build output (section 14.3). The server reads it.
// It can contain paths of notes that are not published, so it is never served (BLD-2).
type Manifest struct {
	BuildID     string              `json:"build_id"`
	BuildKey    string              `json:"build_key"`
	Commit      string              `json:"commit"`
	Time        time.Time           `json:"time"`
	Version     string              `json:"version"`
	Notes       int                 `json:"notes"`
	Attachments int                 `json:"attachments"`
	Pages       int                 `json:"pages"`
	CSP         string              `json:"csp"`
	Redirects   map[string]string   `json:"redirects"`
	Files       map[string]FileInfo `json:"files"`
	Warnings    []Diagnostic        `json:"warnings"`
	// LFSObjects are the OIDs of the Git LFS objects that the build uses (LFS-9).
	LFSObjects []string `json:"lfs_objects,omitempty"`
}

// FileInfo describes one served file.
type FileInfo struct {
	Hash string `json:"hash"`
	Size int64  `json:"size"`
	Gzip bool   `json:"gzip,omitempty"`
	Br   bool   `json:"br,omitempty"`
}

// SiteDir and CompressedDir are the folders in a build output.
const (
	SiteDir       = "site"
	CompressedDir = "compressed"
	ManifestFile  = "manifest.json"
)

type output struct {
	b     *builder
	write bool
	mu    sync.Mutex
	files map[string]FileInfo
	prev  map[string]FileInfo // files of Input.Previous
}

func (o *output) fsPath(urlPath string) string {
	return filepath.Join(o.b.in.OutDir, SiteDir, filepath.FromSlash(strings.TrimPrefix(urlPath, "/")))
}

func (o *output) record(urlPath string, sum []byte, size int64) {
	o.mu.Lock()
	o.files[urlPath] = FileInfo{Hash: hex.EncodeToString(sum[:8]), Size: size}
	o.mu.Unlock()
}

func (o *output) bytes(urlPath string, data []byte) error {
	sum := sha256.Sum256(data)
	o.record(urlPath, sum[:], int64(len(data)))
	if !o.write {
		return nil
	}
	p := o.fsPath(urlPath)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	// INC-5: the same content as in the previous build: make a hard link.
	if old, ok := o.prev[urlPath]; ok && old.Hash == hex.EncodeToString(sum[:8]) && old.Size == int64(len(data)) {
		oldPath := filepath.Join(o.b.in.Previous, SiteDir, filepath.FromSlash(strings.TrimPrefix(urlPath, "/")))
		if prev, err := os.ReadFile(oldPath); err == nil && bytes.Equal(prev, data) && os.Link(oldPath, p) == nil {
			return nil
		}
	}
	return os.WriteFile(p, data, 0o644)
}

func (o *output) copy(urlPath, src string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	h := sha256.New()
	old, hasOld := o.prev[urlPath]
	if !o.write || hasOld {
		n, err := io.Copy(h, in)
		if err != nil {
			return err
		}
		sum := h.Sum(nil)
		if !o.write {
			o.record(urlPath, sum, n)
			return nil
		}
		// The same content as in the previous build: make a hard link
		// (Appendix A). If the link fails, copy the file.
		if hex.EncodeToString(sum[:8]) == old.Hash && n == old.Size {
			oldPath := filepath.Join(o.b.in.Previous, SiteDir, filepath.FromSlash(strings.TrimPrefix(urlPath, "/")))
			p := o.fsPath(urlPath)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			if st, err := os.Stat(oldPath); err == nil && st.Size() == n && os.Link(oldPath, p) == nil {
				o.record(urlPath, sum, n)
				return nil
			}
		}
		if _, err := in.Seek(0, io.SeekStart); err != nil {
			return err
		}
		h.Reset()
	}
	p := o.fsPath(urlPath)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	out, err := os.Create(p)
	if err != nil {
		return err
	}
	n, err := io.Copy(io.MultiWriter(out, h), in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	o.record(urlPath, h.Sum(nil), n)
	return nil
}

func pageFile(u string) string {
	if strings.HasSuffix(u, "/") {
		return u + "index.html"
	}
	return u
}

// writeOutput renders the pages with the theme and writes all files.
func (b *builder) writeOutput(res *Result, site *model.Site, themeDir string) {
	o := &output{b: b, write: b.in.Write, files: map[string]FileInfo{}}
	if o.write && b.in.Previous != "" {
		if m, err := ReadManifest(b.in.Previous); err == nil {
			o.prev = m.Files
		}
	}
	if o.write {
		if err := os.MkdirAll(filepath.Join(b.in.OutDir, SiteDir), 0o755); err != nil {
			b.fail("E-IO", "", 0, "%v", err)
			return
		}
	}
	byPath := map[string]*model.Page{}
	for _, ns := range b.order {
		byPath[ns.n.Path] = ns.page
	}
	t, err := theme.Load(themeDir, theme.Funcs(theme.FuncContext{
		BaseURL:    b.baseURL(),
		Timezone:   b.cfg.Timezone,
		PageByPath: func(p string) *model.Page { return byPath[p] },
	}))
	if err != nil {
		b.fail("E-THEME", b.cfg.ThemePath, 0, "%v", err)
		return
	}
	for k, v := range t.Meta.Params {
		site.Params[k] = v
	}
	for k, v := range b.cfg.Params {
		site.Params[k] = v
	}
	if b.cfg.CustomCSS != "" {
		data, err := os.ReadFile(filepath.Join(b.in.RepoRoot, filepath.FromSlash(b.cfg.CustomCSS)))
		if err != nil {
			b.fail("E-THEME", b.cfg.CustomCSS, 0, "theme.custom_css: the file does not exist")
			return
		}
		site.CustomCSS = t.AddFile("custom.css", data)
	}

	// Pages.
	type job struct {
		tmpl string
		page *model.Page
		file string
	}
	var jobs []job
	layout := func(ns *noteState) string {
		l := ns.n.Props.Layout
		if l == "" {
			return "note"
		}
		if !t.Has(l) {
			b.warn(Diagnostic{Code: "W-PROPERTY", Path: ns.n.Path, Message: fmt.Sprintf("layout %q: the theme has no template %s.html, semiotics uses note", l, l)})
			return "note"
		}
		return l
	}
	for _, ns := range b.order {
		if ns.home || ns.folderNote != nil {
			continue
		}
		jobs = append(jobs, job{layout(ns), ns.page, pageFile(ns.page.URL)})
	}
	for rel, f := range b.folders {
		tmpl := "folder"
		if rel == "" {
			tmpl = "home"
			if !t.Has("home") {
				tmpl = "note"
			}
		}
		jobs = append(jobs, job{tmpl, f.page, pageFile(f.page.URL)})
	}
	for _, st := range b.baseOrder {
		if st.page != nil {
			jobs = append(jobs, job{"base-page", st.page, pageFile(st.page.URL)})
		}
	}
	tagsPage := &model.Page{Kind: "tags", Title: "Tags", URL: b.tagsPrefix(), Permalink: b.abs(b.tagsPrefix()),
		Params: map[string]any{}, NoIndex: !b.cfg.Indexing,
		Breadcrumbs: []model.Link{{Title: site.Home.Title, URL: "/"}, {Title: "Tags", URL: b.tagsPrefix()}}}
	jobs = append(jobs, job{"tags", tagsPage, pageFile(tagsPage.URL)})
	for _, tg := range site.Tags {
		p := &model.Page{Kind: "tag", Title: "#" + tg.Title, URL: tg.URL, Permalink: b.abs(tg.URL), Tag: tg,
			Params: map[string]any{}, NoIndex: !b.cfg.Indexing,
			Breadcrumbs: []model.Link{{Title: site.Home.Title, URL: "/"}, {Title: "Tags", URL: b.tagsPrefix()}, {Title: "#" + tg.Title, URL: tg.URL}}}
		jobs = append(jobs, job{"tag", p, pageFile(tg.URL)})
	}
	if b.cfg.Features["graph"] {
		gp := &model.Page{Kind: "graph", Title: "Graph", URL: b.graphPrefix(), Permalink: b.abs(b.graphPrefix()),
			Params: map[string]any{}, NoIndex: !b.cfg.Indexing,
			Breadcrumbs: []model.Link{{Title: site.Home.Title, URL: "/"}, {Title: "Graph", URL: b.graphPrefix()}}}
		jobs = append(jobs, job{"graph", gp, pageFile(gp.URL)})
	}
	notFound := &model.Page{Kind: "404", Title: "Page not found", URL: "/404.html",
		Params: map[string]any{}, NoIndex: true}
	jobs = append(jobs, job{"404", notFound, "/404.html"})
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].file < jobs[j].file })

	var firstErr error
	var errMu sync.Mutex
	parallel(len(jobs), func(i int) {
		j := jobs[i]
		var buf bytes.Buffer
		if err := t.Render(&buf, j.tmpl, &model.Data{Site: site, Page: j.page}); err != nil {
			b.fail("E-THEME", j.page.SourcePath, 0, "render %s with %s.html: %v", j.page.URL, j.tmpl, err)
			return
		}
		if err := o.bytes(j.file, buf.Bytes()); err != nil {
			errMu.Lock()
			if firstErr == nil {
				firstErr = err
			}
			errMu.Unlock()
		}
	})
	if firstErr != nil {
		b.fail("E-IO", "", 0, "%v", firstErr)
	}
	if len(b.errors) > 0 {
		return
	}

	// Theme static files.
	for _, sf := range t.Static {
		if err := o.bytes(sf.URL, sf.Data); err != nil {
			b.fail("E-IO", "", 0, "%v", err)
			return
		}
	}

	// Attachments (PUB-4).
	if b.in.LFS != nil && !b.fetchLFSReferenced() {
		return
	}
	nAtt := 0
	for _, a := range b.vault.Attachments {
		if b.cfg.PublishAttachments != "all" && !b.referenced[a.Path] {
			continue
		}
		if a.LFS != nil && !b.lfsDone[a.Path] {
			continue // W-LFS, or Git LFS is off
		}
		nAtt++
		if err := o.copy(b.attURL[a.Path], a.Abs); err != nil {
			b.fail("E-IO", a.Path, 0, "%v", err)
			return
		}
	}

	// Feed, sitemap, robots, search index.
	if b.cfg.Features["feed"] {
		if err := o.bytes("/feed.xml", b.feed(site)); err != nil {
			b.fail("E-IO", "", 0, "%v", err)
		}
	}
	if err := o.bytes("/sitemap.xml", b.sitemap(site)); err != nil {
		b.fail("E-IO", "", 0, "%v", err)
	}
	if err := o.bytes("/robots.txt", b.robots()); err != nil {
		b.fail("E-IO", "", 0, "%v", err)
	}
	if b.cfg.Features["search"] {
		if err := o.bytes("/_semiotics/search.json", b.searchIndex()); err != nil {
			b.fail("E-IO", "", 0, "%v", err)
		}
	}
	if b.cfg.Features["graph"] {
		if err := o.bytes("/_semiotics/graph.json", b.graphData()); err != nil {
			b.fail("E-IO", "", 0, "%v", err)
		}
	}
	if len(b.errors) > 0 {
		return
	}
	if o.write && !b.in.NoCompress {
		o.compress()
	}

	csp := t.Meta.CSP
	if b.in.Env.CSPSet {
		csp = b.in.Env.CSP
	}
	m := &Manifest{
		BuildID: b.in.BuildID, BuildKey: b.in.BuildKey, Commit: b.in.Commit,
		Time: site.Build.Time, Version: version.Version,
		Notes: len(b.order), Attachments: nAtt, Pages: len(jobs), LFSObjects: b.lfsObjects(),
		CSP: csp, Redirects: b.redirects, Files: o.files,
	}
	res.Manifest = m
	if o.write {
		data, _ := json.MarshalIndent(m, "", " ")
		if err := os.WriteFile(filepath.Join(b.in.OutDir, ManifestFile), data, 0o644); err != nil {
			b.fail("E-IO", "", 0, "%v", err)
		}
	}
}

var compressible = map[string]bool{
	".html": true, ".css": true, ".js": true, ".json": true, ".xml": true, ".txt": true,
	".svg": true, ".md": true, ".csv": true, ".map": true, ".mjs": true,
}

// compress writes a gzip copy and a Brotli copy of each text file larger
// than 1 KiB (section 14.2, step 12). With a cache folder, it uses the copies
// of earlier builds again. Cache files never change, so hard links are safe.
func (o *output) compress() {
	var paths []string
	for p, fi := range o.files {
		if fi.Size > 1024 && compressible[strings.ToLower(path.Ext(p))] {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	base := filepath.Join(o.b.in.OutDir, CompressedDir)
	cache := o.b.in.CacheDir
	if cache != "" {
		if err := os.MkdirAll(cache, 0o755); err != nil {
			cache = ""
		}
	}
	var usedMu sync.Mutex
	used := map[string]bool{}
	parallel(len(paths), func(i int) {
		p := paths[i]
		data, err := os.ReadFile(o.fsPath(p))
		if err != nil {
			return
		}
		dst := filepath.Join(base, filepath.FromSlash(strings.TrimPrefix(p, "/")))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return
		}
		sum := sha256.Sum256(data)
		key := hex.EncodeToString(sum[:])
		okGz := o.compressOne(data, dst+".gz", cache, key+".gz", func(w io.Writer) io.WriteCloser {
			zw, _ := gzip.NewWriterLevel(w, gzip.BestCompression)
			return zw
		})
		okBr := o.compressOne(data, dst+".br", cache, key+".br", func(w io.Writer) io.WriteCloser {
			return brotli.NewWriterLevel(w, 6)
		})
		usedMu.Lock()
		used[key+".gz"], used[key+".br"] = true, true
		usedMu.Unlock()
		o.mu.Lock()
		fi := o.files[p]
		fi.Gzip, fi.Br = okGz, okBr
		o.files[p] = fi
		o.mu.Unlock()
	})
	if cache != "" {
		// Delete cache files that this build did not use.
		entries, _ := os.ReadDir(cache)
		for _, e := range entries {
			if !used[e.Name()] {
				os.Remove(filepath.Join(cache, e.Name()))
			}
		}
	}
}

// compressOne writes a compressed copy. It returns false if the copy is not
// smaller than the file.
func (o *output) compressOne(data []byte, dst, cache, key string, mk func(io.Writer) io.WriteCloser) bool {
	if cache != "" {
		c := filepath.Join(cache, key)
		if st, err := os.Stat(c); err == nil {
			if st.Size() >= int64(len(data)) {
				return false
			}
			if os.Link(c, dst) == nil {
				return true
			}
		}
	}
	var buf bytes.Buffer
	w := mk(&buf)
	w.Write(data)
	w.Close()
	if cache != "" {
		tmp := filepath.Join(cache, ".tmp-"+key)
		if os.WriteFile(tmp, buf.Bytes(), 0o644) == nil {
			os.Rename(tmp, filepath.Join(cache, key))
		}
	}
	if buf.Len() >= len(data) {
		return false
	}
	return os.WriteFile(dst, buf.Bytes(), 0o644) == nil
}

// ---- Feed (section 12.3) ----

type atomFeed struct {
	XMLName xml.Name    `xml:"feed"`
	NS      string      `xml:"xmlns,attr"`
	Title   string      `xml:"title"`
	ID      string      `xml:"id"`
	Updated string      `xml:"updated"`
	Links   []atomLink  `xml:"link"`
	Author  *atomAuthor `xml:"author,omitempty"`
	Gen     atomGen     `xml:"generator"`
	Entries []atomEntry `xml:"entry"`
}

type atomLink struct {
	Rel  string `xml:"rel,attr,omitempty"`
	Href string `xml:"href,attr"`
	Type string `xml:"type,attr,omitempty"`
}

type atomAuthor struct {
	Name string `xml:"name"`
}

type atomGen struct {
	Version string `xml:"version,attr"`
	Text    string `xml:",chardata"`
}

type atomText struct {
	Type string `xml:"type,attr,omitempty"`
	Text string `xml:",chardata"`
}

type atomEntry struct {
	Title     string    `xml:"title"`
	ID        string    `xml:"id"`
	Updated   string    `xml:"updated"`
	Published string    `xml:"published,omitempty"`
	Link      atomLink  `xml:"link"`
	Summary   *atomText `xml:"summary,omitempty"`
	Content   *atomText `xml:"content,omitempty"`
}

var relURLRE = regexp.MustCompile(`(href|src)="/`)

func (b *builder) feed(site *model.Site) []byte {
	include := content.NewMatcher(b.cfg.FeedInclude)
	type item struct {
		ns   *noteState
		date time.Time
	}
	var items []item
	for _, ns := range b.order {
		if ns.n.Props.Feed != nil && !*ns.n.Props.Feed {
			continue
		}
		if !include.Match(ns.n.Path, false) {
			continue
		}
		d := ns.updated
		if b.cfg.FeedSort == "created" {
			d = ns.created
		}
		if d.IsZero() {
			continue
		}
		items = append(items, item{ns, d})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].date.After(items[j].date) })
	if b.cfg.FeedLimit >= 0 && len(items) > b.cfg.FeedLimit {
		items = items[:b.cfg.FeedLimit]
	}
	f := atomFeed{
		NS:    "http://www.w3.org/2005/Atom",
		Title: site.Title,
		ID:    b.abs("/"),
		Links: []atomLink{{Rel: "self", Href: b.abs("/feed.xml"), Type: "application/atom+xml"}, {Href: b.abs("/")}},
		Gen:   atomGen{Version: version.Version, Text: "semiotics"},
	}
	author := b.cfg.Author
	if author == "" {
		author = site.Title
	}
	f.Author = &atomAuthor{Name: author}
	newest := time.Time{}
	for _, it := range items {
		p := it.ns.page
		upd := it.ns.updated
		if upd.IsZero() {
			upd = it.ns.created
		}
		if upd.After(newest) {
			newest = upd
		}
		e := atomEntry{Title: p.Title, ID: p.Permalink, Updated: upd.UTC().Format(time.RFC3339),
			Link: atomLink{Href: p.Permalink}}
		if !it.ns.created.IsZero() {
			e.Published = it.ns.created.UTC().Format(time.RFC3339)
		}
		if b.cfg.FeedContent == "full" {
			html := relURLRE.ReplaceAllString(string(p.Content), `$1="`+b.baseURL()+`/`)
			e.Content = &atomText{Type: "html", Text: html}
		} else {
			e.Summary = &atomText{Type: "text", Text: p.Summary}
		}
		f.Entries = append(f.Entries, e)
	}
	if newest.IsZero() {
		newest = site.Build.Time
	}
	f.Updated = newest.UTC().Format(time.RFC3339)
	out, _ := xml.MarshalIndent(f, "", "  ")
	return append([]byte(xml.Header), out...)
}

// ---- Sitemap and robots (section 12.4) ----

func (b *builder) sitemap(site *model.Site) []byte {
	type u struct {
		Loc     string `xml:"loc"`
		LastMod string `xml:"lastmod,omitempty"`
	}
	type urlset struct {
		XMLName xml.Name `xml:"urlset"`
		NS      string   `xml:"xmlns,attr"`
		URLs    []u      `xml:"url"`
	}
	set := urlset{NS: "http://www.sitemaps.org/schemas/sitemap/0.9"}
	add := func(p *model.Page) {
		if p == nil || p.Kind == "404" || p.NoIndex && b.cfg.Indexing {
			return
		}
		e := u{Loc: p.Permalink}
		if !p.Updated.IsZero() {
			e.LastMod = p.Updated.UTC().Format(time.RFC3339)
		}
		set.URLs = append(set.URLs, e)
	}
	var pages []*model.Page
	for _, ns := range b.order {
		if !ns.home && ns.folderNote == nil {
			pages = append(pages, ns.page)
		}
	}
	for _, f := range b.folders {
		pages = append(pages, f.page)
	}
	for _, st := range b.baseOrder {
		if st.page != nil {
			pages = append(pages, st.page) // BASE-42
		}
	}
	sort.Slice(pages, func(i, j int) bool { return pages[i].URL < pages[j].URL })
	for _, p := range pages {
		add(p)
	}
	add(&model.Page{Permalink: b.abs(b.tagsPrefix())})
	for _, t := range site.Tags {
		add(&model.Page{Permalink: b.abs(t.URL)})
	}
	out, _ := xml.MarshalIndent(set, "", "  ")
	return append([]byte(xml.Header), out...)
}

func (b *builder) robots() []byte {
	rule := "Allow: /"
	if !b.cfg.Indexing {
		rule = "Disallow: /"
	}
	return []byte(fmt.Sprintf("User-agent: *\n%s\n\nSitemap: %s\n", rule, b.abs("/sitemap.xml")))
}

// ---- Search index (section 12.5) ----

type searchEntry struct {
	URL      string   `json:"url"`
	Title    string   `json:"title"`
	Aliases  []string `json:"aliases"`
	Tags     []string `json:"tags"`
	Headings []string `json:"headings"`
	Text     string   `json:"text"`
}

func (b *builder) searchIndex() []byte {
	entries := make([]searchEntry, 0, len(b.order))
	for _, ns := range b.order {
		e := searchEntry{URL: escapePath(ns.page.URL), Title: ns.page.Title, Aliases: ns.n.Props.Aliases,
			Tags: []string{}, Headings: []string{}, Text: theme.Truncate(ns.doc.Text, 10000)}
		if e.Aliases == nil {
			e.Aliases = []string{}
		}
		for _, t := range ns.page.Tags {
			e.Tags = append(e.Tags, t.Title)
		}
		for _, h := range ns.doc.Headings {
			e.Headings = append(e.Headings, h.Text)
		}
		entries = append(entries, e)
	}
	data, _ := json.Marshal(entries)
	return data
}
