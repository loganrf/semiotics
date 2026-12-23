package build

import (
	"bytes"
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/loganrf/semiotics/internal/markdown"
	"github.com/loganrf/semiotics/internal/version"
)

// RenderCache keeps the renders of note bodies between builds (section 14.7).
type RenderCache interface {
	// Get returns the entry with the name, or nil if there is none.
	Get(name string) (*CacheEntry, error)
	// Put keeps an entry.
	Put(name string, e *CacheEntry) error
	// Keep deletes all entries that are not in names (INC-8).
	Keep(names map[string]bool) error
}

// CacheEntry is the HTML of one note body, and a record of each lookup that
// the render did (INC-2).
type CacheEntry struct {
	Ops  []CacheOp
	HTML []byte
}

// Kinds of CacheOp.
const (
	opResolve = 'r'
	opDoc     = 'd'
	opWarn    = 'w'
	opTag     = 't'
	opImage   = 'i'
	opBase    = 'b'
)

// CacheOp is one lookup of a render, with its result.
type CacheOp struct {
	Kind     byte
	From     string
	LinkKind markdown.LinkKind
	Target   string // link target, doc key, tag name, or image key
	Res      markdown.Resolution
	Str      string // doc hash or tag URL
	W, H     int
	OK       bool
	Line     int
	Code     string
	Msg      string
	// Refs are the attachments that a base output uses (BASE-16).
	Refs []string
}

// recHost records the lookups of one render.
type recHost struct {
	b   *builder
	ops []CacheOp
}

func (h *recHost) Resolve(from string, kind markdown.LinkKind, target string) markdown.Resolution {
	r := h.b.Resolve(from, kind, target)
	h.ops = append(h.ops, CacheOp{Kind: opResolve, From: from, LinkKind: kind, Target: target, Res: r})
	return r
}

func (h *recHost) Doc(key string) *markdown.Doc {
	h.ops = append(h.ops, CacheOp{Kind: opDoc, Target: key, Str: h.b.docHash(key)})
	return h.b.Doc(key)
}

func (h *recHost) Warn(from string, line int, code, msg string) {
	h.b.Warn(from, line, code, msg)
	h.ops = append(h.ops, CacheOp{Kind: opWarn, From: from, Line: line, Code: code, Msg: msg})
}

func (h *recHost) Debug(from string, line int, msg string) { h.b.Debug(from, line, msg) }

func (h *recHost) TagURL(name string) string {
	u := h.b.TagURL(name)
	h.ops = append(h.ops, CacheOp{Kind: opTag, Target: name, Str: u})
	return u
}

func (h *recHost) ImageSize(key string) (int, int, bool) {
	w, hh, ok := h.b.ImageSize(key)
	h.ops = append(h.ops, CacheOp{Kind: opImage, Target: key, W: w, H: hh, OK: ok})
	return w, hh, ok
}

func (h *recHost) Base(req markdown.BaseRequest) []byte {
	out, refs, usedNow := h.b.renderBase(req, h)
	src := sourceHash(req.Source)
	h.ops = append(h.ops, CacheOp{Kind: opBase, From: req.From, Target: req.Key, Msg: req.View, Line: req.Seq,
		Code: src, OK: usedNow, Refs: refs, Str: h.b.baseKey(req.From, req.Key, src, req.View, req.Seq)})
	return out
}

// replay does the lookups of a cache entry again with the new link index
// (INC-3). It returns false at the first result that changed. The render
// is deterministic, so the lookups before that point are the same as in a
// new render, and their side effects (for example, referenced attachments)
// are correct. The warnings of the entry are written only if all results
// are the same.
func (b *builder) replay(e *CacheEntry) bool {
	for _, op := range e.Ops {
		switch op.Kind {
		case opResolve:
			if b.Resolve(op.From, op.LinkKind, op.Target) != op.Res {
				return false
			}
		case opDoc:
			if b.docHash(op.Target) != op.Str {
				return false
			}
		case opTag:
			if b.TagURL(op.Target) != op.Str {
				return false
			}
		case opImage:
			w, h, ok := b.ImageSize(op.Target)
			if w != op.W || h != op.H || ok != op.OK {
				return false
			}
		case opBase:
			// INC-11, INC-12: the query data, the base source, and the
			// build time.
			if op.OK || b.baseKey(op.From, op.Target, op.Code, op.Msg, op.Line) != op.Str {
				return false
			}
			b.mu.Lock()
			for _, k := range op.Refs {
				b.referenced[k] = true
			}
			b.mu.Unlock()
		case opWarn:
		default:
			return false
		}
	}
	for _, op := range e.Ops {
		if op.Kind == opWarn {
			b.Warn(op.From, op.Line, op.Code, op.Msg)
		}
	}
	return true
}

