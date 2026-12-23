package build

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/loganrf/semiotics/internal/markdown"
	"github.com/loganrf/semiotics/internal/slug"
	"golang.org/x/text/unicode/norm"
)

// entry is one file that a link can resolve to.
type entry struct {
	rel       string // relative to the content root
	key       string // repository path
	note      bool
	base      bool // a base file (section 12.8)
	published bool
	url       string
	title     string
}

// index resolves link targets (spec section 10.3).
type index struct {
	byPath  map[string][]*entry // folded rel path
	byBase  map[string][]*entry // folded base name
	byAlias map[string][]*entry // folded alias (notes only)
	byKey   map[string]*entry
}

func newIndex() *index {
	return &index{
		byPath:  map[string][]*entry{},
		byBase:  map[string][]*entry{},
		byAlias: map[string][]*entry{},
		byKey:   map[string]*entry{},
	}
}

func (x *index) add(e *entry, aliases []string) {
	fp := slug.Fold(e.rel)
	x.byPath[fp] = append(x.byPath[fp], e)
	fb := slug.Fold(path.Base(e.rel))
	x.byBase[fb] = append(x.byBase[fb], e)
	x.byKey[e.key] = e
	if e.note {
		for _, a := range aliases {
			fa := slug.Fold(strings.TrimSpace(a))
			if fa != "" {
				x.byAlias[fa] = append(x.byAlias[fa], e)
			}
		}
	}
}

func lastSegment(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

// resolve finds the target of a link in the note with repository path from.
// It returns nil if no file agrees, and a message if more than one agrees.
func (x *index) resolve(from string, kind markdown.LinkKind, target string) (*entry, string) {
	src := x.byKey[from]
	if target == "" {
		return src, ""
	}
	t := norm.NFC.String(strings.TrimSpace(strings.ReplaceAll(target, "\\", "/")))
	var cands []string
	if strings.EqualFold(path.Ext(t), ".md") {
		cands = []string{t}
	} else {
		cands = []string{t + ".md"}
		if strings.Contains(lastSegment(t), ".") {
			cands = append(cands, t)
		}
	}
	srcDir := ""
	if src != nil {
		srcDir = path.Dir(src.rel)
		if srcDir == "." {
			srcDir = ""
		}
	}

	exact := func() []*entry {
		var out []*entry
		for _, c := range cands {
			p := strings.TrimPrefix(c, "/")
			if strings.HasPrefix(path.Clean("/"+p), "/..") {
				continue
			}
			out = append(out, x.byPath[slug.Fold(path.Clean(p))]...)
		}
		return out
	}
	relative := func() []*entry {
		var out []*entry
		for _, c := range cands {
			if strings.HasPrefix(c, "/") {
				continue
			}
			p := path.Clean(path.Join(srcDir, c))
			if p == ".." || strings.HasPrefix(p, "../") { // LINK-5
				continue
			}
			out = append(out, x.byPath[slug.Fold(p)]...)
		}
		return out
	}
	suffix := func() []*entry {
		var out []*entry
		for _, c := range cands {
			c = strings.TrimPrefix(c, "/")
			if strings.Contains(c, "..") {
				continue
			}
			fc := slug.Fold(c)
			for _, e := range x.byBase[slug.Fold(path.Base(c))] {
				fr := slug.Fold(e.rel)
				if fr == fc || strings.HasSuffix(fr, "/"+fc) {
					out = append(out, e)
				}
			}
		}
		return out
	}
	alias := func() []*entry { return x.byAlias[slug.Fold(t)] }

	var steps []func() []*entry
	switch kind {
	case markdown.LinkMarkdown, markdown.LinkImage:
		steps = []func() []*entry{relative, exact, suffix}
	default:
		steps = []func() []*entry{exact, relative, suffix, alias}
	}
	for _, step := range steps {
		found := dedupe(step())
		if len(found) == 0 {
			continue
		}
		// A note has priority over an attachment.
		var notes []*entry
		for _, e := range found {
			if e.note {
				notes = append(notes, e)
			}
		}
		if len(notes) > 0 {
			found = notes
		}
		if len(found) == 1 {
			return found[0], ""
		}
		best := pick(found, srcDir)
		var names []string
		for _, e := range found {
			names = append(names, e.rel)
		}
		sort.Strings(names)
		return best, fmt.Sprintf("%q agrees with %d files (%s): semiotics selected %s",
			target, len(found), strings.Join(names, ", "), best.rel)
	}
	return nil, ""
}

func dedupe(in []*entry) []*entry {
	seen := map[*entry]bool{}
	var out []*entry
	for _, e := range in {
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	return out
}

// pick applies the selection rules of section 10.3.
func pick(found []*entry, srcDir string) *entry {
	sort.SliceStable(found, func(i, j int) bool {
		a, b := found[i], found[j]
		ad, bd := dirOf(a.rel) == srcDir, dirOf(b.rel) == srcDir
		if ad != bd {
			return ad
		}
		as, bs := strings.Count(a.rel, "/"), strings.Count(b.rel, "/")
		if as != bs {
			return as < bs
		}
		if la, lb := utf8.RuneCountInString(a.rel), utf8.RuneCountInString(b.rel); la != lb {
			return la < lb
		}
		return a.rel < b.rel
	})
	return found[0]
}

func dirOf(rel string) string {
	d := path.Dir(rel)
	if d == "." {
		return ""
	}
	return d
}
