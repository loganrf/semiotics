// Package build makes a build output from a repository working tree
// (spec section 14).
package build

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/loganrf/semiotics/internal/bases"
	"github.com/loganrf/semiotics/internal/config"
	"github.com/loganrf/semiotics/internal/content"
	"github.com/loganrf/semiotics/internal/imagesize"
	"github.com/loganrf/semiotics/internal/lfs"
	"github.com/loganrf/semiotics/internal/markdown"
	"github.com/loganrf/semiotics/internal/model"
	"github.com/loganrf/semiotics/internal/slug"
	"github.com/loganrf/semiotics/internal/version"
)

// Diagnostic is a build error or a build warning (section 14.5).
type Diagnostic = content.Warning

// DatesFunc returns the dates of a file from the Git history (section 9.5).
type DatesFunc func(repoPath string) (created, updated time.Time)

// Input is the input of one build.
type Input struct {
	RepoRoot string
	Env      *config.Env
	Commit   string
	Dates    DatesFunc
	BuildID  string
	BuildKey string
	OutDir   string // the build writes OutDir/site and OutDir/manifest.json
	Write    bool   // false: check only, write no files
	Logger   *slog.Logger
	// CacheDir keeps compressed copies by content hash between builds.
	// Empty: no cache.
	CacheDir string
	// Previous is the folder of an earlier build output, for example the live
	// build. An attachment with the same content as in that build becomes a
	// hard link, not a copy. Empty: copy all attachments.
	Previous string
	// NoCompress skips the compressed copies (step 12). The preview command
	// uses it, because the files do not go over a network.
	NoCompress bool
	// Ctx stops the network work of the build. Nil: no stop.
	Ctx context.Context
	// LFS gets Git LFS objects (section 7.5). Nil: Git LFS is off, and a
	// pointer file is not published (SYNC-9).
	LFS *lfs.Fetcher
	// RenderCache keeps note renders between builds (section 14.7). Nil:
	// each build is a full build.
	RenderCache RenderCache
	// FullBuild renders all notes, but writes the cache (INC-7).
	FullBuild bool
}

// Result is the result of one build.
type Result struct {
	Manifest *Manifest
	Errors   []Diagnostic
	Warnings []Diagnostic
	// LFSDownloaded is the number of Git LFS objects that the build downloaded.
	LFSDownloaded int
	// Type is "full" or "incremental" (INC-10).
	Type string
	// NotesRendered and NotesCached count the note bodies (INC-10).
	NotesRendered, NotesCached int
}

// OK tells if the build has no errors.
func (r *Result) OK() bool { return len(r.Errors) == 0 }

type noteState struct {
	n          *content.Note
	doc        *markdown.Doc
	url        string
	slugURL    string
	html       []byte
	page       *model.Page
	folder     *folderState // the folder that contains the note
	folderNote *folderState // set if this is the folder note of a folder
	home       bool
	created    time.Time
	updated    time.Time
	tags       []string // spellings, without '#'
	docHash    string   // refer to builder.docHash
}

type folderState struct {
	rel     string // relative to the content root, "" for the root
	url     string
	parent  *folderState
	note    *noteState
	notes   []*noteState
	folders []*folderState
	model   *model.Folder
	page    *model.Page
}

type builder struct {
	in     Input
	log    *slog.Logger
	cfg    *config.Site
	engine *markdown.Engine
	vault  *content.Vault
	idx    *index

	notes   map[string]*noteState // published notes by repository path
	order   []*noteState
	folders map[string]*folderState
	root    *folderState
	home    *noteState
	attURL  map[string]string // attachment repository path -> URL

	redirects map[string]string

	mu         sync.Mutex
	warnings   []Diagnostic
	seenWarn   map[string]bool
	errors     []Diagnostic
	referenced map[string]bool
	imgSizes   map[string][2]int

	attAbs        map[string]string // attachment repository path -> file to read
	lfsDone       map[string]bool   // repository paths with an LFS object
	lfsFailed     map[string]bool   // repository paths without an LFS object
	lfsUsed       map[string]bool   // OIDs
	lfsDownloaded int

	edges [][2]int // graph edges: indexes in order (GRAPH-1)

	// Bases (section 12.8).
	now           time.Time // the build time (BASE-19)
	bases         map[string]*baseState
	baseOrder     []*baseState
	dsOnce        sync.Once
	ds            *bases.Dataset
	dsFiles       map[string]*bases.File
	cacheUsed     map[string]bool
	cacheErr      sync.Once
	notesRendered int
	notesCached   int
}

