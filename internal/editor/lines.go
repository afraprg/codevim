package editor

import (
	"strings"

	"codevim/internal/buffer"
)

// Duplicate duplicates each selection, or the current line(s) without one.
func (v *View) Duplicate() {
	v.transaction(KindOther, func() {
		if v.HasSelection() {
			for i := range v.Cursors {
				c := v.Cursors[i]
				if !c.HasSelection() {
					continue
				}
				s, e := c.Range()
				text := v.Doc.buf.Slice(s, e)
				ch := v.Doc.Insert(e, text)
				v.Cursors[i].Anchor, v.Cursors[i].Pos = ch.Start, ch.NewEnd
			}
			return
		}
		blocks := v.lineBlocks()
		for bi := len(blocks) - 1; bi >= 0; bi-- {
			b := blocks[bi]
			text := v.Doc.buf.Slice(Pos{Line: b[0]}, Pos{Line: b[1], Col: len(v.Doc.Line(b[1]))})
			v.Doc.Insert(Pos{Line: b[1], Col: len(v.Doc.Line(b[1]))}, "\n"+text)
			n := b[1] - b[0] + 1
			for i := range v.Cursors {
				if l := v.Cursors[i].Pos.Line; l >= b[0] && l <= b[1] {
					v.Cursors[i].Pos.Line += n
					v.Cursors[i].Anchor.Line += n
				}
			}
		}
	})
}

// DeleteLines removes every line touched by a cursor.
func (v *View) DeleteLines() {
	v.transaction(KindOther, func() {
		blocks := v.lineBlocks()
		for bi := len(blocks) - 1; bi >= 0; bi-- {
			b := blocks[bi]
			goal := -1
			for _, c := range v.Cursors {
				if c.Pos.Line >= b[0] && c.Pos.Line <= b[1] {
					goal = buffer.VisualCol(v.Doc.Line(c.Pos.Line), c.Pos.Col, v.Doc.TabWidth)
					break
				}
			}
			last := v.Doc.LineCount() - 1
			var start, end Pos
			switch {
			case b[1] < last:
				start, end = Pos{Line: b[0]}, Pos{Line: b[1] + 1}
			case b[0] > 0:
				start = Pos{Line: b[0] - 1, Col: len(v.Doc.Line(b[0] - 1))}
				end = Pos{Line: b[1], Col: len(v.Doc.Line(b[1]))}
			default:
				start, end = Pos{}, Pos{Line: b[1], Col: len(v.Doc.Line(b[1]))}
			}
			v.Doc.Delete(start, end)
			target := b[0]
			if target >= v.Doc.LineCount() {
				target = v.Doc.LineCount() - 1
			}
			col := 0
			if goal > 0 {
				col = buffer.ColForVisual(v.Doc.Line(target), goal, v.Doc.TabWidth)
			}
			for i := range v.Cursors {
				if v.Cursors[i].Pos == start || v.Cursors[i].Pos.Line == target {
					v.setCaret(i, Pos{Line: target, Col: col})
				}
			}
		}
	})
}

// MoveLinesUp swaps the lines touched by cursors with the line above.
func (v *View) MoveLinesUp() { v.moveLines(-1) }

// MoveLinesDown swaps the lines touched by cursors with the line below.
func (v *View) MoveLinesDown() { v.moveLines(1) }

