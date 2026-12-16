package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"

	"codevim/internal/buffer"
	"codevim/internal/editor"
	"codevim/internal/keymap"
	"codevim/internal/syntax"
	"codevim/internal/workspace"
)

// --- primitive drawing --------------------------------------------------------

// drawText draws s at (x, y) clipped to maxW cells and returns the width used.
func (a *App) drawText(x, y, maxW int, s string, st tcell.Style) int {
	used := 0
	state := -1
	for len(s) > 0 && used < maxW {
		var cluster string
		var w int
		cluster, s, w, state = uniseg.FirstGraphemeClusterInString(s, state)
		if w == 0 {
			w = 1
		}
		if used+w > maxW {
			break
		}
		r := []rune(cluster)
		if r[0] < 0x20 || r[0] == 0x7f {
			r = []rune{'?'}
		}
		a.screen.SetContent(x+used, y, r[0], r[1:], st)
		used += w
	}
	return used
}

func textWidth(s string) int { return uniseg.StringWidth(s) }

// truncate shortens s to w cells, adding "…" when cut.
func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if textWidth(s) <= w {
		return s
	}
	var sb strings.Builder
	used := 0
	state := -1
	for len(s) > 0 {
		var c string
		var cw int
		c, s, cw, state = uniseg.FirstGraphemeClusterInString(s, state)
		if used+cw > w-1 {
			break
		}
		sb.WriteString(c)
		used += cw
	}
	sb.WriteString("…")
	return sb.String()
}

// truncateLeft keeps the end of s ("…/dir/file.go").
func truncateLeft(s string, w int) string {
	if textWidth(s) <= w {
		return s
	}
	gs := uniseg.NewGraphemes(s)
	var clusters []string
	for gs.Next() {
		clusters = append(clusters, gs.Str())
	}
	used := 1
	i := len(clusters)
	for i > 0 && used+textWidth(clusters[i-1]) <= w {
		i--
		used += textWidth(clusters[i])
	}
	return "…" + strings.Join(clusters[i:], "")
}

func (a *App) fill(r rect, st tcell.Style) {
	for y := r.y; y < r.y+r.h; y++ {
		for x := r.x; x < r.x+r.w; x++ {
			a.screen.SetContent(x, y, ' ', nil, st)
		}
	}
}

func (a *App) box(r rect, title string, border, titleSt, bg tcell.Style) {
	a.fill(r, bg)
	if r.w < 2 || r.h < 2 {
		return
	}
	x1, y1 := r.x+r.w-1, r.y+r.h-1
	for x := r.x + 1; x < x1; x++ {
		a.screen.SetContent(x, r.y, '─', nil, border)
		a.screen.SetContent(x, y1, '─', nil, border)
	}
	for y := r.y + 1; y < y1; y++ {
		a.screen.SetContent(r.x, y, '│', nil, border)
		a.screen.SetContent(x1, y, '│', nil, border)
	}
	a.screen.SetContent(r.x, r.y, '╭', nil, border)
	a.screen.SetContent(x1, r.y, '╮', nil, border)
	a.screen.SetContent(r.x, y1, '╰', nil, border)
	a.screen.SetContent(x1, y1, '╯', nil, border)
	if title != "" {
		t := " " + truncate(title, r.w-6) + " "
		a.drawText(r.x+2, r.y, r.w-4, t, titleSt)
	}
}

// --- frame -------------------------------------------------------------------

