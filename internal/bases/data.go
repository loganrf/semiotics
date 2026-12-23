package bases

import (
	"path"
	"strings"
	"time"
)

// File is one file of the query data (section 12.8.2). The build makes it
// only for published notes and published attachments (BASE-9).
type File struct {
	Path     string // repository path (the key)
	Rel      string // path relative to the content root (file.path)
	Name     string // file.name
	Basename string // file.basename
	Folder   string // file.folder
	Ext      string // file.ext, without the dot
	Size     int64
	Ctime    time.Time // created date (DATE-1), zero if not known
	Mtime    time.Time // updated date (DATE-2), zero if not known
	URL      string
	Title    string
	IsNote   bool
	IsBase   bool
	Tags     []string // without "#", as written
	// Props are the frontmatter values without bases.private_properties
	// (BASE-13). The keys are as written.
	Props     map[string]any
	PropOrder []string
	// Links and Embeds are the links and embeds of the note body, in the
	// order of the text (BASE-10).
	Links  []LinkRef
	Embeds []LinkRef
	// Backlinks are the published notes that link to this file (BASE-11).
	Backlinks []*File
}

// LinkRef is one link of a note. File is nil if the target is not a
// published file (BASE-10).
type LinkRef struct {
	Target  string
	Display string
	File    *File
}

// Dataset is the query data of one build. Rows are the published notes,
// sorted by path (BASE-6, BASE-8).
type Dataset struct {
	Rows []*File
	// Resolve finds the published file for a link target in the file from.
	// It returns nil for a file that does not exist or is not published
	// (BASE-9).
	Resolve func(from *File, target string) *File
	// Hash identifies the query data, for incremental builds (INC-11).
	Hash string
}

// NewFile fills the name fields of a file from its paths.
func NewFile(repoPath, rel string) *File {
	f := &File{Path: repoPath, Rel: rel}
	f.Name = path.Base(rel)
	ext := path.Ext(f.Name)
	f.Ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	f.Basename = strings.TrimSuffix(f.Name, ext)
	f.Folder = path.Dir(rel)
	if f.Folder == "." {
		f.Folder = ""
	}
	f.IsNote = f.Ext == "md"
	f.IsBase = f.Ext == "base"
	return f
}

// prop returns a frontmatter value of the file. Names compare without case,
// as Obsidian property names do.
func (f *File) prop(name string) (any, bool) {
	if f == nil || f.Props == nil {
		return nil, false
	}
	if v, ok := f.Props[name]; ok {
		return v, true
	}
	for k, v := range f.Props {
		if strings.EqualFold(k, name) {
			return v, true
		}
	}
	return nil, false
}

// hasTag applies file.hasTag: a tag also agrees with its nested tags.
func (f *File) hasTag(tag string) bool {
	tag = strings.ToLower(strings.Trim(strings.TrimPrefix(strings.TrimSpace(tag), "#"), "/"))
	if tag == "" {
		return false
	}
	for _, t := range f.Tags {
		t = strings.ToLower(strings.Trim(strings.TrimPrefix(t, "#"), "/"))
		if t == tag || strings.HasPrefix(t, tag+"/") {
			return true
		}
	}
	return false
}

// inFolder applies file.inFolder: the folder or a folder below it.
func (f *File) inFolder(folder string) bool {
	folder = strings.Trim(strings.TrimSpace(strings.ReplaceAll(folder, "\\", "/")), "/")
	if folder == "" {
		return true
	}
	ff := strings.ToLower(f.Folder)
	fl := strings.ToLower(folder)
	return ff == fl || strings.HasPrefix(ff, fl+"/")
}