// docHash identifies the parsed body of a published note: the inputs of
// markdown.Engine.Parse. It is empty for a key that is not a published note.
func (b *builder) docHash(key string) string {
	if ns := b.notes[key]; ns != nil {
		return ns.docHash
	}
	return ""
}

func hashDoc(path, title string, line int, body []byte) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%d\x00", path, title, line)
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

// cacheKey changes when an input changes that the lookups do not record
// (INC-3): the semiotics version, semiotics.yml, and the environment
// variables that change the output.
func (b *builder) cacheKey() string {
	h := sha256.New()
	cfg, _ := json.Marshal(b.cfg)
	env := b.in.Env
	fmt.Fprintf(h, "v3\x00%s\x00%s\x00%s\x00%s\x00", version.Version, cfg, env.Domain, env.Scheme)
	return hex.EncodeToString(h.Sum(nil))
}

func cacheName(key, path, docHash string) string {
	s := sha256.Sum256([]byte(key + "\x00" + path + "\x00" + docHash))
	return hex.EncodeToString(s[:])
}

// renderCached renders the note, or uses the cache entry (section 14.7).
// It returns true if the entry was used.
func (b *builder) renderCached(ns *noteState, key string) bool {
	cache := b.in.RenderCache
	name := cacheName(key, ns.n.Path, ns.docHash)
	b.mu.Lock()
	b.cacheUsed[name] = true
	b.mu.Unlock()
	if !b.in.FullBuild {
		e, err := cache.Get(name)
		if err != nil {
			b.cacheErr.Do(func() {
				b.log.Warn("cannot read the render cache: semiotics renders the notes again (INC-7)", "err", err)
			})
		}
		if e != nil && b.replay(e) {
			ns.html = e.HTML
			return true
		}
	}
	h := &recHost{b: b}
	ns.html = b.engine.Render(ns.doc, h, markdown.RenderOptions{From: ns.n.Path})
	if err := cache.Put(name, &CacheEntry{Ops: h.ops, HTML: ns.html}); err != nil {
		b.cacheErr.Do(func() { b.log.Warn("cannot write the render cache", "err", err) })
	}
	return false
}

// DirCache keeps the render cache in a folder, one file for each entry.
type DirCache struct{ Dir string }

func (c *DirCache) path(name string) string { return filepath.Join(c.Dir, name[:2], name) }

// Get reads an entry.
func (c *DirCache) Get(name string) (*CacheEntry, error) {
	data, err := os.ReadFile(c.path(name))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	e := &CacheEntry{}
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(e); err != nil {
		os.Remove(c.path(name))
		return nil, fmt.Errorf("cache entry %s: %w", name[:12], err)
	}
	return e, nil
}

// Put writes an entry.
func (c *DirCache) Put(name string, e *CacheEntry) error {
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(e); err != nil {
		return err
	}
	p := c.path(name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Keep deletes the entries that are not in names.
func (c *DirCache) Keep(names map[string]bool) error {
	return filepath.WalkDir(c.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.Type().IsRegular() && (!names[d.Name()] || strings.HasSuffix(d.Name(), ".tmp")) {
			os.Remove(p)
		}
		return nil
	})
}

// MemCache keeps the render cache in memory (INC-9).
type MemCache struct {
	mu sync.Mutex
	m  map[string]*CacheEntry
}

// Get returns an entry.
func (c *MemCache) Get(name string) (*CacheEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[name], nil
}

// Put keeps an entry.
func (c *MemCache) Put(name string, e *CacheEntry) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]*CacheEntry{}
	}
	c.m[name] = e
	return nil
}

// Keep deletes the entries that are not in names.
func (c *MemCache) Keep(names map[string]bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.m {
		if !names[k] {
			delete(c.m, k)
		}
	}
	return nil
}