// Run makes one build.
func Run(in Input) *Result {
	if in.Logger == nil {
		in.Logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	b := &builder{
		in:         in,
		log:        in.Logger.With("component", "build"),
		notes:      map[string]*noteState{},
		folders:    map[string]*folderState{},
		redirects:  map[string]string{},
		seenWarn:   map[string]bool{},
		referenced: map[string]bool{},
		imgSizes:   map[string][2]int{},
		attURL:     map[string]string{},
		attAbs:     map[string]string{},
		lfsDone:    map[string]bool{},
		lfsFailed:  map[string]bool{},
		lfsUsed:    map[string]bool{},
		cacheUsed:  map[string]bool{},
		bases:      map[string]*baseState{},
		now:        time.Now().UTC(),
	}
	res := &Result{}
	b.run(res)
	res.Errors = b.errors
	res.Warnings = b.warnings
	res.LFSDownloaded = b.lfsDownloaded
	res.NotesRendered, res.NotesCached = b.notesRendered, b.notesCached
	res.Type = "full"
	if in.RenderCache != nil && !in.FullBuild {
		res.Type = "incremental"
	}
	if in.RenderCache != nil && len(res.Errors) == 0 && b.cfg != nil {
		if err := in.RenderCache.Keep(b.cacheUsed); err != nil { // INC-8
			b.log.Warn("cannot delete old render cache entries", "err", err)
		}
	}
	if in.Env != nil && in.Env.Strict && len(b.warnings) > 0 && len(res.Errors) == 0 {
		res.Errors = append(res.Errors, Diagnostic{Code: "E-STRICT",
			Message: fmt.Sprintf("%d warnings and SEMIOTICS_STRICT is true (BLD-7)", len(b.warnings))})
	}
	if res.Manifest != nil {
		res.Manifest.Warnings = res.Warnings
	}
	return res
}

func (b *builder) fail(code, p string, line int, format string, args ...any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.errors = append(b.errors, Diagnostic{Code: code, Path: p, Line: line, Message: fmt.Sprintf(format, args...)})
}

func (b *builder) warn(d Diagnostic) {
	b.mu.Lock()
	defer b.mu.Unlock()
	k := d.Code + "\x00" + d.Path + "\x00" + fmt.Sprint(d.Line) + "\x00" + d.Message
	if b.seenWarn[k] {
		return
	}
	b.seenWarn[k] = true
	b.warnings = append(b.warnings, d)
}

func (b *builder) run(res *Result) {
	env := b.in.Env
	if env == nil {
		env = &config.Env{Domain: "localhost", Scheme: "http"}
		b.in.Env = env
	}
	cfg, errs, warns := config.LoadSite(b.in.RepoRoot, env)
	for _, w := range warns {
		b.warn(Diagnostic{Code: "W-CONFIG-KEY", Path: config.SiteFile, Line: w.Line, Message: w.Key + ": " + w.Message})
	}
	for _, e := range errs {
		b.fail("E-CONFIG", config.SiteFile, e.Line, "%s: %s", e.Key, e.Message)
	}
	if len(errs) > 0 {
		return
	}
	b.cfg = cfg
	b.engine = markdown.New(markdown.Options{
		HardLineBreaks:    cfg.HardLineBreaks,
		RawHTML:           cfg.RawHTML,
		UnsupportedBlocks: cfg.UnsupportedBlocks,
		Bases:             cfg.Features["bases"],
	})

	themeDir, themeRel := "", ""
	if cfg.ThemePath != "" {
		if strings.HasPrefix(cfg.ThemePath, "/") {
			themeDir = cfg.ThemePath
		} else {
			themeRel = cfg.ThemePath
			themeDir = filepath.Join(b.in.RepoRoot, filepath.FromSlash(cfg.ThemePath))
		}
	}

	vault, err := content.Scan(b.in.RepoRoot, cfg, themeRel, content.ScanOptions{LFS: b.in.LFS != nil})
	if err != nil {
		b.fail("E-CONTENT-ROOT", cfg.ContentRoot, 0, "%v", err)
		return
	}
	b.vault = vault
	if b.in.LFS != nil && !b.fetchLFSNotes() {
		return
	}
	if err := vault.ReadNotes(cfg); err != nil {
		b.fail("E-IO", "", 0, "%v", err)
		return
	}
	for _, w := range vault.Warnings {
		b.warn(w)
	}

	for _, n := range vault.Notes {
		if n.Published {
			ns := &noteState{n: n}
			b.notes[n.Path] = ns
			b.order = append(b.order, ns)
		}
	}
	b.parseNotes()
	b.dates()
	b.selectHome()
	if len(b.errors) > 0 {
		return
	}
	b.makeFolders()
	b.findBases()
	b.assignURLs()
	if len(b.errors) > 0 {
		return
	}
	b.makeIndex()
	if b.in.LFS != nil && !b.fetchLFSAttachments() {
		return
	}
	for _, a := range vault.Attachments {
		b.attAbs[a.Path] = a.Abs
	}
	b.renderNotes()
	b.renderBasePages()
	site := b.makeSite()
	b.writeOutput(res, site, themeDir)
}

// parseNotes parses all published notes in parallel.
func (b *builder) parseNotes() {
	parallel(len(b.order), func(i int) {
		ns := b.order[i]
		ns.doc = b.engine.Parse(ns.n.Body, ns.n.Props.Title, ns.n.BodyLine-1)
		ns.docHash = hashDoc(ns.n.Path, ns.n.Props.Title, ns.n.BodyLine, ns.n.Body)
	})
	for _, ns := range b.order {
		if ns.doc.Unsupported > 0 && b.cfg.UnsupportedBlocks == "hide" {
			b.warn(Diagnostic{Code: "W-UNSUPPORTED", Path: ns.n.Path,
				Message: fmt.Sprintf("%d plugin code blocks (Dataview, Tasks, query) are not shown (HTML-2)", ns.doc.Unsupported)})
		}
		if ns.doc.BaseBlocks > 0 && !b.cfg.Features["bases"] {
			b.warn(Diagnostic{Code: "W-UNSUPPORTED", Path: ns.n.Path,
				Message: fmt.Sprintf("%d base blocks are not shown: features.bases is false (BASE-5)", ns.doc.BaseBlocks)})
		}
	}
}

func (b *builder) dates() {
	for _, ns := range b.order {
		p := ns.n.Props
		ns.created, ns.updated = p.Created, p.Updated
		if b.in.Dates != nil && (ns.created.IsZero() || ns.updated.IsZero()) {
			c, u := b.in.Dates(ns.n.Path)
			if ns.created.IsZero() {
				ns.created = c
			}
			if ns.updated.IsZero() {
				ns.updated = u
			}
		}
	}
}

// selectHome applies HOME-1 and HOME-2.
func (b *builder) selectHome() {
	if b.cfg.Home != "" {
		ns := b.notes[b.cfg.Home]
		if ns == nil {
			b.fail("E-HOME", b.cfg.Home, 0, "the configured home note does not exist or is not published (HOME-2)")
			return
		}
		b.home = ns
	} else {
		for _, name := range []string{"index.md", "README.md", "Home.md"} {
			for _, ns := range b.order {
				if strings.EqualFold(ns.n.Rel, name) {
					b.home = ns
					break
				}
			}
			if b.home != nil {
				break
			}
		}
	}
	if b.home != nil {
		b.home.home = true
	}
}

func (b *builder) folderFor(rel string) *folderState {
	if rel == "." {
		rel = ""
	}
	if f, ok := b.folders[rel]; ok {
		return f
	}
	f := &folderState{rel: rel}
	b.folders[rel] = f
	if rel != "" {
		f.parent = b.folderFor(dirOf(rel))
		f.parent.folders = append(f.parent.folders, f)
	}
	return f
}

// makeFolders makes the folder tree (FOLD-1) and finds the folder notes (FOLD-2).
func (b *builder) makeFolders() {
	b.root = b.folderFor("")
	for _, ns := range b.order {
		ns.folder = b.folderFor(dirOf(ns.n.Rel))
	}
	byRel := map[string]*noteState{}
	for _, ns := range b.order {
		byRel[ns.n.Rel] = ns
	}
	var rels []string
	for rel := range b.folders {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	for _, rel := range rels {
		f := b.folders[rel]
		if rel == "" {
			continue
		}
		name := path.Base(rel)
		for _, cand := range []string{rel + "/index.md", rel + "/" + name + ".md", rel + ".md"} {
			if ns := byRel[cand]; ns != nil && !ns.home && ns.folderNote == nil {
				f.note = ns
				ns.folderNote = f
				break
			}
		}
	}
	if b.home != nil {
		b.root.note = b.home
	}
	for _, ns := range b.order {
		if ns.folderNote != nil || ns.home {
			continue
		}
		ns.folder.notes = append(ns.folder.notes, ns)
	}
}

func (b *builder) tagsPrefix() string { return "/" + b.cfg.TagsPath + "/" }

func (b *builder) graphPrefix() string { return "/" + b.cfg.GraphPath + "/" }

func (b *builder) tagURL(name string) string {
	var segs []string
	for _, s := range strings.Split(strings.Trim(name, "/"), "/") {
		if s != "" {
			segs = append(segs, slug.Segment(s, true))
		}
	}
	return b.tagsPrefix() + strings.Join(segs, "/") + "/"
}

func (b *builder) slugDir(rel string) string {
	if rel == "" || rel == "." {
		return "/"
	}
	var segs []string
	for _, s := range strings.Split(rel, "/") {
		segs = append(segs, slug.Segment(s, b.cfg.Lowercase))
	}
	return "/" + strings.Join(segs, "/") + "/"
}

func (b *builder) noteSlugURL(rel string) string {
	dir := b.slugDir(dirOf(rel))
	base := path.Base(rel)
	base = base[:len(base)-len(path.Ext(base))]
	return dir + slug.Segment(base, b.cfg.Lowercase) + "/"
}

func (b *builder) attachmentSlugURL(rel string) string {
	dir := b.slugDir(dirOf(rel))
	base := path.Base(rel)
	ext := strings.ToLower(path.Ext(base))
	name := base[:len(base)-len(ext)]
	return dir + slug.Segment(name, b.cfg.Lowercase) + ext
}

func permalinkURL(p string) (string, bool) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", false
	}
	c := path.Clean("/" + strings.Trim(p, "/"))
	if strings.Contains(p, "..") || strings.Contains(p, "://") {
		return "", false
	}
	if c == "/" {
		return "/", true
	}
	return c + "/", true
}

