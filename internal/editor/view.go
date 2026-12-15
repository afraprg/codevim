package editor

import (
	"sort"

	"codevim/internal/buffer"
)

// Cursor is a caret with an optional selection between Anchor and Pos.
type Cursor struct {
	Pos    Pos
	Anchor Pos
	Goal   int // sticky visual column for vertical moves; -1 when unset
	id     int
}

// HasSelection reports whether the cursor selects text.
func (c Cursor) HasSelection() bool { return c.Pos != c.Anchor }

// Range returns the ordered selection range.
func (c Cursor) Range() (Pos, Pos) {
	if c.Anchor.Less(c.Pos) {
		return c.Anchor, c.Pos
	}
	return c.Pos, c.Anchor
}

// Options are per-view editing preferences.
type Options struct {
	AutoIndent   bool
	AutoClose    bool
	WordWrap     bool
	ScrollMargin int
}

// DefaultOptions returns sensible defaults.
func DefaultOptions() *Options {
	return &Options{AutoIndent: true, AutoClose: true, ScrollMargin: 3}
}

// View is one editor of a document: its cursors and scroll position.
type View struct {
	Doc  *Document
	Opts *Options

	Cursors []Cursor
	primary int // id of the primary cursor
	nextID  int

	TopLine int // first visible line
	TopRow  int // first visible wrapped row within TopLine
	LeftCol int // horizontal scroll in cells (no-wrap mode)
	Width   int // text area width in cells
	Height  int // text area height in rows

	// wholeWordOccurrences is set when "select next occurrence" started from
	// a caret (no selection) and therefore matches whole words only.
	wholeWordOccurrences bool
	occurrenceWord       [2]Pos

	unsubscribe func()
}

// NewView creates a view of doc and subscribes to its changes.
func NewView(doc *Document, opts *Options) *View {
	if opts == nil {
		opts = DefaultOptions()
	}
	v := &View{Doc: doc, Opts: opts, Width: 80, Height: 24}
	v.Cursors = []Cursor{{Goal: -1, id: 0}}
	v.nextID = 1
	v.unsubscribe = doc.AddListener(v.onChange)
	return v
}

// Close detaches the view from its document.
func (v *View) Close() {
	if v.unsubscribe != nil {
		v.unsubscribe()
		v.unsubscribe = nil
	}
}

// Primary returns the primary cursor.
func (v *View) Primary() Cursor { return v.Cursors[v.primaryIndex()] }

func (v *View) primaryIndex() int {
	for i, c := range v.Cursors {
		if c.id == v.primary {
			return i
		}
	}
	return len(v.Cursors) - 1
}

// SetCursor replaces all cursors with a single caret at p.
func (v *View) SetCursor(p Pos) {
	p = v.Doc.buf.Clamp(p)
	v.Cursors = []Cursor{{Pos: p, Anchor: p, Goal: -1, id: v.primary}}
}

// SetSelection replaces all cursors with one selection.
func (v *View) SetSelection(anchor, pos Pos) {
	anchor, pos = v.Doc.buf.Clamp(anchor), v.Doc.buf.Clamp(pos)
	v.Cursors = []Cursor{{Pos: pos, Anchor: anchor, Goal: -1, id: v.primary}}
}

// SetCursors replaces the cursor set (used by undo/redo and sessions).
func (v *View) SetCursors(cs []Cursor) {
	if len(cs) == 0 {
		return
	}
	v.Cursors = append([]Cursor(nil), cs...)
	for i := range v.Cursors {
		v.Cursors[i].Pos = v.Doc.buf.Clamp(v.Cursors[i].Pos)
		v.Cursors[i].Anchor = v.Doc.buf.Clamp(v.Cursors[i].Anchor)
	}
	v.normalize()
}

// AddCursor adds a caret (or selection) and makes it primary.
func (v *View) AddCursor(anchor, pos Pos) {
	id := v.nextID
	v.nextID++
	v.Cursors = append(v.Cursors, Cursor{Pos: v.Doc.buf.Clamp(pos), Anchor: v.Doc.buf.Clamp(anchor), Goal: -1, id: id})
	v.primary = id
	v.normalize()
}

// ToggleCursorAt adds a caret at p, or removes the caret already there.
func (v *View) ToggleCursorAt(p Pos) {
	p = v.Doc.buf.Clamp(p)
	if len(v.Cursors) > 1 {
		for i, c := range v.Cursors {
			if c.Pos == p && !c.HasSelection() {
				v.Cursors = append(v.Cursors[:i], v.Cursors[i+1:]...)
				if c.id == v.primary {
					v.primary = v.Cursors[len(v.Cursors)-1].id
				}
				return
			}
		}
	}
	v.AddCursor(p, p)
}