func (a *App) draw() {
	a.computeLayout()
	a.screen.HideCursor()
	bg := a.st.get("editor")
	a.screen.Fill(' ', bg)
	if a.geo.sidebar.w > 0 {
		a.drawExplorer()
		div := a.st.get("divider")
		for y := 0; y < a.geo.sidebar.h; y++ {
			a.screen.SetContent(a.geo.divider, y, '│', nil, div)
		}
		a.scrollThumb(a.geo.divider, a.explorer.listTop, a.explorer.listH,
			len(a.explorer.rows), a.explorer.listH, a.explorer.scroll, div)
	}
	for _, p := range a.allPanes() {
		a.drawPane(p)
	}
	div := a.st.get("divider")
	for _, b := range a.geo.splitBars {
		if b.vertical {
			for y := b.area.y; y < b.area.y+b.area.h; y++ {
				a.screen.SetContent(b.pos, y, '│', nil, div)
			}
		}
	}
	if a.geo.terminal.w > 0 {
		a.drawTerminal()
	}
	if a.geo.status.w > 0 {
		a.drawStatus()
	}
	a.drawHint()
	a.drawSuggest()
	a.drawDrag()
	if a.dialog != nil {
		a.screen.HideCursor()
		a.dialog.draw(a)
	}
	a.screen.Show()
}

// --- panes -------------------------------------------------------------------

func (a *App) drawPane(p *pane) {
	focused := p == a.activePane && (a.focus == focusEditor || a.focus == focusFind)
	if p.tabBar.w > 0 {
		a.drawTabs(p, focused)
	}
	t := p.current()
	if t == nil {
		a.drawWelcome(p)
		return
	}
	a.drawView(p, t, focused && a.focus == focusEditor && a.dialog == nil)
	if p.findRect.h > 0 {
		a.drawFindBar(p.findRect)
	}
}

// tabLabel returns the display name, disambiguating equal base names.
func (a *App) tabLabel(t *tab) string {
	name := t.ds.doc.DisplayName()
	if t.ds.doc.Path == "" {
		return name
	}
	for _, o := range a.docs {
		if o != t.ds && o.doc.DisplayName() == name && o.doc.Path != "" {
			return filepath.Base(filepath.Dir(t.ds.doc.Path)) + "/" + name
		}
	}
	return name
}

func (a *App) drawTabs(p *pane, focused bool) {
	r := p.tabBar
	bar := a.st.get("tabs")
	a.fill(r, bar)
	p.tabHits = p.tabHits[:0]
	if len(p.tabs) == 0 {
		return
	}
	widths := make([]int, len(p.tabs))
	labels := make([]string, len(p.tabs))
	for i, t := range p.tabs {
		labels[i] = " " + truncate(a.tabLabel(t), 28) + " "
		if t.ds.deleted {
			labels[i] = " " + truncate(a.tabLabel(t), 28) + " (deleted) "
		}
		widths[i] = textWidth(labels[i]) + 2 // marker + gap
	}
	// Keep the active tab visible.
	if p.active < p.scroll {
		p.scroll = p.active
	}
	for {
		used := 0
		for i := p.scroll; i <= p.active && i < len(widths); i++ {
			used += widths[i]
		}
		if used <= r.w-2 || p.scroll >= p.active {
			break
		}
		p.scroll++
	}
	x := r.x
	if p.scroll > 0 {
		a.screen.SetContent(x, r.y, '‹', nil, bar)
		x++
	}
	for i := p.scroll; i < len(p.tabs); i++ {
		if x+widths[i] > r.x+r.w {
			a.screen.SetContent(r.x+r.w-1, r.y, '›', nil, bar)
			break
		}
		t := p.tabs[i]
		st := a.st.get("tabs")
		if i == p.active {
			if focused {
				st = a.st.get("tabs.active")
			} else {
				st = a.st.get("tabs.activeUnfocused")
			}
		}
		if t.ds.deleted {
			st = a.st.layer(st, "tabs.deleted")
		}
		start := x
		x += a.drawText(x, r.y, r.x+r.w-x, labels[i], st)
		if i == p.active {
			// The accent bar marks the current tab; it is only lit in
			// the pane that has the keyboard.
			bar := a.withFg(st, "tabs")
			if focused {
				bar = a.accent(st)
			}
			a.screen.SetContent(start, r.y, accentBar, nil, bar)
		}
		marker := '×'
		mst := st
		if t.ds.doc.Dirty() {
			marker = '●'
			mst = a.st.layer(st, "tabs.modified")
		} else if i != p.active {
			marker = ' '
		}
		a.screen.SetContent(x, r.y, marker, nil, mst)
		closeX := x
		x++
		a.screen.SetContent(x, r.y, ' ', nil, st)
		x++
		p.tabHits = append(p.tabHits, tabHit{x0: start, x1: x, closeX: closeX, index: i})
	}
}