type claim struct {
	sortKey string
	url     string
	page    bool
	label   string // file for messages
	set     func(string)
}

// assignURLs gives each page and attachment a URL (section 11) and
// applies the conflict rules (URL-4, URL-5).
func (b *builder) assignURLs() {
	var claims []*claim
	for rel, f := range b.folders {
		f := f
		if rel == "" {
			f.url = "/"
			continue
		}
		claims = append(claims, &claim{sortKey: rel, url: b.slugDir(rel), page: true, label: rel + "/",
			set: func(u string) { f.url = u }})
	}
	for _, ns := range b.order {
		ns := ns
		ns.slugURL = b.noteSlugURL(ns.n.Rel)
		if ns.home || ns.folderNote != nil {
			continue
		}
		u := ns.slugURL
		if p, ok := permalinkURL(ns.n.Props.Permalink); ok {
			u = p
		} else if ns.n.Props.Permalink != "" {
			b.warn(Diagnostic{Code: "W-PROPERTY", Path: ns.n.Path, Message: fmt.Sprintf("permalink %q is not a valid path: semiotics ignores it", ns.n.Props.Permalink)})
		}
		claims = append(claims, &claim{sortKey: ns.n.Rel, url: u, page: true, label: ns.n.Path,
			set: func(u string) { ns.url = u }})
	}
	for _, a := range b.vault.Attachments {
		a := a
		claims = append(claims, &claim{sortKey: a.Rel, url: b.attachmentSlugURL(a.Rel), label: a.Path,
			set: func(u string) { b.attURL[a.Path] = u }})
	}
	for _, st := range b.baseOrder {
		st := st
		if !st.referenced {
			continue // BASE-4
		}
		claims = append(claims, &claim{sortKey: st.f.Rel, url: b.noteSlugURL(st.f.Rel), page: true, label: st.f.Path,
			set: func(u string) { st.url = u }})
	}
	sort.SliceStable(claims, func(i, j int) bool { return claims[i].sortKey < claims[j].sortKey })

	files := map[string]string{"index.html": "home page"}
	dirs := map[string]bool{}
	fileOf := func(c *claim, u string) string {
		f := strings.TrimPrefix(u, "/")
		if c.page {
			f += "index.html"
		}
		return f
	}
	conflict := func(f string) bool {
		if _, ok := files[f]; ok || dirs[f] {
			return true
		}
		for d := path.Dir(f); d != "." && d != "/"; d = path.Dir(d) {
			if _, ok := files[d]; ok {
				return true
			}
		}
		return false
	}
	reserved := []string{"/_theme/", "/_semiotics/", b.tagsPrefix()}
	if b.cfg.Features["graph"] {
		reserved = append(reserved, b.graphPrefix())
	}
	reservedFiles := map[string]bool{"/feed.xml": true, "/sitemap.xml": true, "/robots.txt": true, "/404.html": true, "/index.html": true}
	for _, c := range claims {
		bad := reservedFiles[c.url]
		for _, r := range reserved {
			if strings.HasPrefix(c.url, r) || c.url+"/" == r {
				bad = true
			}
		}
		if bad {
			fix := "rename the file or the folder"
			if strings.HasPrefix(c.url, b.tagsPrefix()) {
				fix += ", or set urls.tags_path in semiotics.yml"
			}
			if b.cfg.Features["graph"] && strings.HasPrefix(c.url+"/", b.graphPrefix()) {
				fix += ", or set graph.path or features.graph: false in semiotics.yml"
			}
			b.fail("E-ROUTE", c.label, 0, "the URL %s is reserved (URL-4): %s", c.url, fix)
			continue
		}
		u := c.url
		for n := 2; conflict(fileOf(c, u)); n++ {
			u = suffixURL(c.url, n, c.page)
		}
		if u != c.url {
			b.warn(Diagnostic{Code: "W-SLUG-COLLISION", Path: c.label,
				Message: fmt.Sprintf("the URL %s is used by another file: semiotics uses %s (URL-5)", c.url, u)})
		}
		f := fileOf(c, u)
		files[f] = c.label
		for d := path.Dir(f); d != "." && d != "/"; d = path.Dir(d) {
			dirs[d] = true
		}
		c.set(u)
	}
	if b.home != nil {
		b.home.url = "/"
		if _, used := files[strings.TrimPrefix(b.home.slugURL, "/")+"index.html"]; !used && b.home.slugURL != "/" {
			b.redirects[b.home.slugURL] = "/" // URL-7
		}
	}
	for rel, f := range b.folders {
		if f.note != nil && rel != "" {
			f.note.url = f.url
		}
	}
	// redirect_from (URL-7).
	for _, ns := range b.order {
		for _, from := range ns.n.Props.RedirectFrom {
			p := "/" + strings.TrimPrefix(path.Clean("/"+strings.TrimSpace(from)), "/")
			if strings.Contains(from, "..") || strings.Contains(from, "://") || p == "/" {
				b.warn(Diagnostic{Code: "W-PROPERTY", Path: ns.n.Path, Message: fmt.Sprintf("redirect_from %q is not a valid path", from)})
				continue
			}
			key := strings.TrimSuffix(p, "/")
			if _, used := files[strings.TrimPrefix(key, "/")+"/index.html"]; used {
				b.warn(Diagnostic{Code: "W-PROPERTY", Path: ns.n.Path, Message: fmt.Sprintf("redirect_from %q is the URL of a page: semiotics ignores it", from)})
				continue
			}
			b.redirects[key+"/"] = ns.url
			b.redirects[key] = ns.url
		}
	}
}

