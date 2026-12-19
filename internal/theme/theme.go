// Package theme loads a theme (spec section 13): templates, static files, and
// theme.yml. A theme overrides the built-in theme file by file (THM-2).
package theme

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/loganrf/semiotics/internal/model"
	"github.com/loganrf/semiotics/internal/version"
	"go.yaml.in/yaml/v3"
)

//go:embed all:builtin
var builtinFS embed.FS

// Builtin returns the file system of the built-in theme.
func Builtin() fs.FS {
	sub, err := fs.Sub(builtinFS, "builtin")
	if err != nil {
		panic(err)
	}
	return sub
}

// Meta is the content of theme.yml.
type Meta struct {
	Name      string         `yaml:"name"`
	Version   string         `yaml:"version"`
	Semiotics string         `yaml:"semiotics"`
	CSP       string         `yaml:"csp"`
	Params    map[string]any `yaml:"params"`
}

// StaticFile is a theme static file in the build output.
type StaticFile struct {
	Rel  string // path under static/
	URL  string // URL path, for example /_theme/css/main.3f9a1c2e.css
	Data []byte
}

// Theme is a loaded theme.
type Theme struct {
	Meta   Meta
	Static []StaticFile
	sets   map[string]*template.Template
	assets map[string]string
}

// PageTemplates are the template names that semiotics uses (section 13.2).
var PageTemplates = []string{"note", "home", "folder", "tag", "tags", "404"}

type source struct {
	data   []byte
	origin string // file path for messages
}

// Load reads the built-in theme and, if dir is not empty, the theme in dir
// over it. funcs are the template functions; Load adds "asset".
func Load(dir string, funcs template.FuncMap) (*Theme, error) {
	files := map[string]source{}
	err := fs.WalkDir(Builtin(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(Builtin(), p)
		if err != nil {
			return err
		}
		files[p] = source{data: b, origin: "builtin/" + p}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the built-in theme: %w", err)
	}
	if dir != "" {
		st, err := os.Stat(dir)
		if err != nil || !st.IsDir() {
			return nil, fmt.Errorf("theme path %s does not exist or is not a folder", dir)
		}
		err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type()&fs.ModeSymlink != 0 {
				return nil // SEC-2: do not follow symbolic links.
			}
			if d.IsDir() {
				if p != dir && strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") {
				return nil
			}
			rel, _ := filepath.Rel(dir, p)
			rel = filepath.ToSlash(rel)
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			files[rel] = source{data: b, origin: rel}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("read the theme: %w", err)
		}
	}

	t := &Theme{sets: map[string]*template.Template{}, assets: map[string]string{}}
	if m, ok := files["theme.yml"]; ok {
		if err := yaml.Unmarshal(m.data, &t.Meta); err != nil {
			return nil, fmt.Errorf("%s: not valid YAML: %v", m.origin, err)
		}
	}
	if err := checkVersion(t.Meta.Semiotics); err != nil {
		return nil, err
	}

	t.buildStatic(files)

	fm := template.FuncMap{}
	for k, v := range funcs {
		fm[k] = v
	}
	fm["asset"] = t.Asset

	base := template.New("_root").Funcs(fm)
	var names []string
	for rel := range files {
		names = append(names, rel)
	}
	sort.Strings(names)
	for _, rel := range names {
		if !strings.HasPrefix(rel, "templates/") || !strings.HasSuffix(rel, ".html") {
			continue
		}
		name := strings.TrimPrefix(rel, "templates/")
		if name != "base.html" && !strings.HasPrefix(name, "partials/") {
			continue
		}
		src := files[rel]
		if _, err := base.New(name).Parse(string(src.data)); err != nil {
			return nil, fmt.Errorf("%s: %v", src.origin, err)
		}
	}
	for _, rel := range names {
		if !strings.HasPrefix(rel, "templates/") || !strings.HasSuffix(rel, ".html") {
			continue
		}
		name := strings.TrimPrefix(rel, "templates/")
		if name == "base.html" || strings.Contains(name, "/") {
			continue
		}
		src := files[rel]
		set, err := base.Clone()
		if err != nil {
			return nil, err
		}
		if _, err := set.New(name).Parse(string(src.data)); err != nil {
			return nil, fmt.Errorf("%s: %v", src.origin, err)
		}
		t.sets[strings.TrimSuffix(name, ".html")] = set
	}
	if base.Lookup("base.html") == nil {
		return nil, fmt.Errorf("the theme has no templates/base.html")
	}
	return t, nil
}

