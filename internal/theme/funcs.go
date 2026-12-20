package theme

import (
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/loganrf/semiotics/internal/model"
)

// FuncContext gives the template functions access to the build.
type FuncContext struct {
	BaseURL    string
	Timezone   *time.Location
	PageByPath func(string) *model.Page
}

// Funcs returns the template functions of section 13.5, except asset,
// which Load adds.
func Funcs(c FuncContext) template.FuncMap {
	tz := c.Timezone
	if tz == nil {
		tz = time.UTC
	}
	return template.FuncMap{
		"absURL": func(p string) string {
			if strings.Contains(p, "://") {
				return p
			}
			if !strings.HasPrefix(p, "/") {
				p = "/" + p
			}
			return c.BaseURL + p
		},
		"date": func(layout string, t time.Time) string {
			if t.IsZero() {
				return ""
			}
			return t.In(tz).Format(layout)
		},
		"iso8601": func(t time.Time) string {
			if t.IsZero() {
				return ""
			}
			return t.In(tz).Format(time.RFC3339)
		},
		"json": func(v any) (string, error) {
			b, err := json.Marshal(v)
			return string(b), err
		},
		"default": func(fallback, v any) any {
			if isEmpty(v) {
				return fallback
			}
			return v
		},
		"first":   first,
		"sortBy":  sortBy,
		"reverse": reverse,
		"pageByPath": func(p string) *model.Page {
			if c.PageByPath == nil {
				return nil
			}
			return c.PageByPath(p)
		},
		"plainify": func(v any) string { return Plainify(fmt.Sprint(v)) },
		"truncate": func(n int, s string) string { return Truncate(s, n) },
		"dict": func(kv ...any) (map[string]any, error) {
			if len(kv)%2 != 0 {
				return nil, fmt.Errorf("dict: odd number of arguments")
			}
			m := make(map[string]any, len(kv)/2)
			for i := 0; i < len(kv); i += 2 {
				k, ok := kv[i].(string)
				if !ok {
					return nil, fmt.Errorf("dict: key %v is not text", kv[i])
				}
				m[k] = kv[i+1]
			}
			return m, nil
		},
		"hasPrefix": strings.HasPrefix,
	}
}

var tagRE = regexp.MustCompile(`<[^>]*>`)
var spaceRE = regexp.MustCompile(`\s+`)

// Plainify removes HTML tags and returns text with single spaces.
func Plainify(s string) string {
	s = tagRE.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.TrimSpace(spaceRE.ReplaceAllString(s, " "))
}

// Truncate returns s with at most n characters. It adds "…" if it cuts the text.
func Truncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	cut := string(r[:n])
	if i := strings.LastIndex(cut, " "); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;:") + "…"
}

func isEmpty(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String, reflect.Slice, reflect.Map, reflect.Array:
		return rv.Len() == 0
	case reflect.Bool:
		return !rv.Bool()
	case reflect.Int, reflect.Int64, reflect.Int32:
		return rv.Int() == 0
	case reflect.Float64, reflect.Float32:
		return rv.Float() == 0
	case reflect.Pointer, reflect.Interface:
		return rv.IsNil()
	}
	if t, ok := v.(time.Time); ok {
		return t.IsZero()
	}
	return false
}

func first(n int, list any) (any, error) {
	rv := reflect.ValueOf(list)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, fmt.Errorf("first: argument is not a list")
	}
	if n > rv.Len() {
		n = rv.Len()
	}
	if n < 0 {
		n = 0
	}
	return rv.Slice(0, n).Interface(), nil
}

func reverse(list any) (any, error) {
	rv := reflect.ValueOf(list)
	if rv.Kind() != reflect.Slice {
		return nil, fmt.Errorf("reverse: argument is not a list")
	}
	out := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
	for i := 0; i < rv.Len(); i++ {
		out.Index(rv.Len() - 1 - i).Set(rv.Index(i))
	}
	return out.Interface(), nil
}

func sortBy(field string, list any) (any, error) {
	rv := reflect.ValueOf(list)
	if rv.Kind() != reflect.Slice {
		return nil, fmt.Errorf("sortBy: argument is not a list")
	}
	out := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
	reflect.Copy(out, rv)
	key := func(i int) reflect.Value {
		v := out.Index(i)
		for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
			if v.IsNil() {
				return reflect.Value{}
			}
			v = v.Elem()
		}
		if v.Kind() == reflect.Map {
			return reflect.Indirect(v.MapIndex(reflect.ValueOf(field)))
		}
		if v.Kind() != reflect.Struct {
			return reflect.Value{}
		}
		return v.FieldByName(field)
	}
	var sortErr error
	sort.SliceStable(out.Interface(), func(i, j int) bool {
		a, b := key(i), key(j)
		if !a.IsValid() || !b.IsValid() {
			return false
		}
		for a.Kind() == reflect.Interface && !a.IsNil() {
			a = a.Elem()
		}
		for b.Kind() == reflect.Interface && !b.IsNil() {
			b = b.Elem()
		}
		if a.Kind() != b.Kind() {
			return false
		}
		switch a.Kind() {
		case reflect.String:
			return strings.ToLower(a.String()) < strings.ToLower(b.String())
		case reflect.Int, reflect.Int64, reflect.Int32:
			return a.Int() < b.Int()
		case reflect.Float64, reflect.Float32:
			return a.Float() < b.Float()
		case reflect.Bool:
			return !a.Bool() && b.Bool()
		case reflect.Struct:
			if ta, ok := a.Interface().(time.Time); ok {
				return ta.Before(b.Interface().(time.Time))
			}
		}
		sortErr = fmt.Errorf("sortBy: cannot sort by %s", field)
		return false
	})
	return out.Interface(), sortErr
}