func suffixURL(u string, n int, page bool) string {
	if page {
		return strings.TrimSuffix(u, "/") + "-" + fmt.Sprint(n) + "/"
	}
	ext := path.Ext(u)
	return strings.TrimSuffix(u, ext) + "-" + fmt.Sprint(n) + ext
}

func (b *builder) makeIndex() {
	b.idx = newIndex()
	for _, n := range b.vault.Notes {
		e := &entry{rel: n.Rel, key: n.Path, note: true, title: n.Props.Title}
		if ns := b.notes[n.Path]; ns != nil {
			e.published = true
			e.url = ns.url
		}
		b.idx.add(e, n.Props.Aliases)
	}
	for _, rel := range b.vault.Hidden {
		key := rel
		if b.cfg.ContentRoot != "." {
			key = b.cfg.ContentRoot + "/" + rel
		}
		b.idx.add(&entry{rel: rel, key: key, note: true}, nil)
	}
	for _, a := range b.vault.Attachments {
		b.idx.add(&entry{rel: a.Rel, key: a.Path, published: true, url: b.attURL[a.Path], title: path.Base(a.Rel)}, nil)
	}
	// Base files (BASE-3). With features.bases: false they are not
	// published, and Resolve gives the output of BASE-5.
	for _, f := range b.vault.Bases {
		e := &entry{rel: f.Rel, key: f.Path, base: true, title: path.Base(f.Rel)}
		if st := b.bases[f.Path]; st != nil {
			e.published = true
			e.url = st.url
		}
		b.idx.add(e, nil)
	}
}