// --- editor view -------------------------------------------------------------

type lineDeco struct {
	sel     [][2]int // selected byte ranges
	selEOL  bool     // the line break is selected
	matches [][2]int
	current [2]int // current search match (-1 if none)
	carets  []int  // secondary caret columns
	bracket []int
}

func (a *App) drawView(p *pane, t *tab, focused bool) {
	v := t.view
	ds := t.ds
	doc := ds.doc
	r := p.text
	base := a.st.get("editor")
	curLineSt := a.st.layer(base, "editor.currentLine")
	gutter := a.st.get("gutter")
	gutterCur := a.st.get("gutter.current")
	selSt := "editor.selection"
	tw := doc.TabWidth
	hlOn := ds.hl.Enabled(doc.Buffer().Size())
	prim := v.Primary()
	showCurLine := a.cfg.Editor.HighlightCurrentLine && !prim.HasSelection() && len(v.Cursors) == 1
	wrap := a.opts.WordWrap

	// Search matches for the visible range.
	var matches []editor.Match
	curMatch := editor.Match{Start: editor.Pos{Line: -1}}
	if a.find.open && p == a.activePane {
		matches = a.find.visibleMatches(a, v)
		curMatch = a.find.currentMatch()
	}
	// Bracket pair around the primary caret.
	var brA, brB editor.Pos
	hasBr := false
	if len(v.Cursors) == 1 && !prim.HasSelection() && doc.Buffer().Size() < 50<<20 {
		skip := func(line, col int) bool {
			k := ds.hl.KindAt(line, col)
			return k == syntax.String || k == syntax.Comment
		}
		brA, brB, hasBr = doc.MatchBracket(prim.Pos, r.h+200, skip)
	}

	line, row := v.TopLine, v.TopRow
	mi := 0
	for y := r.y; y < r.y+r.h; y++ {
		if line >= doc.LineCount() {
			// Past the end of the document.
			a.fill(rect{p.rect.x, y, p.gutterW, 1}, gutter)
			continue
		}
		text := doc.Line(line)
		rows := []int{0}
		if wrap {
			rows = v.Rows(line)
		}
		if row >= len(rows) {
			row = len(rows) - 1
		}
		segStart := rows[row]
		segEnd := len(text)
		if row+1 < len(rows) {
			segEnd = rows[row+1]
		}
		isCur := line == prim.Pos.Line
		lineSt := base
		if isCur && showCurLine {
			lineSt = curLineSt
		}
		// Gutter.
		if p.gutterW > 0 {
			gs := gutter
			if isCur {
				gs = gutterCur
			}
			a.fill(rect{p.rect.x, y, p.gutterW, 1}, gs)
			if a.cfg.Editor.LineNumbers && p.gutterW > 2 {
				label := ""
				if row == 0 {
					label = fmt.Sprintf("%*d ", p.gutterW-2, line+1)
				} else if wrap {
					label = fmt.Sprintf("%*s ", p.gutterW-2, "·")
				}
				a.drawText(p.rect.x+1, y, p.gutterW-1, label, gs)
			}
		}
		// Decorations for this line.
		var deco lineDeco
		deco.current = [2]int{-1, -1}
		for _, c := range v.Cursors {
			s, e := c.Range()
			if c.HasSelection() && s.Line <= line && e.Line >= line {
				from, to := 0, len(text)
				if s.Line == line {
					from = s.Col
				}
				if e.Line == line {
					to = e.Col
				} else {
					deco.selEOL = true
				}
				deco.sel = append(deco.sel, [2]int{from, to})
			}
			if c.Pos.Line == line && (len(v.Cursors) > 1) {
				deco.carets = append(deco.carets, c.Pos.Col)
			}
		}
		for mi < len(matches) && matches[mi].Start.Line < line {
			mi++
		}
		for k := mi; k < len(matches) && matches[k].Start.Line == line; k++ {
			m := matches[k]
			if m == curMatch {
				deco.current = [2]int{m.Start.Col, m.End.Col}
			} else {
				deco.matches = append(deco.matches, [2]int{m.Start.Col, m.End.Col})
			}
		}
		if hasBr {
			if brA.Line == line {
				deco.bracket = append(deco.bracket, brA.Col)
			}
			if brB.Line == line {
				deco.bracket = append(deco.bracket, brB.Col)
			}
		}
		spans := []syntax.Span(nil)
		if hlOn {
			spans = ds.hl.Spans(line)
		}
		a.fill(rect{r.x, y, r.w, 1}, lineSt)
		left := v.LeftCol
		rowBase := 0
		if wrap {
			left = 0
			rowBase = buffer.VisualCol(text, segStart, tw)
		}
		si := 0
		buffer.ForEachGrapheme(text[:segEnd], segStart, rowBase, tw, func(g buffer.Grapheme) bool {
			col := g.Col - rowBase - left
			if col >= r.w {
				return false
			}
			if col+g.Width <= 0 {
				return true
			}
			st := lineSt
			for si < len(spans) && int(spans[si].End) <= g.Start {
				si++
			}
			if si < len(spans) && int(spans[si].Start) <= g.Start {
				st = a.st.syntaxStyle(st, spans[si].Kind)
			}
			if inRanges(deco.matches, g.Start) {
				st = a.st.layer(st, "editor.searchMatch")
			}
			if inRanges(deco.sel, g.Start) {
				st = a.st.layer(st, selSt)
			}
			if deco.current[0] >= 0 && g.Start >= deco.current[0] && g.Start < deco.current[1] {
				st = a.st.layer(st, "editor.searchCurrent")
			}
			for _, b := range deco.bracket {
				if b == g.Start {
					st = a.st.layer(st, "editor.bracket")
				}
			}
			for _, c := range deco.carets {
				if c == g.Start && !(c == prim.Pos.Col && line == prim.Pos.Line) {
					st = a.st.layer(st, "editor.secondaryCursor")
				}
			}
			a.drawGrapheme(r.x+col, y, col, g, st, r.w)
			return true
		})
		// End-of-line decorations.
		endCol := buffer.VisualCol(text, segEnd, tw) - rowBase - left
		if row+1 == len(rows) && endCol >= 0 && endCol < r.w {
			if deco.selEOL {
				a.screen.SetContent(r.x+endCol, y, ' ', nil, a.st.layer(lineSt, selSt))
			}
			for _, c := range deco.carets {
				if c == len(text) && !(line == prim.Pos.Line && c == prim.Pos.Col) {
					a.screen.SetContent(r.x+endCol, y, ' ', nil, a.st.layer(lineSt, "editor.secondaryCursor"))
				}
			}
		}
		// Advance.
		row++
		if row >= len(rows) {
			row = 0
			line++
		}
	}
	// Primary caret.
	if focused {
		if x, y, ok := a.caretScreenPos(p, v, prim.Pos); ok {
			a.screen.ShowCursor(x, y)
			a.screen.SetCursorStyle(tcell.CursorStyleSteadyBar)
		}
	}
}

