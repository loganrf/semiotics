package build

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Store keeps the build outputs in one folder (section 14.3, 14.4).
type Store struct {
	Dir       string // for example /data/builds
	Retention int

	mu      sync.Mutex
	retired map[string]time.Time // build ID -> time it stopped being live
}

// CurrentLink is the name of the symbolic link to the live build.
const CurrentLink = "current"

// NewStore makes a store and deletes temporary folders (BLD-9).
func NewStore(dir string, retention int) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{Dir: dir, Retention: retention, retired: map[string]time.Time{}}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") || strings.HasPrefix(e.Name(), ".current-") {
			os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
	return s, nil
}

// NewID returns a build ID that is not in use (section 5.2).
func (s *Store) NewID(commit string, now time.Time) string {
	short := "local"
	if len(commit) >= 12 {
		short = commit[:12]
	} else if commit != "" {
		short = commit
	}
	base := now.UTC().Format("20060102T150405Z") + "-" + short
	id := base
	for n := 2; ; n++ {
		if _, err := os.Lstat(filepath.Join(s.Dir, id)); os.IsNotExist(err) {
			return id
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
}

// TempDir returns the temporary folder for a build.
func (s *Store) TempDir(id string) string { return filepath.Join(s.Dir, ".tmp-"+id) }

// Discard deletes the temporary folder of a failed build (BLD-9).
func (s *Store) Discard(id string) { os.RemoveAll(s.TempDir(id)) }

// Commit renames the temporary folder and makes the build live with an
// atomic rename of a new symbolic link (BLD-3, BLD-4).
func (s *Store) Commit(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	final := filepath.Join(s.Dir, id)
	if err := os.Rename(s.TempDir(id), final); err != nil {
		return "", err
	}
	prev, _, _ := s.currentLocked()
	tmpLink := filepath.Join(s.Dir, ".current-"+id)
	os.Remove(tmpLink)
	if err := os.Symlink(id, tmpLink); err != nil {
		return "", err
	}
	if err := os.Rename(tmpLink, filepath.Join(s.Dir, CurrentLink)); err != nil {
		os.Remove(tmpLink)
		return "", err
	}
	if prev != "" && prev != id {
		s.retired[prev] = time.Now()
	}
	return final, nil
}

// Current returns the ID and the folder of the live build, if it is valid.
func (s *Store) Current() (string, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.currentLocked()
}

func (s *Store) currentLocked() (string, string, bool) {
	target, err := os.Readlink(filepath.Join(s.Dir, CurrentLink))
	if err != nil || strings.Contains(target, "/") {
		return "", "", false
	}
	dir := filepath.Join(s.Dir, target)
	if _, err := ReadManifest(dir); err != nil {
		return "", "", false
	}
	return target, dir, true
}

// List returns the build IDs, oldest first.
func (s *Store) List() []string {
	entries, _ := os.ReadDir(s.Dir)
	var ids []string
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			ids = append(ids, e.Name())
		}
	}
	sort.Strings(ids)
	return ids
}

// Prune deletes the oldest build outputs. It keeps Retention outputs, the
// live build included, and each output for 60 s after it stops being live (BLD-5).
func (s *Store) Prune() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, _, _ := s.currentLocked()
	ids := s.List()
	keep := s.Retention
	var removed []string
	for i := 0; i < len(ids)-keep; i++ {
		id := ids[i]
		if id == cur {
			continue
		}
		if t, ok := s.retired[id]; ok && time.Since(t) < 60*time.Second {
			continue
		}
		if err := os.RemoveAll(filepath.Join(s.Dir, id)); err == nil {
			removed = append(removed, id)
			delete(s.retired, id)
		}
	}
	return removed
}

// ReadManifest reads the manifest of a build output.
func ReadManifest(dir string) (*Manifest, error) {
	data, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		return nil, err
	}
	m := &Manifest{}
	if err := json.Unmarshal(data, m); err != nil {
		return nil, err
	}
	if m.Files == nil {
		return nil, fmt.Errorf("manifest has no files")
	}
	return m, nil
}
