package editor

import (
	"codevim/internal/buffer"
)

// moveEach moves every cursor with fn. When extend is false the selection is
// dropped. keepGoal keeps the sticky column (vertical moves).
func (v *View) moveEach(extend, keepGoal bool, fn func(c Cursor) Pos) {
	for i := range v.Cursors {
		c := v.Cursors[i]
		np := v.Doc.buf.Clamp(fn(c))
		c.Pos = np
		if !extend {
			c.Anchor = np
		}
		if !keepGoal {
			c.Goal = -1
		}
		v.Cursors[i] = c
	}
	v.normalize()
	v.Doc.SealUndo()
}

func (v *View) left(p Pos) Pos {
	if p.Col > 0 {
		return Pos{Line: p.Line, Col: buffer.PrevBoundary(v.Doc.Line(p.Line), p.Col)}
	}
	if p.Line > 0 {
		return Pos{Line: p.Line - 1, Col: len(v.Doc.Line(p.Line - 1))}
	}
	return p
}

func (v *View) right(p Pos) Pos {
	line := v.Doc.Line(p.Line)
	if p.Col < len(line) {
		return Pos{Line: p.Line, Col: buffer.NextBoundary(line, p.Col)}
	}
	if p.Line+1 < v.Doc.LineCount() {
		return Pos{Line: p.Line + 1}
	}
	return p
}

// MoveLeft moves one grapheme left; without extend a selection collapses to its start.
func (v *View) MoveLeft(extend bool) {
	v.moveEach(extend, false, func(c Cursor) Pos {
		if !extend && c.HasSelection() {
			s, _ := c.Range()
			return s
		}
		return v.left(c.Pos)
	})
}

// MoveRight moves one grapheme right; without extend a selection collapses to its end.
func (v *View) MoveRight(extend bool) {
	v.moveEach(extend, false, func(c Cursor) Pos {
		if !extend && c.HasSelection() {
			_, e := c.Range()
			return e
		}
		return v.right(c.Pos)
	})
}

func (v *View) vertical(c *Cursor, delta int) Pos {
	if c.Goal < 0 {
		c.Goal = v.visualColInRow(c.Pos)
	}
	p := c.Pos
	for ; delta < 0; delta++ {
		rows := v.Rows(p.Line)
		r := rowOf(rows, p.Col)
		switch {
		case r > 0:
			p = Pos{Line: p.Line, Col: v.colAtRow(p.Line, r-1, c.Goal)}
		case p.Line > 0:
			prev := v.Rows(p.Line - 1)
			p = Pos{Line: p.Line - 1, Col: v.colAtRow(p.Line-1, len(prev)-1, c.Goal)}
		default:
			return Pos{}
		}
	}
	for ; delta > 0; delta-- {
		rows := v.Rows(p.Line)
		r := rowOf(rows, p.Col)
		switch {
		case r+1 < len(rows):
			p = Pos{Line: p.Line, Col: v.colAtRow(p.Line, r+1, c.Goal)}
		case p.Line+1 < v.Doc.LineCount():
			p = Pos{Line: p.Line + 1, Col: v.colAtRow(p.Line+1, 0, c.Goal)}
		default:
			return Pos{Line: p.Line, Col: len(v.Doc.Line(p.Line))}
		}
	}
	return p
}

func (v *View) moveVertical(delta int, extend bool) {
	for i := range v.Cursors {
		c := v.Cursors[i]
		if !extend && c.HasSelection() {
			s, e := c.Range()
			if delta < 0 {
				c.Pos = s
			} else {
				c.Pos = e
			}
		}
		c.Pos = v.vertical(&c, delta)
		if !extend {
			c.Anchor = c.Pos
		}
		v.Cursors[i] = c
	}
	v.normalize()
	v.Doc.SealUndo()
}

// MoveUp moves one visual row up.
func (v *View) MoveUp(extend bool) { v.moveVertical(-1, extend) }

// MoveDown moves one visual row down.
func (v *View) MoveDown(extend bool) { v.moveVertical(1, extend) }

// PageUp moves the cursors and the viewport one page up.
func (v *View) PageUp(extend bool) {
	n := v.Height - 1
	if n < 1 {
		n = 1
	}
	v.scrollRows(-n)
	v.moveVertical(-n, extend)
}

// PageDown moves the cursors and the viewport one page down.
func (v *View) PageDown(extend bool) {
	n := v.Height - 1
	if n < 1 {
		n = 1
	}
	v.scrollRows(n)
	v.moveVertical(n, extend)
}

