// Package lfs gets Git LFS objects (spec section 7.5). It does not use the
// git-lfs binary or a Git filter driver (LFS-2). It reads pointer files and
// uses the Git LFS batch API.
package lfs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// MaxPointerSize is the largest size of a pointer file.
const MaxPointerSize = 1024

// Pointer identifies an LFS object.
type Pointer struct {
	OID  string // SHA-256, 64 lowercase hex characters
	Size int64
}

var versionLine = []byte("version https://git-lfs.github.com/spec/v1\n")

// ParsePointer reads a pointer file. It returns false if data is not a
// valid pointer.
func ParsePointer(data []byte) (Pointer, bool) {
	if len(data) > MaxPointerSize || !bytes.HasPrefix(data, versionLine) {
		return Pointer{}, false
	}
	var p Pointer
	size := false
	for _, line := range strings.Split(string(data[len(versionLine):]), "\n") {
		k, v, ok := strings.Cut(strings.TrimSuffix(line, "\r"), " ")
		if !ok {
			continue
		}
		switch k {
		case "oid":
			h, ok := strings.CutPrefix(v, "sha256:")
			if !ok || !validOID(h) {
				return Pointer{}, false
			}
			p.OID = h
		case "size":
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				return Pointer{}, false
			}
			p.Size, size = n, true
		}
	}
	if p.OID == "" || !size {
		return Pointer{}, false
	}
	return p, true
}

// IsPointerPrefix tells if data starts like a pointer file.
func IsPointerPrefix(data []byte) bool {
	return bytes.HasPrefix(data, []byte("version https://git-lfs.github.com/spec/v1"))
}

func validOID(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// ObjectPath returns the path of an object below an objects folder, with
// the layout of git-lfs: <oid[0:2]>/<oid[2:4]>/<oid>.
func ObjectPath(dir, oid string) string {
	return filepath.Join(dir, oid[0:2], oid[2:4], oid)
}

// Store keeps objects on disk (LFS-9).
type Store struct {
	Dir string // for example /data/lfs/objects
}

// Lookup returns the path of an object if the store has it. The store
// checks the hash when it writes an object, so Lookup checks only the size.
func (s *Store) Lookup(p Pointer) (string, bool) {
	path := ObjectPath(s.Dir, p.OID)
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() != p.Size {
		return "", false
	}
	return path, true
}

// ErrMismatch tells that an object does not agree with its pointer (LFS-7).
var ErrMismatch = errors.New("the object does not agree with the pointer (SHA-256 hash or size)")

// Put writes an object from r. It checks the size and the hash before the
// object becomes visible.
func (s *Store) Put(p Pointer, r io.Reader) (string, error) {
	path := ObjectPath(s.Dir, p.OID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, p.Size+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	if n != p.Size || hex.EncodeToString(h.Sum(nil)) != p.OID {
		return "", ErrMismatch
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return path, nil
}

// Prune deletes the objects that are not in keep.
func (s *Store) Prune(keep map[string]bool) (int, error) {
	n := 0
	err := filepath.WalkDir(s.Dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.Type().IsRegular() && !keep[d.Name()] {
			if os.Remove(path) == nil {
				n++
			}
		}
		return nil
	})
	return n, err
}

// CheckFile tells if the file at path agrees with p.
func CheckFile(path string, p Pointer) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if n != p.Size || hex.EncodeToString(h.Sum(nil)) != p.OID {
		return ErrMismatch
	}
	return nil
}

// Source gives objects.
type Source interface {
	// Download calls put for each object that it gets. It returns a
	// problem message for each object that it cannot get for a reason
	// that a new try does not repair (LFS-10: the object does not exist).
	// It returns an error for a reason that a new try can repair (the
	// server is not available, authentication failed).
	Download(ctx context.Context, ptrs []Pointer, put func(Pointer, io.Reader) error) (problems map[string]string, err error)
}

// Locator is a Source that has the objects on the local disk.
type Locator interface {
	Locate(p Pointer) (string, bool)
}

// LocalSource reads objects from the objects folders of local repositories:
// .git/lfs/objects of a working tree, or lfs/objects of a bare repository.
type LocalSource struct {
	Dirs []string
}

// LocalSourceFor returns the source for a working tree or a bare repository.
func LocalSourceFor(repo string) *LocalSource {
	return &LocalSource{Dirs: []string{
		filepath.Join(repo, ".git", "lfs", "objects"),
		filepath.Join(repo, "lfs", "objects"),
	}}
}

// Locate returns the path of an object.
func (l *LocalSource) Locate(p Pointer) (string, bool) {
	for _, d := range l.Dirs {
		path := ObjectPath(d, p.OID)
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
			return path, true
		}
	}
	return "", false
}

