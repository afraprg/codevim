package editor

import (
	"strings"

	"codevim/internal/buffer"
)

// AddCursorAbove adds a caret one line above the topmost cursor.
func (v *View) AddCursorAbove() { v.addCursorVertical(-1) }

// AddCursorBelow adds a caret one line below the bottommost cursor.
func (v *View) AddCursorBelow() { v.addCursorVertical(1) }

func (v *View) addCursorVertical(dir int) {
	var ref Cursor
	if dir < 0 {
		ref = v.Cursors[0]
	} else {
		ref = v.Cursors[len(v.Cursors)-1]
	}
	line := ref.Pos.Line + dir
	if line < 0 || line >= v.Doc.LineCount() {
		return
	}
	goal := ref.Goal
	if goal < 0 {
		goal = buffer.VisualCol(v.Doc.Line(ref.Pos.Line), ref.Pos.Col, v.Doc.TabWidth)
	}
	col := buffer.ColForVisual(v.Doc.Line(line), goal, v.Doc.TabWidth)
	p := Pos{Line: line, Col: col}
	v.AddCursor(p, p)
	for i := range v.Cursors {
		if v.Cursors[i].Pos == p {
			v.Cursors[i].Goal = goal
		}
	}
}

// SelectNextOccurrence selects the word under the caret, or adds a cursor at
// the next occurrence of the primary selection. It returns false when there is
// nothing more to select.
func (v *View) SelectNextOccurrence() bool {
	prim := v.Primary()
	if !prim.HasSelection() {
		changed := false
		for i := range v.Cursors {
			c := v.Cursors[i]
			if c.HasSelection() {
				continue
			}
			line := v.Doc.Line(c.Pos.Line)
			if s, e, ok := buffer.WordAt(line, c.Pos.Col); ok {
				v.Cursors[i].Anchor = Pos{Line: c.Pos.Line, Col: s}
				v.Cursors[i].Pos = Pos{Line: c.Pos.Line, Col: e}
				v.occurrenceWord = [2]Pos{v.Cursors[i].Anchor, v.Cursors[i].Pos}
				changed = true
			}
		}
		v.wholeWordOccurrences = true
		v.normalize()
		return changed
	}
	if len(v.Cursors) == 1 {
		// A selection made by hand matches substrings; one made from the
		// caret by the previous call matches whole words.
		s, e := prim.Range()
		v.wholeWordOccurrences = v.occurrenceWord == [2]Pos{s, e}
	}
	needle := v.SelectedText()
	if needle == "" {
		return false
	}
	_, from := prim.Range()
	m, ok := v.findOccurrence(needle, from)
	if !ok {
		return false
	}
	v.AddCursor(m[0], m[1])
	v.ScrollToPos(m[1])
	v.Doc.SealUndo()
	return true
}

// UnselectOccurrence removes the most recently added occurrence.
func (v *View) UnselectOccurrence() {
	if len(v.Cursors) < 2 {
		return
	}
	idx := v.primaryIndex()
	v.Cursors = append(v.Cursors[:idx], v.Cursors[idx+1:]...)
	// The new primary is the cursor with the highest id.
	best := 0
	for i, c := range v.Cursors {
		if c.id > v.Cursors[best].id {
			best = i
		}
	}
	v.primary = v.Cursors[best].id
	v.ScrollToCursor()
}

// SelectAllOccurrences puts a cursor on every occurrence of the selection
// (or of the word under the caret).
func (v *View) SelectAllOccurrences() int {
	if !v.Primary().HasSelection() {
		v.collapseToPrimary()
		if !v.SelectNextOccurrence() {
			return 0
		}
	}
	needle := v.SelectedText()
	whole := v.wholeWordOccurrences
	var out []Cursor
	for ln := 0; ln < v.Doc.LineCount(); ln++ {
		line := v.Doc.Line(ln)
		off := 0
		for {
			i := strings.Index(line[off:], needle)
			if i < 0 {
				break
			}
			s, e := off+i, off+i+len(needle)
			off = e
			if whole && !isWholeWord(line, s, e) {
				continue
			}
			v.nextID++
			out = append(out, Cursor{Anchor: Pos{Line: ln, Col: s}, Pos: Pos{Line: ln, Col: e}, Goal: -1, id: v.nextID})
			if len(out) > 100000 {
				break
			}
		}
	}
	if len(out) == 0 {
		return 0
	}
	// Keep the primary where it was.
	pp := v.Primary().Pos
	v.Cursors = out
	v.primary = out[len(out)-1].id
	for _, c := range out {
		if c.Pos == pp {
			v.primary = c.id
		}
	}
	v.normalize()
	v.Doc.SealUndo()
	return len(v.Cursors)
}

func isWholeWord(line string, s, e int) bool {
	return !buffer.IsWordRune(runeBefore(line, s)) && !buffer.IsWordRune(runeAt(line, e))
}

// findOccurrence finds needle after from (wrapping) that is not already selected.
func (v *View) findOccurrence(needle string, from Pos) ([2]Pos, bool) {
	selected := map[Pos]bool{}
	for _, c := range v.Cursors {
		s, _ := c.Range()
		selected[s] = true
	}
	n := v.Doc.LineCount()
	multi := strings.Contains(needle, "\n")
	text := ""
	if multi {
		text = v.Doc.Text()
	}
	for pass := 0; pass < 2; pass++ {
		if multi {
			start := 0
			if pass == 0 {
				start = v.Doc.buf.OffsetOf(from)
			}
			for off := start; off <= len(text); {
				i := strings.Index(text[off:], needle)
				if i < 0 {
					break
				}
				s := v.Doc.buf.PosOf(off + i)
				e := v.Doc.buf.PosOf(off + i + len(needle))
				if !selected[s] {
					return [2]Pos{s, e}, true
				}
				off += i + 1
			}
			continue
		}
		startLine := 0
		if pass == 0 {
			startLine = from.Line
		}
		for ln := startLine; ln < n; ln++ {
			line := v.Doc.Line(ln)
			off := 0
			if pass == 0 && ln == from.Line {
				off = from.Col
			}
			for off <= len(line) {
				i := strings.Index(line[off:], needle)
				if i < 0 {
					break
				}
				s, e := off+i, off+i+len(needle)
				off = s + 1
				if v.wholeWordOccurrences && !isWholeWord(line, s, e) {
					continue
				}
				sp := Pos{Line: ln, Col: s}
				if !selected[sp] {
					return [2]Pos{sp, {Line: ln, Col: e}}, true
				}
			}
		}
	}
	return [2]Pos{}, false
}
