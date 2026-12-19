package content

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Props are the frontmatter properties of section 9.3.
type Props struct {
	Title          string
	Aliases        []string
	Tags           []string
	Publish        *bool
	PublishInvalid bool
	Permalink      string
	RedirectFrom   []string
	Description    string
	Image          string
	Created        time.Time
	Updated        time.Time
	CSSClasses     []string
	Layout         string
	Order          *float64
	TOC            *bool
	NoIndex        bool
	Feed           *bool
}

// SplitFrontmatter separates the frontmatter from the body. bodyLine is the
// file line number of the first body line. has is false if the file has no
// frontmatter block.
func SplitFrontmatter(src []byte) (fm, body []byte, bodyLine int, has bool) {
	src = bytes.TrimPrefix(src, []byte("\xef\xbb\xbf"))
	first, rest, ok := cutLine(src)
	if !ok || strings.TrimRight(string(first), " \t\r") != "---" {
		return nil, src, 1, false
	}
	line := 2
	start := len(src) - len(rest)
	pos := start
	for {
		l, r, ok := cutLine(src[pos:])
		if strings.TrimRight(string(l), " \t\r") == "---" {
			return src[start:pos], r, line + 1, true
		}
		if !ok {
			// No closing line: Obsidian does not treat this as frontmatter.
			return nil, src, 1, false
		}
		pos = len(src) - len(r)
		line++
	}
}

// cutLine returns the first line without its newline, and the rest.
// ok is false if there is no newline.
func cutLine(b []byte) (line, rest []byte, ok bool) {
	i := bytes.IndexByte(b, '\n')
	if i < 0 {
		return b, nil, false
	}
	return b[:i], b[i+1:], true
}

var yamlLineRE = regexp.MustCompile(`line (\d+)`)

// parse reads the frontmatter and the properties. It returns warnings.
func (n *Note) parse(raw []byte, tz *time.Location) []Warning {
	fm, body, bodyLine, has := SplitFrontmatter(raw)
	n.Body = body
	n.BodyLine = bodyLine
	n.FM = map[string]any{}
	n.FMValid = true
	n.Props.Title = strings.TrimSuffix(baseName(n.Path), ".md")
	if !has {
		return nil
	}
	var ws []Warning
	warn := func(line int, code, format string, args ...any) {
		ws = append(ws, Warning{Code: code, Path: n.Path, Line: line, Message: fmt.Sprintf(format, args...)})
	}
	if len(fm) > MaxFrontmatterSize {
		n.FMValid = false
		warn(1, "W-FRONTMATTER", "the frontmatter is larger than 64 KiB: the note is not published")
		return ws
	}
	if len(bytes.TrimSpace(fm)) == 0 {
		return nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(fm, &doc); err != nil {
		n.FMValid = false
		line := 1
		if m := yamlLineRE.FindStringSubmatch(err.Error()); m != nil {
			l, _ := strconv.Atoi(m[1])
			line = l + 1
		}
		warn(line, "W-FRONTMATTER", "the frontmatter is not valid YAML, so the note is not published: %s",
			strings.TrimPrefix(err.Error(), "yaml: "))
		return ws
	}
	if len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		return nil
	}
	if root.Kind != yaml.MappingNode {
		n.FMValid = false
		warn(root.Line+1, "W-FRONTMATTER", "the frontmatter is not a mapping of properties: the note is not published")
		return ws
	}
	if err := root.Decode(&n.FM); err != nil {
		n.FMValid = false
		warn(root.Line+1, "W-FRONTMATTER", "the frontmatter cannot be read, so the note is not published: %v", err)
		return ws
	}
	p := &n.Props
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		line := v.Line + 1
		key := strings.ToLower(k.Value)
		if v.Kind == yaml.ScalarNode && v.Tag == "!!null" {
			continue
		}
		bad := func(want string) {
			warn(line, "W-PROPERTY", "property %q must be %s: semiotics ignores it", k.Value, want)
		}
		switch key {
		case "title":
			if s, ok := scalarText(v); ok {
				p.Title = s
			} else {
				bad("text")
			}
		case "aliases", "alias":
			if l, ok := textList(v, false); ok {
				p.Aliases = append(p.Aliases, l...)
			} else {
				bad("a list of text")
			}
		case "tags", "tag":
			if l, ok := textList(v, true); ok {
				for _, t := range l {
					t = strings.TrimPrefix(strings.TrimSpace(t), "#")
					if t != "" {
						p.Tags = append(p.Tags, t)
					}
				}
			} else {
				bad("a list of text")
			}
		case "publish":
			if b, ok := boolValue(v); ok {
				p.Publish = &b
			} else {
				p.PublishInvalid = true
				warn(line, "W-PROPERTY", "property \"publish\" must be true or false: the note is not published")
			}
		case "permalink":
			if s, ok := scalarText(v); ok {
				p.Permalink = s
			} else {
				bad("text")
			}
		case "redirect_from":
			if l, ok := textList(v, false); ok {
				p.RedirectFrom = append(p.RedirectFrom, l...)
			} else {
				bad("a list of text")
			}
		case "description":
			if s, ok := scalarText(v); ok {
				p.Description = s
			} else {
				bad("text")
			}
		case "image", "cover":
			if s, ok := scalarText(v); ok {
				if p.Image == "" || key == "image" {
					p.Image = s
				}
			} else {
				bad("text")
			}
		case "created", "date":
			if t, ok := dateValue(v, tz); ok {
				if p.Created.IsZero() || key == "created" {
					p.Created = t
				}
			} else {
				bad("a date (YYYY-MM-DD) or an RFC 3339 date-time")
			}
		case "updated", "modified":
			if t, ok := dateValue(v, tz); ok {
				if p.Updated.IsZero() || key == "updated" {
					p.Updated = t
				}
			} else {
				bad("a date (YYYY-MM-DD) or an RFC 3339 date-time")
			}
		case "cssclasses", "cssclass":
			if l, ok := textList(v, true); ok {
				p.CSSClasses = append(p.CSSClasses, l...)
			} else {
				bad("a list of text")
			}
		case "layout":
			if s, ok := scalarText(v); ok {
				p.Layout = s
			} else {
				bad("text")
			}
		case "order":
			if f, err := strconv.ParseFloat(v.Value, 64); err == nil && v.Kind == yaml.ScalarNode && (v.Tag == "!!int" || v.Tag == "!!float") {
				p.Order = &f
			} else {
				bad("a number")
			}
		case "toc":
			if b, ok := boolValue(v); ok {
				p.TOC = &b
			} else {
				bad("true or false")
			}
		case "noindex":
			if b, ok := boolValue(v); ok {
				p.NoIndex = b
			} else {
				bad("true or false")
			}
		case "feed":
			if b, ok := boolValue(v); ok {
				p.Feed = &b
			} else {
				bad("true or false")
			}
		}
	}
	return ws
}