// snapshot copies the cursors for the undo history.
func (v *View) snapshot() []Cursor { return append([]Cursor(nil), v.Cursors...) }

// normalize sorts cursors and merges overlapping ones.
func (v *View) normalize() {
	if len(v.Cursors) == 0 {
		v.Cursors = []Cursor{{Goal: -1, id: v.primary}}
		return
	}
	sort.SliceStable(v.Cursors, func(i, j int) bool {
		si, _ := v.Cursors[i].Range()
		sj, _ := v.Cursors[j].Range()
		return si.Less(sj)
	})
	out := v.Cursors[:1]
	for _, c := range v.Cursors[1:] {
		last := &out[len(out)-1]
		ls, le := last.Range()
		cs, ce := c.Range()
		overlap := cs.Less(le) || (cs == le && (!c.HasSelection() || !last.HasSelection()))
		if !overlap {
			out = append(out, c)
			continue
		}
		// Merge c into last, keeping the direction of last.
		ns, ne := buffer.MinPos(ls, cs), buffer.MaxPos(le, ce)
		forward := !last.Pos.Less(last.Anchor)
		if forward {
			last.Anchor, last.Pos = ns, ne
		} else {
			last.Anchor, last.Pos = ne, ns
		}
		if c.id == v.primary {
			last.id = v.primary
		}
	}
	v.Cursors = out
	found := false
	for _, c := range v.Cursors {
		if c.id == v.primary {
			found = true
		}
	}
	if !found {
		v.primary = v.Cursors[len(v.Cursors)-1].id
	}
}

// onChange keeps cursors and the scroll position stable across edits made by
// any view of the document.
func (v *View) onChange(c Change) {
	for i := range v.Cursors {
		v.Cursors[i].Pos = adjustPos(v.Cursors[i].Pos, c)
		v.Cursors[i].Anchor = adjustPos(v.Cursors[i].Anchor, c)
	}
	if c.Start.Line < v.TopLine {
		delta := c.LinesAdded() - c.LinesRemoved()
		if c.OldEnd.Line >= v.TopLine && delta < 0 {
			v.TopLine = c.Start.Line
			v.TopRow = 0
		} else {
			v.TopLine += delta
		}
	}
	if v.TopLine >= v.Doc.LineCount() {
		v.TopLine = v.Doc.LineCount() - 1
		v.TopRow = 0
	}
	if v.TopLine < 0 {
		v.TopLine = 0
	}
}

func adjustPos(p Pos, c Change) Pos {
	if p.LessEq(c.Start) {
		return p
	}
	if c.OldEnd.LessEq(p) {
		if p.Line == c.OldEnd.Line {
			return Pos{Line: c.NewEnd.Line, Col: c.NewEnd.Col + p.Col - c.OldEnd.Col}
		}
		return Pos{Line: p.Line + c.LinesAdded() - c.LinesRemoved(), Col: p.Col}
	}
	return c.Start
}

// SelectedText returns the text of the primary selection.
func (v *View) SelectedText() string {
	c := v.Primary()
	s, e := c.Range()
	return v.Doc.buf.Slice(s, e)
}

// HasSelection reports whether any cursor has a selection.
func (v *View) HasSelection() bool {
	for _, c := range v.Cursors {
		if c.HasSelection() {
			return true
		}
	}
	return false
}

// --- layout helpers --------------------------------------------------------

// Rows returns the wrapped row start offsets for a line.
func (v *View) Rows(line int) []int {
	if !v.Opts.WordWrap {
		return []int{0}
	}
	return buffer.WrapLine(v.Doc.Line(line), v.Width, v.Doc.TabWidth)
}

// rowOf returns the wrapped row index containing col.
func rowOf(rows []int, col int) int {
	r := 0
	for i, start := range rows {
		if col >= start {
			r = i
		}
	}
	return r
}

// visualColInRow returns the display column of p relative to its row start.
func (v *View) visualColInRow(p Pos) int {
	line := v.Doc.Line(p.Line)
	tw := v.Doc.TabWidth
	rows := v.Rows(p.Line)
	r := rowOf(rows, p.Col)
	return buffer.VisualCol(line, p.Col, tw) - buffer.VisualCol(line, rows[r], tw)
}

