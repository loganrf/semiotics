// Package slug makes URL path segments and heading IDs (spec section 11.1).
package slug

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Segment applies steps 2 to 7 of URL-1 to one path segment.
// The caller removes the extension .md before the call (step 1).
func Segment(s string, lower bool) string {
	s = norm.NFC.String(s)
	if lower {
		s = strings.ToLower(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	lastDash := false
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			space = true
			continue
		}
		if space {
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
			space = false
		}
		switch {
		case r == '-':
			if !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '.':
			b.WriteRune(r)
			lastDash = false
		default:
			// Step 5: remove all other characters.
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" || out == "." || out == ".." {
		return "untitled"
	}
	return out
}

// HeadingID returns the id of a heading (MD-3).
func HeadingID(text string) string {
	return Segment(text, true)
}

// Fold returns a key for comparisons that ignore case (LINK-1, TAG-1).
func Fold(s string) string {
	return strings.ToLower(norm.NFC.String(s))
}