// ---- markdown.Host ----

func (b *builder) Resolve(from string, kind markdown.LinkKind, target string) markdown.Resolution {
	e, amb := b.idx.resolve(from, kind, target)
	if e == nil {
		lower := strings.ToLower(target)
		unsupported := strings.HasSuffix(lower, ".canvas") || strings.HasSuffix(lower, ".excalidraw") || strings.HasSuffix(lower, ".excalidraw.md")
		return markdown.Resolution{Missing: !unsupported, Unsupported: unsupported}
	}
	if e.base {
		// BASE-3 to BASE-5.
		r := markdown.Resolution{Key: e.key, IsBase: true, Title: e.title, Ambiguous: amb}
		switch {
		case !e.published:
			r.Unsupported = kind == markdown.LinkEmbed
		case kind == markdown.LinkEmbed:
			r.OK, r.URL = true, e.url
		case e.url != "":
			r.OK, r.URL = true, e.url
		}
		return r
	}
	r := markdown.Resolution{OK: e.published, URL: e.url, Key: e.key, IsNote: e.note, Title: e.title, Ambiguous: amb}
	if e.published && !e.note {
		b.mu.Lock()
		b.referenced[e.key] = true
		b.mu.Unlock()
	}
	return r
}

func (b *builder) Doc(key string) *markdown.Doc {
	if ns := b.notes[key]; ns != nil {
		return ns.doc
	}
	return nil
}

