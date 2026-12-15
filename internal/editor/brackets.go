package editor

var bracketPairs = map[byte]byte{'(': ')', '[': ']', '{': '}', ')': '(', ']': '[', '}': '{'}

func isOpenBracket(b byte) bool { return b == '(' || b == '[' || b == '{' }

// SkipFunc reports whether the byte at (line, col) is inside a string or
// comment and should be ignored for bracket matching. It may be nil.
type SkipFunc func(line, col int) bool

// MatchBracket finds the bracket matching the one at or just before p,
// scanning at most maxLines lines. It returns the positions of both brackets.
func (d *Document) MatchBracket(p Pos, maxLines int, skip SkipFunc) (Pos, Pos, bool) {
	line := d.Line(p.Line)
	try := []int{p.Col, p.Col - 1}
	for _, col := range try {
		if col < 0 || col >= len(line) {
			continue
		}
		b := line[col]
		if _, ok := bracketPairs[b]; !ok {
			continue
		}
		if skip != nil && skip(p.Line, col) {
			continue
		}
		at := Pos{Line: p.Line, Col: col}
		if m, ok := d.scanBracket(at, b, maxLines, skip); ok {
			return at, m, true
		}
	}
	return Pos{}, Pos{}, false
}

func (d *Document) scanBracket(at Pos, b byte, maxLines int, skip SkipFunc) (Pos, bool) {
	want := bracketPairs[b]
	depth := 0
	if isOpenBracket(b) {
		for ln := at.Line; ln < d.LineCount() && ln <= at.Line+maxLines; ln++ {
			line := d.Line(ln)
			start := 0
			if ln == at.Line {
				start = at.Col + 1
			}
			for i := start; i < len(line); i++ {
				c := line[i]
				if c != b && c != want {
					continue
				}
				if skip != nil && skip(ln, i) {
					continue
				}
				if c == b {
					depth++
				} else if depth == 0 {
					return Pos{Line: ln, Col: i}, true
				} else {
					depth--
				}
			}
		}
		return Pos{}, false
	}
	for ln := at.Line; ln >= 0 && ln >= at.Line-maxLines; ln-- {
		line := d.Line(ln)
		start := len(line) - 1
		if ln == at.Line {
			start = at.Col - 1
		}
		for i := start; i >= 0; i-- {
			c := line[i]
			if c != b && c != want {
				continue
			}
			if skip != nil && skip(ln, i) {
				continue
			}
			if c == b {
				depth++
			} else if depth == 0 {
				return Pos{Line: ln, Col: i}, true
			} else {
				depth--
			}
		}
	}
	return Pos{}, false
}

// JumpToMatchingBracket moves the primary caret to the matching bracket.
func (v *View) JumpToMatchingBracket(skip SkipFunc) bool {
	p := v.Primary().Pos
	a, b, ok := v.Doc.MatchBracket(p, 10000, skip)
	if !ok {
		return false
	}
	target := b
	if a.Col == p.Col-1 && a.Line == p.Line && !isOpenBracket(v.Doc.Line(a.Line)[a.Col]) {
		// Caret after a closer: land before the opener.
		target = b
	} else if isOpenBracket(v.Doc.Line(a.Line)[a.Col]) {
		target = Pos{Line: b.Line, Col: b.Col + 1}
	}
	v.SetCursor(target)
	v.Doc.SealUndo()
	v.ScrollToCursor()
	return true
}