// Download copies the objects from the local folders.
func (l *LocalSource) Download(ctx context.Context, ptrs []Pointer, put func(Pointer, io.Reader) error) (map[string]string, error) {
	problems := map[string]string{}
	for _, p := range ptrs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		path, ok := l.Locate(p)
		if !ok {
			problems[p.OID] = "the LFS object is not in the local repository"
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		err = put(p, f)
		f.Close()
		if errors.Is(err, ErrMismatch) {
			problems[p.OID] = err.Error()
		} else if err != nil {
			return nil, err
		}
	}
	return problems, nil
}

// Fetcher gets objects from a source into a store.
type Fetcher struct {
	// Store keeps the objects. If it is nil, the source must be a Locator,
	// and the Fetcher uses the objects where they are, after a hash check.
	Store  *Store
	Source Source

	mu      sync.Mutex
	checked map[string]string // in-place objects with a correct hash
}

// Result is the result of Get.
type Result struct {
	Paths      map[string]string // OID -> path of the object
	Problems   map[string]string // OID -> message, for W-LFS
	Downloaded int
	Bytes      int64
}

// Get returns the paths of the objects. An error means that a new try can
// be successful (E-LFS).
func (f *Fetcher) Get(ctx context.Context, ptrs []Pointer) (*Result, error) {
	res := &Result{Paths: map[string]string{}, Problems: map[string]string{}}
	seen := map[string]bool{}
	var need []Pointer
	for _, p := range ptrs {
		if seen[p.OID] {
			continue
		}
		seen[p.OID] = true
		if f.Store != nil {
			if path, ok := f.Store.Lookup(p); ok {
				res.Paths[p.OID] = path
				continue
			}
			need = append(need, p)
			continue
		}
		loc, ok := f.Source.(Locator)
		if !ok {
			return nil, fmt.Errorf("no store for LFS objects")
		}
		f.mu.Lock()
		path, done := f.checked[p.OID]
		f.mu.Unlock()
		if done {
			res.Paths[p.OID] = path
			continue
		}
		path, ok = loc.Locate(p)
		if !ok {
			res.Problems[p.OID] = "the LFS object is not in the local repository"
			continue
		}
		if err := CheckFile(path, p); err != nil {
			res.Problems[p.OID] = err.Error()
			continue
		}
		f.mu.Lock()
		if f.checked == nil {
			f.checked = map[string]string{}
		}
		f.checked[p.OID] = path
		f.mu.Unlock()
		res.Paths[p.OID] = path
	}
	if len(need) == 0 {
		return res, nil
	}
	var mu sync.Mutex
	problems, err := f.Source.Download(ctx, need, func(p Pointer, r io.Reader) error {
		path, err := f.Store.Put(p, r)
		if err != nil {
			return err
		}
		mu.Lock()
		res.Paths[p.OID] = path
		res.Downloaded++
		res.Bytes += p.Size
		mu.Unlock()
		return nil
	})
	if err != nil {
		return nil, err
	}
	for oid, msg := range problems {
		if _, ok := res.Paths[oid]; !ok {
			res.Problems[oid] = msg
		}
	}
	for _, p := range need {
		if _, ok := res.Paths[p.OID]; !ok {
			if _, ok := res.Problems[p.OID]; !ok {
				res.Problems[p.OID] = "the LFS server did not give the object"
			}
		}
	}
	return res, nil
}

// LocalFetcher returns a fetcher that reads the objects of the Git working
// tree that contains dir, with no network (LFS-11). If dir is not in a
// working tree, each object is missing.
func LocalFetcher(dir string) *Fetcher {
	src := &LocalSource{}
	for d := dir; ; {
		if st, err := os.Stat(filepath.Join(d, ".git")); err == nil && st.IsDir() {
			src.Dirs = []string{filepath.Join(d, ".git", "lfs", "objects")}
			break
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return &Fetcher{Source: src}
}
