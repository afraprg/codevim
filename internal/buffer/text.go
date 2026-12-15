package buffer

import (
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// isASCII reports whether s contains only ASCII bytes, which allows the fast
// paths below (one byte = one grapheme = one column, except tabs).
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// Grapheme is one user-perceived character of a line.
type Grapheme struct {
	Start, End int    // byte range in the line
	Text       string // the cluster text
	Width      int    // display width in cells (tabs: width at this column)
	Col        int    // visual column where it starts
}

// ForEachGrapheme calls fn for each grapheme cluster of s, starting at byte
// offset from (which must be a boundary) and visual column startCol. Tabs are
// expanded to the next multiple of tabWidth. Iteration stops when fn returns false.
func ForEachGrapheme(s string, from, startCol, tabWidth int, fn func(g Grapheme) bool) {
	if tabWidth < 1 {
		tabWidth = 1
	}
	col := startCol
	if isASCII(s[from:]) {
		for i := from; i < len(s); i++ {
			w := 1
			if s[i] == '\t' {
				w = tabWidth - col%tabWidth
			} else if s[i] < 0x20 || s[i] == 0x7f {
				w = 2 // rendered as ^X
			}
			if !fn(Grapheme{Start: i, End: i + 1, Text: s[i : i+1], Width: w, Col: col}) {
				return
			}
			col += w
		}
		return
	}
	rest := s[from:]
	pos := from
	state := -1
	for len(rest) > 0 {
		var cluster string
		var w int
		cluster, rest, w, state = uniseg.FirstGraphemeClusterInString(rest, state)
		switch {
		case cluster == "\t":
			w = tabWidth - col%tabWidth
		case len(cluster) == 1 && (cluster[0] < 0x20 || cluster[0] == 0x7f):
			w = 2
		case w == 0:
			w = 1 // stray combining mark or zero-width char: give it a cell
		}
		if !fn(Grapheme{Start: pos, End: pos + len(cluster), Text: cluster, Width: w, Col: col}) {
			return
		}
		pos += len(cluster)
		col += w
	}
}

// NextBoundary returns the byte offset of the grapheme boundary after col.
func NextBoundary(s string, col int) int {
	if col >= len(s) {
		return len(s)
	}
	if s[col] < utf8.RuneSelf && (col+1 >= len(s) || s[col+1] < utf8.RuneSelf) {
		return col + 1
	}
	_, rest, _, _ := uniseg.FirstGraphemeClusterInString(s[col:], -1)
	return len(s) - len(rest)
}

// PrevBoundary returns the byte offset of the grapheme boundary before col.
func PrevBoundary(s string, col int) int {
	if col <= 0 {
		return 0
	}
	if col > len(s) {
		col = len(s)
	}
	if s[col-1] < utf8.RuneSelf && (col-1 == 0 || s[col-2] < utf8.RuneSelf) {
		return col - 1
	}
	// Walk back to an ASCII character: there is always a cluster boundary
	// before one (no Extend/ZWJ/SpacingMark is ASCII), then iterate forward.
	start := col
	for n := 0; start > 0; n++ {
		_, size := utf8.DecodeLastRuneInString(s[:start])
		start -= size
		if s[start] < utf8.RuneSelf {
			break
		}
		if n > 512 {
			start = 0
			break
		}
	}
	prev := start
	rest := s[start:col]
	state := -1
	pos := start
	for len(rest) > 0 {
		var cluster string
		cluster, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		prev = pos
		pos += len(cluster)
	}
	return prev
}

// VisualCol returns the display column of byte offset col in s.
func VisualCol(s string, col, tabWidth int) int {
	if col > len(s) {
		col = len(s)
	}
	vc := 0
	end := false
	ForEachGrapheme(s[:col], 0, 0, tabWidth, func(g Grapheme) bool {
		vc = g.Col + g.Width
		end = true
		return true
	})
	if !end {
		return 0
	}
	return vc
}

// ColForVisual returns the byte offset in s whose display column is closest to
// (but not after) vcol.
func ColForVisual(s string, vcol, tabWidth int) int {
	res := len(s)
	ForEachGrapheme(s, 0, 0, tabWidth, func(g Grapheme) bool {
		if g.Col+g.Width > vcol {
			res = g.Start
			return false
		}
		return true
	})
	return res
}

// StringWidth returns the display width of s (tabs at tabWidth).
func StringWidth(s string, tabWidth int) int {
	return VisualCol(s, len(s), tabWidth)
}

// IsWordRune reports whether r is part of an identifier-like word.
func IsWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

type runeClass int

const (
	classSpace runeClass = iota
	classWord
	classPunct
)

func classOf(r rune) runeClass {
	switch {
	case unicode.IsSpace(r):
		return classSpace
	case IsWordRune(r):
		return classWord
	default:
		return classPunct
	}
}

// WordRight returns the offset after the next word (skipping whitespace first),
// stopping at the end of the line.
func WordRight(s string, col int) int {
	if col >= len(s) {
		return len(s)
	}
	i := col
	r, sz := utf8.DecodeRuneInString(s[i:])
	for classOf(r) == classSpace && i < len(s) {
		i += sz
		if i >= len(s) {
			return i
		}
		r, sz = utf8.DecodeRuneInString(s[i:])
	}
	c := classOf(r)
	for i < len(s) {
		r, sz = utf8.DecodeRuneInString(s[i:])
		if classOf(r) != c {
			break
		}
		i += sz
	}
	return i
}

// WordLeft returns the offset of the start of the previous word.
func WordLeft(s string, col int) int {
	if col > len(s) {
		col = len(s)
	}
	i := col
	for i > 0 {
		r, sz := utf8.DecodeLastRuneInString(s[:i])
		if classOf(r) != classSpace {
			break
		}
		i -= sz
	}
	if i == 0 {
		return 0
	}
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	c := classOf(r)
	for i > 0 {
		r, sz := utf8.DecodeLastRuneInString(s[:i])
		if classOf(r) != c {
			break
		}
		i -= sz
	}
	return i
}

// WordAt returns the identifier word that contains or touches col.
// ok is false if there is no word character on either side.
func WordAt(s string, col int) (start, end int, ok bool) {
	if col > len(s) {
		col = len(s)
	}
	start, end = col, col
	for start > 0 {
		r, sz := utf8.DecodeLastRuneInString(s[:start])
		if !IsWordRune(r) {
			break
		}
		start -= sz
	}
	for end < len(s) {
		r, sz := utf8.DecodeRuneInString(s[end:])
		if !IsWordRune(r) {
			break
		}
		end += sz
	}
	return start, end, start < end
}

// LeadingWhitespace returns the indentation prefix of s.
func LeadingWhitespace(s string) string {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return s[:i]
}

// WrapLine computes soft-wrap row starts for a line displayed in width cells.
// The result always begins with 0. Rows break after whitespace when possible.
func WrapLine(s string, width, tabWidth int) []int {
	rows := []int{0}
	if width < 2 || len(s) == 0 {
		return rows
	}
	rowStartCol := 0
	lastBreak := -1 // byte offset after a whitespace grapheme within the row
	lastBreakCol := 0
	ForEachGrapheme(s, 0, 0, tabWidth, func(g Grapheme) bool {
		if g.Col+g.Width-rowStartCol > width && g.Col > rowStartCol {
			if lastBreak > rows[len(rows)-1] && lastBreak <= g.Start {
				rows = append(rows, lastBreak)
				rowStartCol = lastBreakCol
			} else {
				rows = append(rows, g.Start)
				rowStartCol = g.Col
			}
			lastBreak = -1
			// The current grapheme may still overflow the new row if the
			// break was placed earlier; that is fine, the next ones wrap again.
			if g.Col+g.Width-rowStartCol > width && g.Col > rowStartCol {
				rows = append(rows, g.Start)
				rowStartCol = g.Col
			}
		}
		if g.Text == " " || g.Text == "\t" {
			lastBreak = g.End
			lastBreakCol = g.Col + g.Width
		}
		return true
	})
	return rows
}
