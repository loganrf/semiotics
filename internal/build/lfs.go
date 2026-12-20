package build

import (
	"context"
	"sort"

	"github.com/loganrf/semiotics/internal/content"
	"github.com/loganrf/semiotics/internal/lfs"
	"github.com/loganrf/semiotics/internal/markdown"
)

// fetchLFS gets the Git LFS objects of files (section 7.5). A file with an
// object gets the path of the object in Abs. A file without an object is in
// lfsFailed, with the warning W-LFS. It returns false after E-LFS.
func (b *builder) fetchLFS(files []*content.File) bool {
	var ptrs []lfs.Pointer
	var todo []*content.File
	for _, f := range files {
		if f.LFS == nil || b.lfsDone[f.Path] || b.lfsFailed[f.Path] {
			continue
		}
		ptrs = append(ptrs, *f.LFS)
		todo = append(todo, f)
	}
	if len(todo) == 0 {
		return true
	}
	ctx := b.in.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := b.in.LFS.Get(ctx, ptrs)
	if err != nil {
		// LFS-10: the live build does not change, and semiotics tries again.
		b.fail("E-LFS", "", 0, "%s", err.Error())
		return false
	}
	b.lfsDownloaded += res.Downloaded
	for _, f := range todo {
		if p, ok := res.Paths[f.LFS.OID]; ok {
			f.Abs = p
			f.Size = f.LFS.Size
			b.lfsDone[f.Path] = true
			b.lfsUsed[f.LFS.OID] = true
			continue
		}
		msg := res.Problems[f.LFS.OID]
		if msg == "" {
			msg = "semiotics cannot get the Git LFS object"
		}
		b.lfsFailed[f.Path] = true
		b.warn(Diagnostic{Code: "W-LFS", Path: f.Path, Message: msg + ": the file is not published"})
	}
	return true
}

// fetchLFSNotes gets the objects of notes that are LFS pointers. semiotics
// must read a note to apply the publish rules, so it gets all of them.
func (b *builder) fetchLFSNotes() bool {
	var files []*content.File
	for _, n := range b.vault.Notes {
		if n.LFS != nil {
			files = append(files, &n.File)
		}
	}
	if !b.fetchLFS(files) {
		return false
	}
	if len(b.lfsFailed) > 0 {
		kept := b.vault.Notes[:0]
		for _, n := range b.vault.Notes {
			if !b.lfsFailed[n.Path] {
				kept = append(kept, n)
			}
		}
		b.vault.Notes = kept
	}
	return true
}

// fetchLFSAttachments gets the objects of the attachments that the
// published notes use (LFS-1), before the render reads image sizes.
func (b *builder) fetchLFSAttachments() bool {
	need := map[string]bool{}
	all := b.cfg.PublishAttachments == "all"
	addEntry := func(e *entry) {
		if e != nil && !e.note {
			need[e.key] = true
		}
	}
	if !all {
		for _, ns := range b.order {
			for _, l := range ns.doc.Links {
				e, _ := b.idx.resolve(ns.n.Path, l.Kind, l.Target)
				addEntry(e)
			}
			if img := imageTarget(ns.n.Props.Image); img != "" {
				e, _ := b.idx.resolve(ns.n.Path, markdown.LinkImage, img)
				addEntry(e)
			}
		}
		if img := imageTarget(b.cfg.Image); img != "" {
			addEntry(b.idx.byKey[img])
		}
	}
	var files []*content.File
	for _, a := range b.vault.Attachments {
		if a.LFS != nil && (all || need[a.Path]) {
			files = append(files, a)
		}
	}
	if !b.fetchLFS(files) {
		return false
	}
	b.unpublishFailedLFS()
	return true
}

// fetchLFSReferenced gets the objects of referenced attachments that the
// first pass did not find. It runs after the render.
func (b *builder) fetchLFSReferenced() bool {
	var files []*content.File
	for _, a := range b.vault.Attachments {
		if a.LFS != nil && (b.cfg.PublishAttachments == "all" || b.referenced[a.Path]) {
			files = append(files, a)
		}
	}
	return b.fetchLFS(files)
}

// unpublishFailedLFS makes links to a file without an object the same as
// links to a file that is not published.
func (b *builder) unpublishFailedLFS() {
	for p := range b.lfsFailed {
		if e := b.idx.byKey[p]; e != nil {
			e.published = false
		}
	}
}

// LFSObjects returns the OIDs that the build used, sorted.
func (b *builder) lfsObjects() []string {
	out := make([]string, 0, len(b.lfsUsed))
	for oid := range b.lfsUsed {
		out = append(out, oid)
	}
	sort.Strings(out)
	return out
}