// colAtRow returns the byte offset in row r of line whose relative visual
// column is closest to goal.
func (v *View) colAtRow(lineNo, r, goal int) int {
	line := v.Doc.Line(lineNo)
	tw := v.Doc.TabWidth
	rows := v.Rows(lineNo)
	if r >= len(rows) {
		r = len(rows) - 1
	}
	base := buffer.VisualCol(line, rows[r], tw)
	col := buffer.ColForVisual(line, base+goal, tw)
	if col < rows[r] {
		col = rows[r]
	}
	if r+1 < len(rows) && col >= rows[r+1] {
		col = buffer.PrevBoundary(line, rows[r+1])
	}
	return col
}

// --- scrolling -------------------------------------------------------------

// ScrollToCursor scrolls so the primary cursor is visible with a margin.
func (v *View) ScrollToCursor() {
	v.ScrollToPos(v.Primary().Pos)
}

// ScrollToPos scrolls so p is visible.
func (v *View) ScrollToPos(p Pos) {
	h := v.Height
	if h < 1 {
		h = 1
	}
	margin := v.Opts.ScrollMargin
	if margin > (h-1)/2 {
		margin = (h - 1) / 2
	}
	if !v.Opts.WordWrap {
		v.TopRow = 0
		if p.Line < v.TopLine+margin {
			v.TopLine = p.Line - margin
		}
		if p.Line > v.TopLine+h-1-margin {
			v.TopLine = p.Line - h + 1 + margin
		}
		v.clampTop()
		vc := buffer.VisualCol(v.Doc.Line(p.Line), p.Col, v.Doc.TabWidth)
		w := v.Width
		if w < 1 {
			w = 1
		}
		hm := 4
		if hm > w/4 {
			hm = w / 4
		}
		if vc < v.LeftCol+hm {
			v.LeftCol = vc - hm
		}
		if vc > v.LeftCol+w-1-hm {
			v.LeftCol = vc - w + 1 + hm
		}
		if v.LeftCol < 0 {
			v.LeftCol = 0
		}
		return
	}
	v.LeftCol = 0
	row := rowOf(v.Rows(p.Line), p.Col)
	// Above the top: put it margin rows below the top.
	if p.Line < v.TopLine || (p.Line == v.TopLine && row < v.TopRow) {
		v.TopLine, v.TopRow = p.Line, row
		v.scrollRows(-margin)
		return
	}
	// Count rows from the top to p.
	dist := v.rowDistance(v.TopLine, v.TopRow, p.Line, row, h)
	if dist < margin && (v.TopLine > 0 || v.TopRow > 0) {
		v.scrollRows(dist - margin)
	} else if dist > h-1-margin {
		v.scrollRows(dist - (h - 1 - margin))
	}
}

// rowDistance counts visual rows from (l1,r1) to (l2,r2), capped at limit+1.
func (v *View) rowDistance(l1, r1, l2, r2, limit int) int {
	if l1 == l2 {
		return r2 - r1
	}
	d := len(v.Rows(l1)) - r1
	for l := l1 + 1; l < l2; l++ {
		d += len(v.Rows(l))
		if d > limit*4+100 {
			return d
		}
	}
	return d + r2
}

// ScrollBy scrolls the view by n visual rows without moving the cursors.
func (v *View) ScrollBy(n int) { v.scrollRows(n) }

func (v *View) scrollRows(n int) {
	if !v.Opts.WordWrap {
		v.TopLine += n
		v.TopRow = 0
		v.clampTop()
		return
	}
	for n > 0 {
		rows := len(v.Rows(v.TopLine))
		if v.TopRow+1 < rows {
			v.TopRow++
		} else if v.TopLine+1 < v.Doc.LineCount() {
			v.TopLine++
			v.TopRow = 0
		} else {
			break
		}
		n--
	}
	for n < 0 {
		if v.TopRow > 0 {
			v.TopRow--
		} else if v.TopLine > 0 {
			v.TopLine--
			v.TopRow = len(v.Rows(v.TopLine)) - 1
		} else {
			break
		}
		n++
	}
}

func (v *View) clampTop() {
	maxTop := v.Doc.LineCount() - 1
	if v.TopLine > maxTop {
		v.TopLine = maxTop
	}
	if v.TopLine < 0 {
		v.TopLine = 0
	}
}

// CenterOn scrolls so p is roughly in the middle of the view.
func (v *View) CenterOn(p Pos) {
	v.TopLine, v.TopRow = p.Line, 0
	if v.Opts.WordWrap {
		v.TopRow = rowOf(v.Rows(p.Line), p.Col)
	}
	v.scrollRows(-v.Height / 2)
	v.ScrollToPos(p)
}
