package slug

import "testing"

func TestSegment(t *testing.T) {
	cases := []struct {
		in    string
		lower bool
		want  string
	}{
		{"My Note", true, "my-note"},
		{"What's new?", true, "whats-new"},
		{"Photo 1.JPG", true, "photo-1.jpg"},
		{"  a  --  b  ", true, "a-b"},
		{"Ünïcödé Títle", true, "ünïcödé-títle"},
		{"???", true, "untitled"},
		{"..", true, "untitled"},
		{"Keep Case", false, "Keep-Case"},
		{"snake_case name", true, "snake_case-name"},
		{"a\u0301", true, "á"}, // NFC normalization
	}
	for _, c := range cases {
		if got := Segment(c.in, c.lower); got != c.want {
			t.Errorf("Segment(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
