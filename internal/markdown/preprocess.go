package markdown

import (
	"bytes"
	"strconv"
)

// inlineFootnotePrefix is the label prefix for converted inline footnotes.
const inlineFootnotePrefix = "semiotics-inline-"

// Preprocess removes Obsidian comments (PUB-6) and changes inline footnotes
// (^[text]) into footnote references with definitions at the end (MD-1).
// It does not change text in fenced code blocks or in code spans.
// Comments keep their newlines, so line numbers do not change.
func Preprocess(src []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(src))
	var defs [][]byte

	var fenceChar byte
	fenceLen := 0
	inComment := false

	lines := bytes.SplitAfter(src, []byte("\n"))
	for _, line := range lines {
		if len(line) == 0 {
			continue
		}
		if !inComment {
			if c, n := fenceMarker(line); n > 0 {
				switch {
				case fenceLen == 0:
					fenceChar, fenceLen = c, n
					out.Write(line)
					continue
				case c == fenceChar && n >= fenceLen && onlyFence(line):
					fenceLen = 0
					out.Write(line)
					continue
				}
			}
			if fenceLen > 0 {
				out.Write(line)
				continue
			}
		}
		i := 0
		for i < len(line) {
			if inComment {
				j := bytes.Index(line[i:], []byte("%%"))
				if j < 0 {
					// Keep the newline so line numbers stay the same.
					if line[len(line)-1] == '\n' {
						out.WriteByte('\n')
					}
					i = len(line)
					break
				}
				i += j + 2
				inComment = false
				continue
			}
			c := line[i]
			switch {
			case c == '\\' && i+1 < len(line):
				out.Write(line[i : i+2])
				i += 2
			case c == '`':
				n := runLen(line[i:], '`')
				end := findRun(line[i+n:], '`', n)
				if end < 0 {
					out.Write(line[i : i+n])
					i += n
				} else {
					out.Write(line[i : i+n+end+n])
					i += n + end + n
				}
			case c == '%' && i+1 < len(line) && line[i+1] == '%':
				inComment = true
				i += 2
			case c == '^' && i+1 < len(line) && line[i+1] == '[':
				end := matchBracket(line, i+1)
				if end < 0 {
					out.WriteByte(c)
					i++
					continue
				}
				defs = append(defs, line[i+2:end])
				label := inlineFootnotePrefix + strconv.Itoa(len(defs))
				out.WriteString("[^" + label + "]")
				i = end + 1
			default:
				out.WriteByte(c)
				i++
			}
		}
	}
	if len(defs) > 0 {
		if out.Len() > 0 && !bytes.HasSuffix(out.Bytes(), []byte("\n")) {
			out.WriteByte('\n')
		}
		for n, d := range defs {
			out.WriteString("\n[^" + inlineFootnotePrefix + strconv.Itoa(n+1) + "]: ")
			out.Write(bytes.TrimSpace(d))
			out.WriteByte('\n')
		}
	}
	return out.Bytes()
}

// fenceMarker returns the fence character and length if the line opens or
// closes a fenced code block. It ignores blockquote markers and up to three
// spaces of indentation (or list indentation).
func fenceMarker(line []byte) (byte, int) {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t' || line[i] == '>') {
		i++
	}
	if i >= len(line) {
		return 0, 0
	}
	c := line[i]
	if c != '`' && c != '~' {
		return 0, 0
	}
	n := runLen(line[i:], c)
	if n < 3 {
		return 0, 0
	}
	if c == '`' && bytes.IndexByte(line[i+n:], '`') >= 0 {
		return 0, 0 // an info string must not contain a backtick
	}
	return c, n
}

func onlyFence(line []byte) bool {
	t := bytes.TrimLeft(line, " \t>")
	t = bytes.TrimLeft(t, "`~")
	return len(bytes.TrimSpace(t)) == 0
}

func runLen(b []byte, c byte) int {
	n := 0
	for n < len(b) && b[n] == c {
		n++
	}
	return n
}

// findRun returns the index of the next run of exactly n characters c.
func findRun(b []byte, c byte, n int) int {
	for i := 0; i < len(b); {
		if b[i] != c {
			i++
			continue
		}
		m := runLen(b[i:], c)
		if m == n {
			return i
		}
		i += m
	}
	return -1
}

// matchBracket returns the index of the "]" that closes the "[" at open.
func matchBracket(line []byte, open int) int {
	depth := 0
	for i := open; i < len(line); i++ {
		switch line[i] {
		case '\\':
			i++
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i
			}
		case '\n':
			return -1
		}
	}
	return -1
}