func inRanges(rs [][2]int, col int) bool {
	for _, r := range rs {
		if col >= r[0] && col < r[1] {
			return true
		}
	}
	return false
}

func (a *App) drawGrapheme(x, y, col int, g buffer.Grapheme, st tcell.Style, maxW int) {
	switch {
	case g.Text == "\t":
		ws := st
		ch := ' '
		if a.cfg.Editor.ShowWhitespace {
			ws = a.st.layer(st, "editor.whitespace")
			ch = '→'
		}
		for k := 0; k < g.Width; k++ {
			cx := col + k
			if cx < 0 || cx >= maxW {
				continue
			}
			c := ' '
			if k == 0 {
				c = ch
			}
			a.screen.SetContent(x+k, y, c, nil, ws)
		}
	case g.Text == " " && a.cfg.Editor.ShowWhitespace:
		a.screen.SetContent(x, y, '·', nil, a.st.layer(st, "editor.whitespace"))
	case len(g.Text) == 1 && (g.Text[0] < 0x20 || g.Text[0] == 0x7f):
		c := rune(g.Text[0]) + '@'
		if g.Text[0] == 0x7f {
			c = '?'
		}
		cs := a.st.layer(st, "syntax.escape")
		if col >= 0 {
			a.screen.SetContent(x, y, '^', nil, cs)
		}
		if col+1 < maxW {
			a.screen.SetContent(x+1, y, c, nil, cs)
		}
	default:
		if col < 0 || col+g.Width > maxW {
			// Partially visible wide character: draw a placeholder.
			for k := 0; k < g.Width; k++ {
				if col+k >= 0 && col+k < maxW {
					a.screen.SetContent(x+k, y, ' ', nil, st)
				}
			}
			return
		}
		r := []rune(g.Text)
		if r[0] == 0xFFFD {
			a.screen.SetContent(x, y, '�', nil, a.st.layer(st, "syntax.deleted"))
			return
		}
		a.screen.SetContent(x, y, r[0], r[1:], st)
	}
}