func (v *View) moveLines(dir int) {
	blocks := v.lineBlocks()
	if len(blocks) == 0 {
		return
	}
	if dir < 0 && blocks[0][0] == 0 {
		return
	}
	if dir > 0 && blocks[len(blocks)-1][1] >= v.Doc.LineCount()-1 {
		return
	}
	saved := v.snapshot()
	v.transaction(KindOther, func() {
		order := make([]int, len(blocks))
		for i := range order {
			if dir < 0 {
				order[i] = i
			} else {
				order[i] = len(blocks) - 1 - i
			}
		}
		for _, bi := range order {
			b := blocks[bi]
			lines := make([]string, 0, b[1]-b[0]+1)
			for l := b[0]; l <= b[1]; l++ {
				lines = append(lines, v.Doc.Line(l))
			}
			block := strings.Join(lines, "\n")
			if dir < 0 {
				other := v.Doc.Line(b[0] - 1)
				start := Pos{Line: b[0] - 1}
				end := Pos{Line: b[1], Col: len(v.Doc.Line(b[1]))}
				v.Doc.Replace(start, end, block+"\n"+other)
			} else {
				other := v.Doc.Line(b[1] + 1)
				start := Pos{Line: b[0]}
				end := Pos{Line: b[1] + 1, Col: len(other)}
				v.Doc.Replace(start, end, other+"\n"+block)
			}
		}
		// Restore cursors shifted by one line.
		cs := make([]Cursor, len(saved))
		for i, c := range saved {
			c.Pos.Line += dir
			c.Anchor.Line += dir
			cs[i] = c
		}
		v.Cursors = cs
	})
}

// ToggleComment comments or uncomments the lines touched by cursors.
func (v *View) ToggleComment() {
	style := v.Doc.Comment
	if style.Line == "" && style.BlockStart == "" {
		return
	}
	single := len(v.Cursors) == 1 && !v.Cursors[0].HasSelection()
	v.transaction(KindOther, func() {
		for _, b := range v.lineBlocks() {
			if style.Line != "" {
				v.toggleLineComment(b, style.Line)
			} else {
				v.toggleBlockComment(b, style.BlockStart, style.BlockEnd)
			}
		}
	})
	if single {
		v.MoveDown(false)
	}
}

func (v *View) toggleLineComment(b [2]int, tok string) {
	allCommented := true
	minIndent := -1
	for l := b[0]; l <= b[1]; l++ {
		line := v.Doc.Line(l)
		t := strings.TrimLeft(line, " \t")
		if t == "" {
			continue
		}
		if !strings.HasPrefix(t, tok) {
			allCommented = false
		}
		if ind := len(line) - len(t); minIndent < 0 || ind < minIndent {
			minIndent = ind
		}
	}
	if minIndent < 0 {
		// Only blank lines: comment them at column 0.
		minIndent = 0
		allCommented = false
	}
	for l := b[0]; l <= b[1]; l++ {
		line := v.Doc.Line(l)
		t := strings.TrimLeft(line, " \t")
		if allCommented {
			if t == "" {
				continue
			}
			at := len(line) - len(t)
			n := len(tok)
			if strings.HasPrefix(t[len(tok):], " ") {
				n++
			}
			v.Doc.Delete(Pos{Line: l, Col: at}, Pos{Line: l, Col: at + n})
			continue
		}
		if t == "" && b[0] != b[1] {
			continue
		}
		col := minIndent
		if col > len(line) {
			col = len(line)
		}
		v.Doc.Insert(Pos{Line: l, Col: col}, tok+" ")
	}
}

func (v *View) toggleBlockComment(b [2]int, open, close string) {
	allCommented := true
	for l := b[0]; l <= b[1]; l++ {
		t := strings.TrimSpace(v.Doc.Line(l))
		if t == "" {
			continue
		}
		if !strings.HasPrefix(t, open) || !strings.HasSuffix(t, close) {
			allCommented = false
		}
	}
	for l := b[0]; l <= b[1]; l++ {
		line := v.Doc.Line(l)
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		start := len(line) - len(strings.TrimLeft(line, " \t"))
		end := len(strings.TrimRight(line, " \t"))
		if allCommented {
			inner := strings.TrimSuffix(strings.TrimPrefix(t, open), close)
			inner = strings.TrimSuffix(strings.TrimPrefix(inner, " "), " ")
			v.Doc.Replace(Pos{Line: l, Col: start}, Pos{Line: l, Col: end}, inner)
			continue
		}
		v.Doc.Insert(Pos{Line: l, Col: end}, " "+close)
		v.Doc.Insert(Pos{Line: l, Col: start}, open+" ")
	}
}
