package editor

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"codevim/internal/buffer"
)

var closers = map[rune]rune{'(': ')', '[': ']', '{': '}', '"': '"', '\'': '\'', '`': '`'}

func isCloser(r rune) bool {
	switch r {
	case ')', ']', '}', '"', '\'', '`':
		return true
	}
	return false
}

func isQuote(r rune) bool { return r == '"' || r == '\'' || r == '`' }

// transaction runs fn as one undo group and normalizes cursors afterwards.
func (v *View) transaction(kind EditKind, fn func()) {
	v.Doc.Begin(kind, v.snapshot())
	fn()
	v.normalize()
	v.Doc.End(v.snapshot())
}

func (v *View) setCaret(i int, p Pos) {
	v.Cursors[i].Pos = p
	v.Cursors[i].Anchor = p
	v.Cursors[i].Goal = -1
}

// deleteSelection removes cursor i's selection, if any.
func (v *View) deleteSelection(i int) {
	c := v.Cursors[i]
	if !c.HasSelection() {
		return
	}
	s, e := c.Range()
	v.Doc.Delete(s, e)
	v.setCaret(i, s)
}

func runeBefore(line string, col int) rune {
	if col <= 0 {
		return 0
	}
	r, _ := utf8.DecodeLastRuneInString(line[:col])
	return r
}

