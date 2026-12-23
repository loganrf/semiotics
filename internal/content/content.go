// Package content selects the files to publish (spec section 9): it scans the
// content root, applies the exclusions, reads frontmatter, and applies the
// publish rules.
package content

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
	"github.com/loganrf/semiotics/internal/config"
	"github.com/loganrf/semiotics/internal/lfs"
)

// Limits of section 14.6.
const (
	MaxNoteSize        = 5 << 20
	MaxAttachmentSize  = 100 << 20
	MaxFrontmatterSize = 64 << 10
)

// Warning is a build warning (section 14.5).
type Warning struct {
	Code    string `json:"code"`
	Path    string `json:"path,omitempty"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

func (w Warning) String() string {
	loc := w.Path
	if w.Line > 0 {
		loc = fmt.Sprintf("%s:%d", w.Path, w.Line)
	}
	if loc == "" {
		return w.Code + ": " + w.Message
	}
	return fmt.Sprintf("%s %s: %s", w.Code, loc, w.Message)
}

// File is a file in the content root.
type File struct {
	Path string // repository-relative, slash-separated
	Rel  string // relative to the content root
	Abs  string
	Size int64
	// LFS is set if the file is a Git LFS pointer and ScanOptions.LFS is
	// true. Abs is the pointer until the build gets the object (LFS-1).
	LFS *lfs.Pointer
}

// Note is a Markdown file.
type Note struct {
	File
	Body      []byte // the text after the frontmatter
	BodyLine  int    // file line number of the first body line
	FM        map[string]any
	FMValid   bool
	Props     Props
	Published bool
}

// Vault is the result of a scan.
type Vault struct {
	Notes       []*Note // published and not published, sorted by path
	Attachments []*File // not excluded, sorted by path
	// Hidden are notes that publish.exclude excludes. semiotics knows only
	// their paths, so that links to them give the same output as links to
	// notes that are not published (LINK-6, LINK-7).
	Hidden []string
	// Bases are the base files (section 12.8) that section 9.1 and
	// publish.exclude do not exclude, sorted by path. A base file is never
	// an attachment and is never copied to the build output (BASE-1).
	Bases    []*File
	Warnings []Warning
}

// IsBasePath tells if a path is a base file (section 12.8).
func IsBasePath(p string) bool {
	return strings.EqualFold(path.Ext(p), ".base")
}

// Matcher matches repository-relative paths with gitignore patterns.
type Matcher struct{ m gitignore.Matcher }

// NewMatcher makes a matcher from gitignore patterns.
func NewMatcher(patterns []string) *Matcher {
	var ps []gitignore.Pattern
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" || strings.HasPrefix(p, "#") {
			continue
		}
		ps = append(ps, gitignore.ParsePattern(p, nil))
	}
	if len(ps) == 0 {
		return &Matcher{}
	}
	return &Matcher{m: gitignore.NewMatcher(ps)}
}

// Match tells if a repository-relative path matches.
func (m *Matcher) Match(p string, isDir bool) bool {
	if m == nil || m.m == nil {
		return false
	}
	return m.m.Match(strings.Split(p, "/"), isDir)
}

// IsNotePath tells if a path is a note.
func IsNotePath(p string) bool {
	return strings.EqualFold(path.Ext(p), ".md")
}

// ScanOptions change the scan.
type ScanOptions struct {
	// LFS keeps Git LFS pointer files, with File.LFS set (section 7.5).
	// False: a pointer file is not published (SYNC-9).
	LFS bool
}

// Scan reads the content root of the repository at repoRoot.
// themeRel is the repository-relative theme folder, or empty.
func Scan(repoRoot string, cfg *config.Site, themeRel string, opts ...ScanOptions) (*Vault, error) {
	var opt ScanOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	v := &Vault{}
	rootAbs := filepath.Join(repoRoot, filepath.FromSlash(cfg.ContentRoot))
	st, err := os.Stat(rootAbs)
	if err != nil || !st.IsDir() {
		return nil, fmt.Errorf("content root %q does not exist or is not a folder", cfg.ContentRoot)
	}
	if _, err := os.Lstat(filepath.Join(repoRoot, ".gitmodules")); err == nil {
		v.Warnings = append(v.Warnings, Warning{Code: "W-SUBMODULE", Path: ".gitmodules",
			Message: "the repository has Git submodules: semiotics does not fetch them in v1"})
	}
	exclude := NewMatcher(cfg.PublishExclude)
	customCSS := cfg.CustomCSS

	err = filepath.WalkDir(rootAbs, func(abs string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relRepo, _ := filepath.Rel(repoRoot, abs)
		relRepo = filepath.ToSlash(relRepo)
		relRoot, _ := filepath.Rel(rootAbs, abs)
		relRoot = filepath.ToSlash(relRoot)
		if abs == rootAbs {
			return nil
		}
		name := d.Name()
		// Section 9.1: names that start with "." (.git, .obsidian, .trash).
		if strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			v.Warnings = append(v.Warnings, Warning{Code: "W-SYMLINK", Path: relRepo,
				Message: "symbolic link skipped (SEC-2)"})
			return nil
		}
		if d.IsDir() {
			if themeRel != "" && (relRepo == themeRel) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if relRepo == config.SiteFile || relRepo == customCSS {
			return nil
		}
		lower := strings.ToLower(name)
		if strings.HasSuffix(lower, ".canvas") || strings.HasSuffix(lower, ".excalidraw.md") {
			return nil
		}
		isNote := IsNotePath(name)
		if exclude.Match(relRepo, false) {
			if isNote {
				v.Hidden = append(v.Hidden, relRoot)
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		f := File{Path: relRepo, Rel: relRoot, Abs: abs, Size: info.Size()}
		if IsBasePath(name) {
			// BASE-1: not an attachment. The base parser checks the size.
			v.Bases = append(v.Bases, &f)
			return nil
		}
		limit := int64(MaxAttachmentSize)
		if isNote {
			limit = MaxNoteSize
		}
		if f.Size > limit {
			v.Warnings = append(v.Warnings, Warning{Code: "W-FILE-SIZE", Path: relRepo,
				Message: fmt.Sprintf("the file is larger than the limit of %d MiB and is not published", limit>>20)})
			return nil
		}
		if f.Size <= lfs.MaxPointerSize {
			head, err := os.ReadFile(abs)
			if err == nil && lfs.IsPointerPrefix(head) {
				if !opt.LFS {
					v.Warnings = append(v.Warnings, Warning{Code: "W-LFS", Path: relRepo,
						Message: "the file is a Git LFS pointer and is not published (SEMIOTICS_GIT_LFS=off)"})
					return nil
				}
				p, ok := lfs.ParsePointer(head)
				if !ok {
					v.Warnings = append(v.Warnings, Warning{Code: "W-LFS", Path: relRepo,
						Message: "the file is not a valid Git LFS pointer and is not published"})
					return nil
				}
				// LFS-8: check the size before the download.
				if p.Size > limit {
					v.Warnings = append(v.Warnings, Warning{Code: "W-FILE-SIZE", Path: relRepo,
						Message: fmt.Sprintf("the Git LFS object is larger than the limit of %d MiB and is not published", limit>>20)})
					return nil
				}
				f.LFS = &p
			}
		}
		if isNote {
			v.Notes = append(v.Notes, &Note{File: f})
		} else {
			v.Attachments = append(v.Attachments, &f)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(v.Notes, func(i, j int) bool { return v.Notes[i].Path < v.Notes[j].Path })
	sort.Slice(v.Attachments, func(i, j int) bool { return v.Attachments[i].Path < v.Attachments[j].Path })
	sort.Slice(v.Bases, func(i, j int) bool { return v.Bases[i].Path < v.Bases[j].Path })
	sort.Strings(v.Hidden)
	return v, nil
}

// ReadNotes reads each note, parses its frontmatter, and applies the
// publish rules (section 9.2).
func (v *Vault) ReadNotes(cfg *config.Site) error {
	include := NewMatcher(cfg.PublishInclude)
	for _, n := range v.Notes {
		raw, err := os.ReadFile(n.Abs)
		if err != nil {
			return fmt.Errorf("read %s: %w", n.Path, err)
		}
		ws := n.parse(raw, cfg.Timezone)
		v.Warnings = append(v.Warnings, ws...)
		n.Published = publishable(n, cfg.PublishMode, include)
	}
	return nil
}

func publishable(n *Note, mode string, include *Matcher) bool {
	if !n.FMValid || n.Props.PublishInvalid {
		return false // PUB-3, FM-2
	}
	p := n.Props.Publish
	if p != nil && !*p {
		return false
	}
	if mode == "opt-in" {
		return (p != nil && *p) || include.Match(n.Path, false)
	}
	return true
}