// caretScreenPos maps a document position to screen coordinates in a pane.
func (a *App) caretScreenPos(p *pane, v *editor.View, pos editor.Pos) (int, int, bool) {
	r := p.text
	doc := v.Doc
	tw := doc.TabWidth
	if pos.Line < v.TopLine {
		return 0, 0, false
	}
	y := r.y
	text := doc.Line(pos.Line)
	if !a.opts.WordWrap {
		y += pos.Line - v.TopLine
		x := buffer.VisualCol(text, pos.Col, tw) - v.LeftCol
		if y >= r.y+r.h || x < 0 || x >= r.w {
			return 0, 0, false
		}
		return r.x + x, y, true
	}
	line, row := v.TopLine, v.TopRow
	for line < pos.Line {
		y += len(v.Rows(line)) - row
		row = 0
		line++
		if y >= r.y+r.h {
			return 0, 0, false
		}
	}
	rows := v.Rows(pos.Line)
	pr := 0
	for i, s := range rows {
		if pos.Col >= s {
			pr = i
		}
	}
	if pr < row {
		return 0, 0, false
	}
	y += pr - row
	x := buffer.VisualCol(text, pos.Col, tw) - buffer.VisualCol(text, rows[pr], tw)
	if y >= r.y+r.h || x >= r.w {
		if x >= r.w && y < r.y+r.h {
			return r.x + r.w - 1, y, true
		}
		return 0, 0, false
	}
	return r.x + x, y, true
}

// screenToPos maps a click in a pane's text area to a document position.
func (a *App) screenToPos(p *pane, v *editor.View, sx, sy int) editor.Pos {
	r := p.text
	doc := v.Doc
	tw := doc.TabWidth
	dy := sy - r.y
	if dy < 0 {
		dy = 0
	}
	dx := sx - r.x
	if dx < 0 {
		dx = 0
	}
	if !a.opts.WordWrap {
		line := v.TopLine + dy
		if line >= doc.LineCount() {
			return doc.Buffer().End()
		}
		col := buffer.ColForVisual(doc.Line(line), dx+v.LeftCol, tw)
		return editor.Pos{Line: line, Col: col}
	}
	line, row := v.TopLine, v.TopRow
	for {
		rows := v.Rows(line)
		if dy < len(rows)-row {
			ri := row + dy
			text := doc.Line(line)
			base := buffer.VisualCol(text, rows[ri], tw)
			col := buffer.ColForVisual(text, base+dx, tw)
			if ri+1 < len(rows) && col >= rows[ri+1] {
				col = buffer.PrevBoundary(text, rows[ri+1])
			}
			if col < rows[ri] {
				col = rows[ri]
			}
			return editor.Pos{Line: line, Col: col}
		}
		dy -= len(rows) - row
		row = 0
		line++
		if line >= doc.LineCount() {
			return doc.Buffer().End()
		}
	}
}

