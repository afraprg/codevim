// Package buffer stores document text as an array of lines and provides
// Unicode-aware helpers for positions, graphemes, display widths and wrapping.
//
// A line array keeps the common editor operations (render a line, move to a
// line, edit inside a line) O(line length). Inserting or removing lines is a
// memmove of string headers, which stays in the low milliseconds even for
// files with a million lines. See docs/design.md for the trade-offs.
package buffer

import (
	"strings"
	"unicode/utf8"
)

// Pos is a position in a buffer. Col is a byte offset into the line.
type Pos struct {
	Line int
	Col  int
}

// Less reports whether p comes before q.
func (p Pos) Less(q Pos) bool {
	return p.Line < q.Line || (p.Line == q.Line && p.Col < q.Col)
}

// LessEq reports whether p comes before or equals q.
func (p Pos) LessEq(q Pos) bool { return p == q || p.Less(q) }

// MinPos returns the smaller of two positions.
func MinPos(a, b Pos) Pos {
	if a.Less(b) {
		return a
	}
	return b
}

// MaxPos returns the larger of two positions.
func MaxPos(a, b Pos) Pos {
	if a.Less(b) {
		return b
	}
	return a
}

// Buffer holds text as lines without their terminators.
type Buffer struct {
	lines []string
	size  int // total bytes including '\n' separators
}

// New creates a buffer from text. Line separators must already be "\n".
func New(text string) *Buffer {
	b := &Buffer{}
	b.SetText(text)
	return b
}

// SetText replaces the whole content.
func (b *Buffer) SetText(text string) {
	n := strings.Count(text, "\n") + 1
	lines := make([]string, 0, n)
	for {
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			lines = append(lines, text)
			break
		}
		lines = append(lines, text[:i])
		text = text[i+1:]
	}
	b.lines = lines
	b.recount()
}

func (b *Buffer) recount() {
	size := len(b.lines) - 1
	for _, l := range b.lines {
		size += len(l)
	}
	b.size = size
}

// LineCount returns the number of lines (always >= 1).
func (b *Buffer) LineCount() int { return len(b.lines) }

// Line returns line i without its terminator. Out-of-range lines are "".
func (b *Buffer) Line(i int) string {
	if i < 0 || i >= len(b.lines) {
		return ""
	}
	return b.lines[i]
}

// Size returns the content size in bytes using "\n" separators.
func (b *Buffer) Size() int { return b.size }

// Text returns the whole content joined with "\n".
func (b *Buffer) Text() string { return strings.Join(b.lines, "\n") }

// End returns the position after the last character.
func (b *Buffer) End() Pos {
	last := len(b.lines) - 1
	return Pos{last, len(b.lines[last])}
}

// Clamp returns the nearest valid position, snapped back to a rune boundary.
func (b *Buffer) Clamp(p Pos) Pos {
	if p.Line < 0 {
		return Pos{}
	}
	if p.Line >= len(b.lines) {
		return b.End()
	}
	line := b.lines[p.Line]
	if p.Col < 0 {
		p.Col = 0
	}
	if p.Col > len(line) {
		p.Col = len(line)
	}
	for p.Col > 0 && p.Col < len(line) && !utf8.RuneStart(line[p.Col]) {
		p.Col--
	}
	return p
}

// Slice returns the text between two positions (in any order).
func (b *Buffer) Slice(a, c Pos) string {
	if c.Less(a) {
		a, c = c, a
	}
	a, c = b.Clamp(a), b.Clamp(c)
	if a.Line == c.Line {
		return b.lines[a.Line][a.Col:c.Col]
	}
	var sb strings.Builder
	sb.WriteString(b.lines[a.Line][a.Col:])
	for i := a.Line + 1; i < c.Line; i++ {
		sb.WriteByte('\n')
		sb.WriteString(b.lines[i])
	}
	sb.WriteByte('\n')
	sb.WriteString(b.lines[c.Line][:c.Col])
	return sb.String()
}

// Insert inserts s at p and returns the position just after the inserted text.
func (b *Buffer) Insert(p Pos, s string) Pos {
	p = b.Clamp(p)
	if s == "" {
		return p
	}
	line := b.lines[p.Line]
	before, after := line[:p.Col], line[p.Col:]
	if strings.IndexByte(s, '\n') < 0 {
		b.lines[p.Line] = before + s + after
		b.size += len(s)
		return Pos{p.Line, p.Col + len(s)}
	}
	parts := strings.Split(s, "\n")
	last := len(parts) - 1
	endCol := len(parts[last])
	parts[0] = before + parts[0]
	parts[last] = parts[last] + after
	// Grow and shift the tail once.
	extra := last
	b.lines = append(b.lines, make([]string, extra)...)
	copy(b.lines[p.Line+1+extra:], b.lines[p.Line+1:len(b.lines)-extra])
	copy(b.lines[p.Line:], parts)
	b.size += len(s)
	return Pos{p.Line + last, endCol}
}

// Delete removes the text between two positions and returns it.
func (b *Buffer) Delete(a, c Pos) string {
	if c.Less(a) {
		a, c = c, a
	}
	a, c = b.Clamp(a), b.Clamp(c)
	if a == c {
		return ""
	}
	removed := b.Slice(a, c)
	first := b.lines[a.Line][:a.Col]
	lastRest := b.lines[c.Line][c.Col:]
	b.lines[a.Line] = first + lastRest
	if c.Line > a.Line {
		n := c.Line - a.Line
		copy(b.lines[a.Line+1:], b.lines[c.Line+1:])
		for i := len(b.lines) - n; i < len(b.lines); i++ {
			b.lines[i] = "" // release references
		}
		b.lines = b.lines[:len(b.lines)-n]
	}
	b.size -= len(removed)
	return removed
}

// Replace deletes [a, c) and inserts s, returning the removed text and the
// end of the inserted text.
func (b *Buffer) Replace(a, c Pos, s string) (string, Pos) {
	if c.Less(a) {
		a, c = c, a
	}
	removed := b.Delete(a, c)
	end := b.Insert(a, s)
	return removed, end
}

// OffsetOf converts a position to a byte offset in Text().
func (b *Buffer) OffsetOf(p Pos) int {
	p = b.Clamp(p)
	off := 0
	for i := 0; i < p.Line; i++ {
		off += len(b.lines[i]) + 1
	}
	return off + p.Col
}

// PosOf converts a byte offset in Text() to a position.
func (b *Buffer) PosOf(off int) Pos {
	if off < 0 {
		return Pos{}
	}
	for i, l := range b.lines {
		if off <= len(l) {
			return b.Clamp(Pos{i, off})
		}
		off -= len(l) + 1
	}
	return b.End()
}