func runeAt(line string, col int) rune {
	if col >= len(line) {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(line[col:])
	return r
}

// Type inserts a typed character at every cursor, handling auto-closing of
// brackets and quotes, typing over auto-inserted closers and wrapping
// selections.
func (v *View) Type(r rune) {
	if r == '\n' || r == '\r' {
		v.Newline()
		return
	}
	if r == '\t' {
		v.Tab()
		return
	}
	v.transaction(KindType, func() {
		for i := range v.Cursors {
			v.typeAt(i, r)
		}
	})
}

func (v *View) typeAt(i int, r rune) {
	c := v.Cursors[i]
	ch := string(r)
	closer, opens := closers[r]
	if c.HasSelection() {
		s, e := c.Range()
		if v.Opts.AutoClose && opens {
			v.Doc.Insert(e, string(closer))
			v.Doc.Insert(s, ch)
			// Keep the original text selected inside the new brackets.
			ns := Pos{Line: s.Line, Col: s.Col + len(ch)}
			ne := e
			if e.Line == s.Line {
				ne.Col += len(ch)
			}
			v.Cursors[i].Anchor, v.Cursors[i].Pos = ns, ne
			return
		}
		v.deleteSelection(i)
		c = v.Cursors[i]
	}
	line := v.Doc.Line(c.Pos.Line)
	next := runeAt(line, c.Pos.Col)
	prev := runeBefore(line, c.Pos.Col)
	if v.Opts.AutoClose {
		// Type over a closer that is already there.
		if isCloser(r) && next == r && (!isQuote(r) || prev != '\\') {
			v.setCaret(i, Pos{Line: c.Pos.Line, Col: c.Pos.Col + len(ch)})
			return
		}
		if opens && v.shouldAutoClose(r, prev, next) {
			v.Doc.Insert(c.Pos, ch+string(closer))
			v.setCaret(i, Pos{Line: c.Pos.Line, Col: c.Pos.Col + len(ch)})
			return
		}
	}
	end := v.Doc.Insert(c.Pos, ch).NewEnd
	v.setCaret(i, end)
}

func (v *View) shouldAutoClose(r, prev, next rune) bool {
	if next != 0 && !unicode.IsSpace(next) && !strings.ContainsRune(")]},;:", next) {
		return false
	}
	if isQuote(r) {
		if buffer.IsWordRune(prev) || prev == r || prev == '\\' {
			return false
		}
		// Apostrophes in prose and Rust lifetimes are common.
		if r == '\'' && (v.Doc.Language == "Markdown" || v.Doc.Language == "plaintext" || v.Doc.Language == "Rust") {
			return false
		}
	}
	return true
}

// InsertText inserts text at every cursor (paste, IME, programmatic input)
// without auto-closing.
func (v *View) InsertText(text string) {
	if text == "" {
		return
	}
	v.transaction(KindOther, func() {
		for i := range v.Cursors {
			v.deleteSelection(i)
			end := v.Doc.Insert(v.Cursors[i].Pos, text).NewEnd
			v.setCaret(i, end)
		}
	})
}

// Complete replaces, at every caret, the word before it with text (a
// suggestion being accepted). With replaceWord the rest of the word after
// the caret is replaced too. The caret ends caretBack bytes before the end
// of the inserted text, so that it can land between "()". It is one undo
// step.
func (v *View) Complete(text string, replaceWord bool, caretBack int) {
	v.transaction(KindOther, func() {
		for i := range v.Cursors {
			v.deleteSelection(i)
			p := v.Cursors[i].Pos
			line := v.Doc.Line(p.Line)
			s, e := p.Col, p.Col
			for s > 0 {
				r, sz := utf8.DecodeLastRuneInString(line[:s])
				if !buffer.IsWordRune(r) {
					break
				}
				s -= sz
			}
			for replaceWord && e < len(line) {
				r, sz := utf8.DecodeRuneInString(line[e:])
				if !buffer.IsWordRune(r) {
					break
				}
				e += sz
			}
			end := v.Doc.Replace(Pos{Line: p.Line, Col: s}, Pos{Line: p.Line, Col: e}, text).NewEnd
			end.Col = max(end.Col-caretBack, s)
			v.setCaret(i, end)
		}
	})
}

// Newline splits the line at every cursor with automatic indentation.
func (v *View) Newline() {
	v.transaction(KindOther, func() {
		for i := range v.Cursors {
			v.newlineAt(i)
		}
	})
}

func (v *View) newlineAt(i int) {
	v.deleteSelection(i)
	p := v.Cursors[i].Pos
	line := v.Doc.Line(p.Line)
	if !v.Opts.AutoIndent {
		v.setCaret(i, v.Doc.Insert(p, "\n").NewEnd)
		return
	}
	indent := buffer.LeadingWhitespace(line)
	if len(indent) > p.Col {
		indent = indent[:p.Col]
	}
	before := strings.TrimRight(line[:p.Col], " \t")
	// Drop whitespace after the caret so the new line starts at the indent.
	after := line[p.Col:]
	trimmedAfter := strings.TrimLeft(after, " \t")
	if n := len(after) - len(trimmedAfter); n > 0 {
		v.Doc.Delete(p, Pos{Line: p.Line, Col: p.Col + n})
	}
	// A line that only had whitespace becomes empty.
	if before == "" && p.Col > 0 {
		v.Doc.Delete(Pos{Line: p.Line}, p)
		p = Pos{Line: p.Line}
	} else if trail := len(line[:p.Col]) - len(before); trail > 0 && before != "" {
		// Remove trailing whitespace left on the current line.
		start := Pos{Line: p.Line, Col: len(before)}
		v.Doc.Delete(start, p)
		p = start
	}
	unit := v.Doc.IndentUnit()
	last := runeBefore(before, len(before))
	opener := last == '{' || last == '[' || last == '('
	if last == ':' && (v.Doc.Language == "Python" || v.Doc.Language == "YAML") {
		opener = true
	}
	first := runeAt(trimmedAfter, 0)
	if opener && first != 0 && closers[last] == first {
		text := "\n" + indent + unit + "\n" + indent
		v.Doc.Insert(p, text)
		v.setCaret(i, Pos{Line: p.Line + 1, Col: len(indent) + len(unit)})
		return
	}
	newIndent := indent
	if opener {
		newIndent += unit
	} else if isCloser(first) && first != '"' && first != '\'' && first != '`' {
		// Caret before a closer on an otherwise indented line: keep indent.
		newIndent = indent
	}
	v.setCaret(i, v.Doc.Insert(p, "\n"+newIndent).NewEnd)
}

// InsertLineBelow starts a new line after the current one (Shift+Enter).
func (v *View) InsertLineBelow() {
	v.transaction(KindOther, func() {
		for i := range v.Cursors {
			ln := v.Cursors[i].Pos.Line
			v.setCaret(i, Pos{Line: ln, Col: len(v.Doc.Line(ln))})
			v.newlineAt(i)
		}
	})
}

// InsertLineAbove starts a new line before the current one.
func (v *View) InsertLineAbove() {
	v.transaction(KindOther, func() {
		for i := range v.Cursors {
			ln := v.Cursors[i].Pos.Line
			indent := buffer.LeadingWhitespace(v.Doc.Line(ln))
			v.Doc.Insert(Pos{Line: ln}, indent+"\n")
			v.setCaret(i, Pos{Line: ln, Col: len(indent)})
		}
	})
}

// Backspace deletes the selection or the grapheme before each cursor.
func (v *View) Backspace() {
	v.transaction(KindBackspace, func() {
		for i := range v.Cursors {
			c := v.Cursors[i]
			if c.HasSelection() {
				v.deleteSelection(i)
				continue
			}
			p := c.Pos
			if p.Col == 0 {
				if p.Line > 0 {
					prev := Pos{Line: p.Line - 1, Col: len(v.Doc.Line(p.Line - 1))}
					v.Doc.Delete(prev, p)
					v.setCaret(i, prev)
				}
				continue
			}
			line := v.Doc.Line(p.Line)
			prevR, nextR := runeBefore(line, p.Col), runeAt(line, p.Col)
			if v.Opts.AutoClose && nextR != 0 && closers[prevR] == nextR {
				start := Pos{Line: p.Line, Col: p.Col - utf8.RuneLen(prevR)}
				v.Doc.Delete(start, Pos{Line: p.Line, Col: p.Col + utf8.RuneLen(nextR)})
				v.setCaret(i, start)
				continue
			}
			// In leading spaces, delete back to the previous indent stop.
			lead := buffer.LeadingWhitespace(line)
			if !v.Doc.UseTabs && p.Col <= len(lead) && strings.Trim(line[:p.Col], " ") == "" {
				tw := v.Doc.TabWidth
				if tw < 1 {
					tw = 4
				}
				n := p.Col % tw
				if n == 0 {
					n = tw
				}
				if n > p.Col {
					n = p.Col
				}
				start := Pos{Line: p.Line, Col: p.Col - n}
				v.Doc.Delete(start, p)
				v.setCaret(i, start)
				continue
			}
			start := Pos{Line: p.Line, Col: buffer.PrevBoundary(line, p.Col)}
			v.Doc.Delete(start, p)
			v.setCaret(i, start)
		}
	})
}

// DeleteForward deletes the selection or the grapheme after each cursor.
func (v *View) DeleteForward() {
	v.transaction(KindDelete, func() {
		for i := range v.Cursors {
			c := v.Cursors[i]
			if c.HasSelection() {
				v.deleteSelection(i)
				continue
			}
			p := c.Pos
			end := v.right(p)
			v.Doc.Delete(p, end)
			v.setCaret(i, p)
		}
	})
}

// DeleteWordLeft deletes to the start of the previous word.
func (v *View) DeleteWordLeft() {
	v.transaction(KindOther, func() {
		for i := range v.Cursors {
			if v.Cursors[i].HasSelection() {
				v.deleteSelection(i)
				continue
			}
			p := v.Cursors[i].Pos
			s := v.wordLeft(p)
			v.Doc.Delete(s, p)
			v.setCaret(i, s)
		}
	})
}

// DeleteWordRight deletes to the end of the next word.
func (v *View) DeleteWordRight() {
	v.transaction(KindOther, func() {
		for i := range v.Cursors {
			if v.Cursors[i].HasSelection() {
				v.deleteSelection(i)
				continue
			}
			p := v.Cursors[i].Pos
			v.Doc.Delete(p, v.wordRight(p))
			v.setCaret(i, p)
		}
	})
}

// Tab indents selected lines, or inserts indentation at each caret.
func (v *View) Tab() {
	if v.HasSelection() {
		v.Indent()
		return
	}
	v.transaction(KindType, func() {
		for i := range v.Cursors {
			p := v.Cursors[i].Pos
			text := "\t"
			if !v.Doc.UseTabs {
				tw := v.Doc.TabWidth
				if tw < 1 {
					tw = 4
				}
				vc := buffer.VisualCol(v.Doc.Line(p.Line), p.Col, tw)
				text = spaces(tw - vc%tw)
			}
			v.setCaret(i, v.Doc.Insert(p, text).NewEnd)
		}
	})
}

// lineBlocks returns the disjoint line ranges covered by the cursors.
// A multi-line selection ending at column 0 excludes that last line.
func (v *View) lineBlocks() [][2]int {
	var blocks [][2]int
	for _, c := range v.Cursors {
		s, e := c.Range()
		last := e.Line
		if e.Col == 0 && e.Line > s.Line {
			last--
		}
		if n := len(blocks); n > 0 && blocks[n-1][1] >= s.Line {
			if last > blocks[n-1][1] {
				blocks[n-1][1] = last
			}
			continue
		}
		blocks = append(blocks, [2]int{s.Line, last})
	}
	return blocks
}

// Indent adds one indentation level to every line touched by a cursor.
func (v *View) Indent() {
	unit := v.Doc.IndentUnit()
	v.transaction(KindOther, func() {
		for _, b := range v.lineBlocks() {
			for ln := b[0]; ln <= b[1]; ln++ {
				if v.Doc.Line(ln) == "" && b[0] != b[1] {
					continue
				}
				v.Doc.Insert(Pos{Line: ln}, unit)
			}
		}
	})
}

// Unindent removes one indentation level from every line touched by a cursor.
func (v *View) Unindent() {
	tw := v.Doc.TabWidth
	if tw < 1 {
		tw = 4
	}
	v.transaction(KindOther, func() {
		for _, b := range v.lineBlocks() {
			for ln := b[0]; ln <= b[1]; ln++ {
				line := v.Doc.Line(ln)
				n := 0
				if strings.HasPrefix(line, "\t") {
					n = 1
				} else {
					for n < tw && n < len(line) && line[n] == ' ' {
						n++
					}
				}
				if n > 0 {
					v.Doc.Delete(Pos{Line: ln}, Pos{Line: ln, Col: n})
				}
			}
		}
	})
}

// Undo reverts the last edit group and restores its cursors.
func (v *View) Undo() bool {
	snap, ok := v.Doc.Undo()
	if !ok {
		return false
	}
	if cs, ok := snap.([]Cursor); ok {
		v.SetCursors(cs)
	}
	v.ScrollToCursor()
	return true
}

// Redo re-applies the last undone group.
func (v *View) Redo() bool {
	snap, ok := v.Doc.Redo()
	if !ok {
		return false
	}
	if cs, ok := snap.([]Cursor); ok {
		v.SetCursors(cs)
	}
	v.ScrollToCursor()
	return true
}

// --- clipboard -------------------------------------------------------------

// Copy returns the text to put on the clipboard. Without any selection the
// current lines are copied (linewise).
func (v *View) Copy() (text string, linewise bool) {
	if !v.HasSelection() {
		var parts []string
		seen := map[int]bool{}
		for _, c := range v.Cursors {
			if seen[c.Pos.Line] {
				continue
			}
			seen[c.Pos.Line] = true
			parts = append(parts, v.Doc.Line(c.Pos.Line)+"\n")
		}
		return strings.Join(parts, ""), true
	}
	var parts []string
	for _, c := range v.Cursors {
		if c.HasSelection() {
			s, e := c.Range()
			parts = append(parts, v.Doc.buf.Slice(s, e))
		}
	}
	return strings.Join(parts, "\n"), false
}

// Cut copies like Copy and removes the copied text.
func (v *View) Cut() (string, bool) {
	text, linewise := v.Copy()
	if linewise {
		v.DeleteLines()
		return text, true
	}
	v.transaction(KindOther, func() {
		for i := range v.Cursors {
			v.deleteSelection(i)
		}
	})
	return text, false
}

// Paste inserts clipboard text. Linewise text goes above the current line;
// when the number of lines equals the number of cursors, each cursor gets one.
func (v *View) Paste(text string, linewise bool) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if text == "" {
		return
	}
	if linewise && !v.HasSelection() {
		v.transaction(KindOther, func() {
			done := map[int]bool{}
			for i := range v.Cursors {
				ln := v.Cursors[i].Pos.Line
				if done[ln] {
					continue
				}
				done[ln] = true
				v.Doc.Insert(Pos{Line: ln}, text)
			}
		})
		return
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(v.Cursors) > 1 && len(lines) == len(v.Cursors) {
		v.transaction(KindOther, func() {
			for i := range v.Cursors {
				v.deleteSelection(i)
				v.setCaret(i, v.Doc.Insert(v.Cursors[i].Pos, lines[i]).NewEnd)
			}
		})
		return
	}
	v.InsertText(text)
}