func baseName(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

func scalarText(v *yaml.Node) (string, bool) {
	if v.Kind != yaml.ScalarNode {
		return "", false
	}
	switch v.Tag {
	case "!!str", "!!int", "!!float", "!!timestamp", "!!bool":
		return strings.TrimSpace(v.Value), true
	}
	return "", false
}

func boolValue(v *yaml.Node) (bool, bool) {
	if v.Kind != yaml.ScalarNode || v.Tag != "!!bool" {
		return false, false
	}
	b, err := strconv.ParseBool(strings.ToLower(v.Value))
	if err != nil {
		switch strings.ToLower(v.Value) {
		case "yes", "on":
			return true, true
		case "no", "off":
			return false, true
		}
		return false, false
	}
	return b, true
}

// textList accepts a list of text or one text value. With split, a text
// value is split at commas and spaces (tags: a, b).
func textList(v *yaml.Node, split bool) ([]string, bool) {
	if s, ok := scalarText(v); ok {
		if !split {
			return []string{s}, true
		}
		f := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
		return f, true
	}
	if v.Kind != yaml.SequenceNode {
		return nil, false
	}
	var out []string
	for _, c := range v.Content {
		s, ok := scalarText(c)
		if !ok {
			return nil, false
		}
		if s != "" {
			out = append(out, s)
		}
	}
	return out, true
}

var dateLayouts = []string{
	"2006-01-02",
	"2006-01-02T15:04",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04",
	"2006-01-02 15:04:05",
}

// dateValue parses a date property (FM-3). A value without a time zone uses tz.
func dateValue(v *yaml.Node, tz *time.Location) (time.Time, bool) {
	if v.Kind != yaml.ScalarNode {
		return time.Time{}, false
	}
	return ParseDate(v.Value, tz)
}

// ParseDate parses YYYY-MM-DD or an RFC 3339 date-time.
func ParseDate(s string, tz *time.Location) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02T15:04:05.999999999Z07:00", s); err == nil {
		return t, true
	}
	for _, l := range dateLayouts {
		if t, err := time.ParseInLocation(l, s, tz); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