// --- explorer ----------------------------------------------------------------

func (a *App) drawExplorer() {
	a.syncMulti()
	r := a.geo.sidebar
	bg := a.st.get("sidebar")
	a.fill(r, bg)
	focused := a.focus == focusExplorer && a.dialog == nil
	title := "  " + strings.ToUpper(a.tree.Root.Name)
	titleSt := a.st.get("sidebar.title")
	if focused {
		titleSt = a.accent(titleSt)
	}
	dropOK := a.dnd.active && a.dnd.reason == "" && a.dnd.target != ""
	if dropOK && a.dnd.target == a.root {
		titleSt = a.st.layer(titleSt, "sidebar.dropTarget")
		a.fill(rect{r.x, r.y, r.w, 1}, titleSt)
	}
	a.drawText(r.x, r.y, r.w, truncate(title, r.w), titleSt)
	rows := a.tree.Rows()
	a.explorer.rows = rows
	listH := r.h - 1
	a.explorer.listTop = r.y + 1
	a.explorer.listH = listH
	a.explorer.clamp()
	if len(rows) == 0 {
		a.drawText(r.x+2, r.y+2, r.w-2, "No files", a.st.layer(bg, "git.ignored"))
	}
	openPaths := map[string]*docState{}
	for _, ds := range a.docs {
		if ds.doc.Path != "" {
			openPaths[ds.doc.Path] = ds
		}
	}
	guide := a.st.get("sidebar.guide")
	for i := 0; i < listH; i++ {
		idx := a.explorer.scroll + i
		if idx >= len(rows) {
			break
		}
		n := rows[idx]
		y := r.y + 1 + i
		st := bg
		if n.IsDir {
			st = a.st.get("sidebar.dir")
		}
		if ds, ok := openPaths[n.Path]; ok && ds != nil {
			st = a.st.get("sidebar.open")
		}
		gs := a.git.State(n.Path, n.IsDir)
		if a.cfg.Appearance.GitStatus && gs != workspace.GitClean {
			st = a.st.layer(st, gitRole(gs))
		}
		if a.fileClip.cut && a.fileClip.has(n.Path) {
			st = a.st.layer(st, "sidebar.cut")
		}
		highlighted := false
		if dropOK && n.IsDir && n.Path == a.dnd.target {
			st = a.st.layer(st, "sidebar.dropTarget")
			highlighted = true
		} else if a.rowSelected(idx, n) {
			if focused {
				st = a.st.layer(st, "sidebar.selected")
			} else {
				st = a.st.layer(st, "sidebar.selectedBlur")
			}
			highlighted = true
		}
		if highlighted {
			a.fill(rect{r.x, y, r.w, 1}, st)
		}
		// The accent bar marks the cursor row while the explorer has the
		// keyboard, also inside a multi-selection.
		if focused && idx == a.explorer.sel && !a.dnd.active {
			a.screen.SetContent(r.x, y, accentBar, nil, a.accent(st))
		}
		// Indent guides, one per ancestor level.
		_, rowBg, _ := st.Decompose()
		for d := 0; d < n.Depth; d++ {
			if gx := r.x + 2 + d*2; gx < r.x+r.w-1 {
				a.screen.SetContent(gx, y, '│', nil, guide.Background(rowBg))
			}
		}
		x := r.x + 2 + n.Depth*2
		icon := "  "
		if n.IsDir {
			if n.Expanded {
				icon = "▾ "
			} else {
				icon = "▸ "
			}
		}
		suffix := ""
		if ds, ok := openPaths[n.Path]; ok && ds.doc.Dirty() {
			suffix = " ●"
		}
		gitMark := ""
		if a.cfg.Appearance.GitStatus && !n.IsDir {
			gitMark = gitLetter(gs)
		}
		avail := r.x + r.w - x - 1 - len(gitMark)
		if avail < 1 {
			continue
		}
		x += a.drawText(x, y, avail, icon, st)
		x += a.drawText(x, y, avail-2, truncate(n.Name, avail-2-textWidth(suffix)), st)
		if suffix != "" {
			x += a.drawText(x, y, r.x+r.w-x, suffix, a.st.layer(st, "tabs.modified"))
		}
		if gitMark != "" {
			a.drawText(r.x+r.w-2, y, 1, gitMark, st)
		}
	}
}

