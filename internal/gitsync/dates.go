package gitsync

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
)

// Dates holds the created and updated dates of each file (DATE-1, DATE-2).
// It reads the history one time. After a sync, Update reads only the new
// commits if the previous tip is in the history.
type Dates struct {
	mu      sync.Mutex
	head    string
	created map[string]time.Time
	updated map[string]time.Time
	prefix  string // path of the source folder in the repository, for local builds
}

// NewDates makes an empty date table.
func NewDates() *Dates {
	return &Dates{created: map[string]time.Time{}, updated: map[string]time.Time{}}
}

// Lookup returns the dates of a path relative to the source folder.
func (d *Dates) Lookup(p string) (time.Time, time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.prefix != "" {
		p = d.prefix + "/" + p
	}
	return d.created[p], d.updated[p]
}

// Update reads the history of the repository at dir up to its HEAD.
func (d *Dates) Update(ctx context.Context, dir string) error {
	repo, err := git.PlainOpenWithOptions(dir, &git.PlainOpenOptions{DetectDotGit: true})
	if err != nil {
		return err
	}
	if wt, err := repo.Worktree(); err == nil {
		root := wt.Filesystem.Root()
		absDir, _ := filepath.Abs(dir)
		if rel, err := filepath.Rel(root, absDir); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			d.mu.Lock()
			d.prefix = filepath.ToSlash(rel)
			d.mu.Unlock()
		}
	}
	head, err := repo.Head()
	if err != nil {
		return err
	}
	d.mu.Lock()
	prevHead := d.head
	d.mu.Unlock()
	if head.Hash().String() == prevHead {
		return nil
	}
	created := map[string]time.Time{}
	updated := map[string]time.Time{}
	reachedPrev := false
	iter, err := repo.Log(&git.LogOptions{From: head.Hash(), Order: git.LogOrderCommitterTime})
	if err != nil {
		return err
	}
	err = iter.ForEach(func(c *object.Commit) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if prevHead != "" && c.Hash.String() == prevHead {
			reachedPrev = true
			return storer.ErrStop
		}
		if c.NumParents() > 1 {
			return nil // merge commit: the side-branch commits give the dates
		}
		when := c.Author.When
		tree, err := c.Tree()
		if err != nil {
			return err
		}
		mark := func(name string) {
			if t, ok := updated[name]; !ok || when.After(t) {
				updated[name] = when
			}
			if t, ok := created[name]; !ok || when.Before(t) {
				created[name] = when
			}
		}
		if c.NumParents() == 0 {
			return tree.Files().ForEach(func(f *object.File) error {
				mark(f.Name)
				return nil
			})
		}
		parent, err := c.Parent(0)
		if err != nil {
			if errors.Is(err, plumbing.ErrObjectNotFound) {
				return storer.ErrStop // shallow history
			}
			return err
		}
		ptree, err := parent.Tree()
		if err != nil {
			return err
		}
		changes, err := object.DiffTreeWithOptions(ctx, ptree, tree, &object.DiffTreeOptions{})
		if err != nil {
			return err
		}
		for _, ch := range changes {
			if ch.To.Name != "" {
				mark(ch.To.Name)
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, storer.ErrStop) {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if reachedPrev {
		for p, t := range updated {
			d.updated[p] = t
		}
		for p, t := range created {
			if _, ok := d.created[p]; !ok {
				d.created[p] = t
			}
		}
	} else {
		d.created, d.updated = created, updated
	}
	d.head = head.Hash().String()
	return nil
}

// Head returns the commit that Update read last, or "".
func (d *Dates) Head() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.head
}