// WordLeft moves to the start of the previous word.
func (v *View) WordLeft(extend bool) {
	v.moveEach(extend, false, func(c Cursor) Pos { return v.wordLeft(c.Pos) })
}

// WordRight moves to the end of the next word.
func (v *View) WordRight(extend bool) {
	v.moveEach(extend, false, func(c Cursor) Pos { return v.wordRight(c.Pos) })
}

func (v *View) wordLeft(p Pos) Pos {
	if p.Col == 0 {
		return v.left(p)
	}
	return Pos{Line: p.Line, Col: buffer.WordLeft(v.Doc.Line(p.Line), p.Col)}
}

func (v *View) wordRight(p Pos) Pos {
	line := v.Doc.Line(p.Line)
	if p.Col >= len(line) {
		return v.right(p)
	}
	return Pos{Line: p.Line, Col: buffer.WordRight(line, p.Col)}
}

// LineStart toggles between the first non-blank character and column 0.
func (v *View) LineStart(extend bool) {
	v.moveEach(extend, false, func(c Cursor) Pos {
		line := v.Doc.Line(c.Pos.Line)
		ind := len(buffer.LeadingWhitespace(line))
		if v.Opts.WordWrap {
			rows := v.Rows(c.Pos.Line)
			if r := rowOf(rows, c.Pos.Col); r > 0 {
				if c.Pos.Col != rows[r] {
					return Pos{Line: c.Pos.Line, Col: rows[r]}
				}
			}
		}
		if c.Pos.Col == ind {
			return Pos{Line: c.Pos.Line}
		}
		return Pos{Line: c.Pos.Line, Col: ind}
	})
}

// LineEnd moves to the end of the line.
func (v *View) LineEnd(extend bool) {
	v.moveEach(extend, false, func(c Cursor) Pos {
		return Pos{Line: c.Pos.Line, Col: len(v.Doc.Line(c.Pos.Line))}
	})
}

// DocStart moves to the beginning of the document.
func (v *View) DocStart(extend bool) {
	v.collapseToPrimary()
	v.moveEach(extend, false, func(Cursor) Pos { return Pos{} })
}

// DocEnd moves to the end of the document.
func (v *View) DocEnd(extend bool) {
	v.collapseToPrimary()
	v.moveEach(extend, false, func(Cursor) Pos { return v.Doc.buf.End() })
}

// GoTo places a single caret at line/col (0-based; col in display columns,
// clamped) and centers it.
func (v *View) GoTo(line, vcol int) {
	if line < 0 {
		line = 0
	}
	if line >= v.Doc.LineCount() {
		line = v.Doc.LineCount() - 1
	}
	col := buffer.ColForVisual(v.Doc.Line(line), vcol, v.Doc.TabWidth)
	v.SetCursor(Pos{Line: line, Col: col})
	v.Doc.SealUndo()
	v.CenterOn(v.Primary().Pos)
}

// SelectAll selects the whole document.
func (v *View) SelectAll() {
	v.SetSelection(Pos{}, v.Doc.buf.End())
	v.Doc.SealUndo()
}

// SelectWordAt selects the word at p (double click).
func (v *View) SelectWordAt(p Pos) {
	p = v.Doc.buf.Clamp(p)
	line := v.Doc.Line(p.Line)
	if s, e, ok := buffer.WordAt(line, p.Col); ok {
		v.SetSelection(Pos{Line: p.Line, Col: s}, Pos{Line: p.Line, Col: e})
		return
	}
	v.SetCursor(p)
}

// SelectLine selects whole line n including its line break.
func (v *View) SelectLine(n int) {
	end := Pos{Line: n + 1}
	if n+1 >= v.Doc.LineCount() {
		end = Pos{Line: n, Col: len(v.Doc.Line(n))}
	}
	v.SetSelection(Pos{Line: n}, end)
}

// ExtendTo moves the primary cursor to p keeping its anchor (shift+click, drag).
func (v *View) ExtendTo(p Pos) {
	c := v.Primary()
	v.SetSelection(c.Anchor, p)
}

// Escape drops secondary cursors, or the selection if there is one cursor.
// It returns false if there was nothing to do.
func (v *View) Escape() bool {
	if len(v.Cursors) > 1 {
		v.collapseToPrimary()
		return true
	}
	c := v.Cursors[0]
	if c.HasSelection() {
		c.Anchor = c.Pos
		v.Cursors[0] = c
		return true
	}
	return false
}

func (v *View) collapseToPrimary() {
	p := v.Primary()
	v.Cursors = []Cursor{p}
}