func checkVersion(constraint string) error {
	if constraint == "" {
		return nil
	}
	c, err := semver.NewConstraint(constraint)
	if err != nil {
		return fmt.Errorf("theme.yml: semiotics: %q is not a valid version range", constraint)
	}
	v, err := semver.NewVersion(version.Version)
	if err != nil {
		return nil // development build: no check.
	}
	if !c.Check(v) {
		return fmt.Errorf("theme.yml: the theme needs semiotics %s, this is %s (THM-4)", constraint, version.Version)
	}
	return nil
}

// Has tells if the theme has a page template with this name.
func (t *Theme) Has(name string) bool {
	_, ok := t.sets[name]
	return ok
}

// Render renders a page with the page template name.
func (t *Theme) Render(w io.Writer, name string, data *model.Data) error {
	set, ok := t.sets[name]
	if !ok {
		return fmt.Errorf("the theme has no template %s.html", name)
	}
	return set.ExecuteTemplate(w, "base.html", data)
}

// Asset returns the URL of a static file with its content hash (THM-9).
func (t *Theme) Asset(rel string) (string, error) {
	rel = strings.TrimPrefix(path.Clean("/"+rel), "/")
	if u, ok := t.assets[rel]; ok {
		return u, nil
	}
	return "", fmt.Errorf("asset %q: no such file in static/", rel)
}

// AddFile adds a file to the static files with a content hash, for
// theme.custom_css (THM-11). It returns the URL.
func (t *Theme) AddFile(name string, data []byte) string {
	sf := StaticFile{Rel: name, Data: data, URL: hashedURL(name, data)}
	t.Static = append(t.Static, sf)
	t.assets[name] = sf.URL
	return sf.URL
}

var cssURL = regexp.MustCompile(`url\(\s*(['"]?)([^'")]+)(['"]?)\s*\)`)

func (t *Theme) buildStatic(files map[string]source) {
	var rels []string
	for rel := range files {
		if strings.HasPrefix(rel, "static/") {
			rels = append(rels, strings.TrimPrefix(rel, "static/"))
		}
	}
	sort.Strings(rels)
	// Hash files other than CSS first. CSS files refer to them (THM-10).
	for _, rel := range rels {
		if strings.HasSuffix(rel, ".css") {
			continue
		}
		data := files["static/"+rel].data
		sf := StaticFile{Rel: rel, Data: data, URL: hashedURL(rel, data)}
		t.Static = append(t.Static, sf)
		t.assets[rel] = sf.URL
	}
	for _, rel := range rels {
		if !strings.HasSuffix(rel, ".css") {
			continue
		}
		data := t.rewriteCSS(rel, files["static/"+rel].data)
		sf := StaticFile{Rel: rel, Data: data, URL: hashedURL(rel, data)}
		t.Static = append(t.Static, sf)
		t.assets[rel] = sf.URL
	}
}

// rewriteCSS changes relative url(...) references to the names with the hash.
func (t *Theme) rewriteCSS(rel string, data []byte) []byte {
	dir := path.Dir(rel)
	return cssURL.ReplaceAllFunc(data, func(m []byte) []byte {
		sub := cssURL.FindSubmatch(m)
		ref := string(sub[2])
		if ref == "" || strings.HasPrefix(ref, "data:") || strings.HasPrefix(ref, "/") ||
			strings.HasPrefix(ref, "#") || strings.Contains(ref, "://") {
			return m
		}
		suffix := ""
		if i := strings.IndexAny(ref, "?#"); i >= 0 {
			ref, suffix = ref[:i], ref[i:]
		}
		target := path.Join(dir, ref)
		u, ok := t.assets[target]
		if !ok {
			return m
		}
		return []byte("url(" + string(sub[1]) + u + suffix + string(sub[3]) + ")")
	})
}

func hashedURL(rel string, data []byte) string {
	sum := sha256.Sum256(data)
	h := hex.EncodeToString(sum[:4])
	dir, file := path.Split(rel)
	ext := path.Ext(file)
	base := strings.TrimSuffix(file, ext)
	return "/_theme/" + dir + base + "." + h + ext
}