func (b *builder) Warn(from string, line int, code, msg string) {
	b.warn(Diagnostic{Code: code, Path: from, Line: line, Message: msg})
}

func (b *builder) Debug(from string, line int, msg string) {
	b.log.Debug(msg, "path", from, "line", line)
}

func (b *builder) TagURL(name string) string { return b.tagURL(name) }

func (b *builder) ImageSize(key string) (int, int, bool) {
	b.mu.Lock()
	if s, ok := b.imgSizes[key]; ok {
		b.mu.Unlock()
		return s[0], s[1], s[0] > 0
	}
	b.mu.Unlock()
	// EMB-3: the size from the file header, as the browser shows it.
	w, h := 0, 0
	if imagesize.Supported(key) {
		// A pointer file without an object has no image size.
		file := b.attAbs[key]
		if file == "" {
			file = filepath.Join(b.in.RepoRoot, filepath.FromSlash(key))
		}
		if s, ok := imagesize.File(file); ok {
			w, h = s.Width, s.Height
		}
	}
	b.mu.Lock()
	b.imgSizes[key] = [2]int{w, h}
	b.mu.Unlock()
	return w, h, w > 0
}

// renderNotes renders all published notes in parallel.
func (b *builder) renderNotes() {
	if b.in.RenderCache == nil {
		parallel(len(b.order), func(i int) {
			ns := b.order[i]
			ns.html = b.engine.Render(ns.doc, b, markdown.RenderOptions{From: ns.n.Path})
		})
		b.notesRendered = len(b.order)
		return
	}
	key := b.cacheKey()
	var mu sync.Mutex
	parallel(len(b.order), func(i int) {
		cached := b.renderCached(b.order[i], key)
		mu.Lock()
		if cached {
			b.notesCached++
		} else {
			b.notesRendered++
		}
		mu.Unlock()
	})
}

func parallel(n int, fn func(i int)) {
	workers := runtime.GOMAXPROCS(0)
	if workers > n {
		workers = n
	}
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				fn(i)
			}
		}()
	}
	for i := 0; i < n; i++ {
		next <- i
	}
	close(next)
	wg.Wait()
}

// buildInfo returns the build info for templates and the manifest.
func (b *builder) buildInfo() model.BuildInfo {
	return model.BuildInfo{ID: b.in.BuildID, Commit: b.in.Commit, Time: b.now, Version: version.Version}
}