func gitRole(s workspace.GitState) string {
	switch s {
	case workspace.GitModified:
		return "git.modified"
	case workspace.GitAdded:
		return "git.added"
	case workspace.GitUntracked:
		return "git.untracked"
	case workspace.GitDeleted:
		return "git.deleted"
	case workspace.GitConflict:
		return "git.conflict"
	}
	return "sidebar"
}

// --- status bar --------------------------------------------------------------

func (a *App) drawStatus() {
	r := a.geo.status
	st := a.st.get("statusbar")
	a.fill(r, st)
	a.geo.statusHits = a.geo.statusHits[:0]

	// Right side: fields separated by space alone. The left side (message
	// or file path) is what the user reads first, so when the bar is narrow
	// the least important fields go, never the caret position.
	const gap = 3
	segs := a.statusSegments()
	width := func() int {
		n := 0
		for _, s := range segs {
			n += textWidth(s.text) + gap
		}
		return n
	}
	leftMin := r.w * 2 / 5
	if leftMin < 16 {
		leftMin = 16
	}
	for len(segs) > 1 && r.w-width() < leftMin {
		worst := 0
		for i, s := range segs {
			if s.drop > segs[worst].drop {
				worst = i
			}
		}
		segs = append(segs[:worst], segs[worst+1:]...)
	}
	x := r.x + r.w - width()
	if x < r.x {
		x = r.x
	}
	leftLimit := x
	for _, s := range segs {
		x += gap - 1
		w := a.drawText(x, r.y, r.x+r.w-x, s.text, st)
		if s.cmd != "" {
			a.geo.statusHits = append(a.geo.statusHits, statusHit{x0: x - 1, x1: x + w + 1, cmd: s.cmd})
		}
		x += w + 1
	}
	// Left side: pending keys, message, or file path.
	lx := r.x
	if len(a.pendingSeq) > 0 {
		chip := " " + a.pendingSeq.Display(a.mac) + " … "
		lx += a.drawText(lx, r.y, leftLimit-lx, chip, a.st.get("statusbar.accent"))
	}
	msg, kind := a.statusText, a.statusKind
	if msg != "" && time.Now().After(a.statusUntil) {
		a.statusText = ""
		msg = ""
	}
	if msg != "" {
		role := "statusbar.info"
		switch kind {
		case statusWarn:
			role = "statusbar.warn"
		case statusError:
			role = "statusbar.error"
		}
		a.drawText(lx, r.y, leftLimit-lx, " "+truncate(msg, leftLimit-lx-2)+" ", a.st.get(role))
		return
	}
	label := ""
	if a.focus == focusTerminal && a.term.t != nil {
		label = " Terminal"
	} else if t := a.activeTab(); t != nil {
		label = " " + a.relPath(t.ds.doc.Path)
		if t.ds.doc.Path == "" {
			label = " " + t.ds.doc.DisplayName()
		} else if t.ds.deleted {
			label += " (deleted on disk)"
		}
	} else {
		label = " " + a.relPath(a.root)
	}
	n := a.drawText(lx, r.y, leftLimit-lx, truncateLeft(label, leftLimit-lx-3), st)
	if t := a.activeTab(); t != nil && t.ds.doc.Dirty() && !(a.focus == focusTerminal && a.term.t != nil) {
		a.drawText(lx+n, r.y, leftLimit-lx-n, " ●", a.st.layer(st, "tabs.modified"))
	}
}

// keyLabel returns the display of the first binding of cmd, or "".
func (a *App) keyLabel(cmd string) string {
	seq := keymap.Preferred(a.keys.KeysFor(keymap.Global, cmd), a.extKeys)
	if seq == nil {
		return ""
	}
	return seq.Display(a.mac)
}
