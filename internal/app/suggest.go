package app

import (
	"context"
	"math/bits"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gdamore/tcell/v2"

	"codevim/internal/complete"
	"codevim/internal/editor"
	"codevim/internal/syntax"
)

// The code suggestion popup. It opens by itself while you type an
// identifier or after a dot (unless editor.suggestions is off), or with
// Ctrl+Space, and lists what can be typed there, best first:
//
//   - for Go, what the type checker sees: names in scope, and the fields
//     and methods of a value after a dot, with their types;
//   - each language's keywords;
//   - identifiers from the file, from other open files and from the
//     project's files with the same extension.
//
// Typing filters the list; Up/Down choose, Enter inserts, Tab replaces the
// rest of the word, Esc closes. Anything else goes to the editor.

const (
	suggestRows     = 10  // visible rows at most
	suggestLimit    = 300 // ranked items kept
	suggestScanLine = 3000
	wordIndexFiles  = 3000
	wordIndexBytes  = 40 << 20
)

// suggestState is an open suggestion session in the active editor. It lasts
// while the caret stays inside the word it started on; the popup is hidden
// while nothing matches.
type suggestState struct {
	view   *editor.View
	ds     *docState
	line   int  // the line being edited
	start  int  // byte column where the word starts
	member bool // the word follows a dot
	manual bool // opened with Ctrl+Space

	items  []complete.Item
	shown  []complete.Ranked
	prefix string
	sel    int
	moved  bool // the selection was moved by the user
	scroll int
	box    rect // where it was drawn; zero when hidden
	rows   int

	goReq  int  // id of the type-checker request this session waits for
	goDone bool // the type checker answered
}

// wordIndex holds the identifiers of the project's files with one
// extension.
type wordIndex struct {
	words    *complete.WordSet
	building bool
	built    time.Time
	stale    bool // a file with this extension was saved since
}

// suggestOpen reports whether the popup is on screen.
func (a *App) suggestOpen() bool { return a.suggest != nil && len(a.suggest.shown) > 0 }

func (a *App) closeSuggest() {
	if a.suggest == nil {
		return
	}
	a.suggest = nil
	if a.goCancel != nil {
		a.goCancel()
		a.goCancel = nil
	}
}

// codeLanguage reports whether suggestions open by themselves in ds.
func codeLanguage(ds *docState) bool {
	if ds.lang == nil {
		return false
	}
	switch ds.lang.ID {
	case "plaintext", "markdown", "Markdown", "reStructuredText", "TeX":
		return false
	}
	return true
}

// wordStart returns where the identifier that ends at col starts.
func wordStart(line string, col int) int {
	s := col
	for s > 0 {
		r, sz := utf8.DecodeLastRuneInString(line[:s])
		if !complete.IsIdentRune(r) {
			break
		}
		s -= sz
	}
	return s
}

// suggestTyped runs after a character was typed into the editor.
func (a *App) suggestTyped(r rune) {
	if a.suggest != nil {
		a.refilterSuggest()
		if a.suggest != nil || !complete.IsIdentRune(r) && r != '.' {
			return
		}
	}
	if !a.cfg.Editor.Suggestions {
		return
	}
	t := a.activeTab()
	if t == nil || !codeLanguage(t.ds) {
		return
	}
	v := t.view
	c := v.Primary()
	if c.HasSelection() {
		return
	}
	line := v.Doc.Line(c.Pos.Line)
	start := wordStart(line, c.Pos.Col)
	member := start > 0 && line[start-1] == '.' && !(start > 1 && line[start-2] == '.')
	if r == '.' && !member {
		return
	}
	if r != '.' {
		first, _ := utf8.DecodeRuneInString(line[start:])
		if start == c.Pos.Col || unicode.IsDigit(first) {
			return
		}
	}
	// Not in comments or strings.
	at := start
	if member || at >= len(line) {
		at = max(start-1, 0)
	}
	switch kindAt(t.ds, c.Pos.Line, at, line) {
	case syntax.Comment, syntax.String, syntax.Escape, syntax.Regex:
		return
	}
	// After a dot, only when what is before it is a name, a call or an index.
	if member {
		p, _ := utf8.DecodeLastRuneInString(line[:start-1])
		if !complete.IsIdentRune(p) && p != ')' && p != ']' {
			return
		}
		if unicode.IsDigit(p) && isNumberBefore(line, start-1) {
			return // "3." is a number
		}
	}
	a.openSuggest(false)
}

// kindAt returns the highlighting kind at a byte of a line. Before the
// first background pass has coloured the document, it lexes the line alone.
func kindAt(ds *docState, ln, col int, line string) syntax.Kind {
	if ds.hl == nil {
		return syntax.None
	}
	if ds.hl.HasCache() {
		return ds.hl.KindAt(ln, col)
	}
	if ds.lang == nil || ds.lang.Lexer == nil || len(line) > 2000 {
		return syntax.None
	}
	spans, err := syntax.Tokenize(context.Background(), ds.lang.Lexer, line)
	if err != nil || len(spans) == 0 {
		return syntax.None
	}
	for _, sp := range spans[0] {
		if int32(col) >= sp.Start && int32(col) < sp.End {
			return sp.Kind
		}
	}
	return syntax.None
}

// isNumberBefore reports whether the token that ends at col is a number.
func isNumberBefore(line string, col int) bool {
	s := wordStart(line, col)
	r, _ := utf8.DecodeRuneInString(line[s:])
	return unicode.IsDigit(r)
}

// openSuggest starts a session at the primary caret. manual is true for
// Ctrl+Space, which also works in comments and plain text.
func (a *App) openSuggest(manual bool) {
	a.closeSuggest()
	t := a.activeTab()
	if t == nil || a.focus != focusEditor {
		return
	}
	v := t.view
	c := v.Primary()
	if c.HasSelection() {
		return
	}
	line := v.Doc.Line(c.Pos.Line)
	start := wordStart(line, c.Pos.Col)
	member := start > 0 && line[start-1] == '.' && !(start > 1 && line[start-2] == '.')
	s := &suggestState{view: v, ds: t.ds, line: c.Pos.Line, start: start, member: member, manual: manual}
	s.items = a.suggestPool(t.ds, v, c.Pos, start, member, line)
	a.suggest = s
	a.refilterSuggest()
	if a.suggest == nil {
		return
	}
	if manual && len(s.shown) == 0 && !a.isGo(t.ds) {
		a.closeSuggest()
		a.setStatus(statusInfo, "No suggestions")
		return
	}
	if a.isGo(t.ds) {
		a.requestGo(s)
	}
}

func (a *App) isGo(ds *docState) bool {
	return ds.lang != nil && ds.lang.ID == "Go" && ds.doc.Path != "" && strings.HasSuffix(ds.doc.Path, ".go")
}

// suggestKind maps a highlighted token to a suggestion kind.
func suggestKind(k syntax.Kind) complete.Kind {
	switch k {
	case syntax.Keyword:
		return complete.Keyword
	case syntax.Function, syntax.Builtin:
		return complete.Function
	case syntax.Type:
		return complete.Type
	case syntax.Constant:
		return complete.Constant
	case syntax.Tag, syntax.Attribute:
		return complete.Field
	}
	return complete.Word
}

// suggestPool gathers every candidate for a session that does not need the
// type checker: keywords and identifiers from open documents and the
// project. pos is the caret, start the start of the word being typed.
func (a *App) suggestPool(ds *docState, v *editor.View, pos editor.Pos, start int, member bool, line string) []complete.Item {
	set := complete.NewSet()
	recv := ""
	if member {
		rs := wordStart(line, start-1)
		recv = line[rs : start-1]
	}
	recent := func(label string) int {
		if n, ok := a.suggestMem[label]; ok && a.suggestTick-n < 200 {
			return 20
		}
		return 0
	}
	if !member {
		for _, k := range complete.Keywords(ds.lang.ID) {
			set.Add(complete.Item{Label: k, Kind: complete.Keyword, Boost: 15 + recent(k)})
		}
	}

	// This document, near the caret first. Kinds come from highlighting.
	d := v.Doc
	from, to := max(0, pos.Line-suggestScanLine), min(d.LineCount(), pos.Line+suggestScanLine)
	type seen struct {
		count, dist int
		kind        complete.Kind
	}
	words := map[string]*seen{}
	members := map[string]int{}
	for ln := from; ln < to; ln++ {
		text := d.Line(ln)
		skip := -1
		if ln == pos.Line {
			skip = start
		}
		dist := ln - pos.Line
		if dist < 0 {
			dist = -dist
		}
		complete.Scan(text, func(s, e int, r string, dotted bool) {
			if s == skip {
				return
			}
			w := text[s:e]
			if member {
				if dotted && r == recv {
					members[w]++
				} else if dotted {
					members[w] += 0 // seen after some other dot
				}
				return
			}
			sw := words[w]
			if sw == nil {
				sw = &seen{dist: dist, kind: complete.Word}
				if ds.hl != nil {
					sw.kind = suggestKind(ds.hl.KindAt(ln, s))
				}
				words[w] = sw
			}
			sw.count++
			sw.dist = min(sw.dist, dist)
		})
	}
	logc := func(n int) int { return bits.Len(uint(n)) } // 1, 2, 2, 3, 3, 3, 3, 4…
	for w, sw := range words {
		near := max(0, 16-sw.dist/8)
		set.Add(complete.Item{Label: w, Kind: sw.kind, Boost: 18 + near + logc(sw.count) + recent(w)})
	}
	for w, n := range members {
		boost := 10
		if n > 0 {
			boost = 26 + logc(n)
		}
		set.Add(complete.Item{Label: w, Kind: complete.Word, Boost: boost + recent(w)})
	}

	// Other open documents in the same language.
	for _, o := range a.docs {
		if o == ds || o.lang == nil || ds.lang == nil || o.lang.ID != ds.lang.ID {
			continue
		}
		ws := a.docWords(o)
		a.addWordSet(set, ws, member, recv, 12, recent)
	}

	// The project's files with the same extension.
	if ext := strings.ToLower(filepath.Ext(ds.doc.Path)); ext != "" {
		if wi := a.projectWords(ext); wi != nil && wi.words != nil {
			a.addWordSet(set, wi.words, member, recv, 4, recent)
		}
	}
	return set.Items()
}

func (a *App) addWordSet(set *complete.Set, ws *complete.WordSet, member bool, recv string, base int, recent func(string) int) {
	logc := func(n int) int { return min(bits.Len(uint(n)), 8) }
	if member {
		for w, n := range ws.Members[recv] {
			set.Add(complete.Item{Label: w, Boost: base + 14 + logc(n) + recent(w)})
		}
		return
	}
	for w, n := range ws.Count {
		set.Add(complete.Item{Label: w, Boost: base + logc(n) + recent(w)})
	}
}

// docWords returns the identifiers of an open document, recounted when it
// changes.
func (a *App) docWords(ds *docState) *complete.WordSet {
	if ds.words != nil && ds.wordsVer == ds.doc.Version() {
		return ds.words
	}
	ws := complete.NewWordSet()
	n := min(ds.doc.LineCount(), 50000)
	for i := 0; i < n; i++ {
		ws.AddLine(ds.doc.Line(i), -1)
	}
	ds.words, ds.wordsVer = ws, ds.doc.Version()
	return ws
}

// projectWords returns the project's identifiers in files with extension
// ext, starting to collect them in the background the first time.
func (a *App) projectWords(ext string) *wordIndex {
	wi := a.wordIdx[ext]
	if wi == nil {
		wi = &wordIndex{}
		a.wordIdx[ext] = wi
	}
	if wi.building || (wi.words != nil && !(wi.stale && time.Since(wi.built) > 30*time.Second)) {
		return wi
	}
	wi.building = true
	a.loadFiles(func() {
		var rels []string
		for _, f := range a.files {
			if strings.EqualFold(filepath.Ext(f), ext) {
				rels = append(rels, f)
			}
		}
		root := a.root
		a.goSafe(func(ctx context.Context) {
			ws := complete.ScanFiles(ctx, root, rels, wordIndexFiles, wordIndexBytes)
			a.post(func() {
				wi.words, wi.building, wi.stale, wi.built = ws, false, false, time.Now()
			})
		})
	})
	return wi
}

// noteSavedForSuggest marks the project index of a saved file's extension
// as out of date.
func (a *App) noteSavedForSuggest(path string) {
	if wi := a.wordIdx[strings.ToLower(filepath.Ext(path))]; wi != nil {
		wi.stale = true
	}
}

// requestGo asks the type checker for the session's suggestions.
func (a *App) requestGo(s *suggestState) {
	a.goSeq++
	s.goReq = a.goSeq
	id := s.goReq
	d := s.ds.doc
	src := d.Text()
	offset := d.Buffer().OffsetOf(editor.Pos{Line: s.line, Col: s.start})
	overlay := map[string]string{}
	dir := filepath.Dir(d.Path)
	for _, o := range a.docs {
		if o != s.ds && o.doc.Dirty() && filepath.Dir(o.doc.Path) == dir && strings.HasSuffix(o.doc.Path, ".go") {
			overlay[o.doc.Path] = o.doc.Text()
		}
	}
	req := complete.GoRequest{Filename: d.Path, Src: src, Offset: offset, Overlay: overlay}
	ctx, cancel := context.WithCancel(a.ctx)
	a.goCancel = cancel
	eng := a.goEng()
	a.goSafe(func(context.Context) {
		res := eng.Complete(ctx, req)
		cancel()
		a.post(func() { a.goAnswered(id, res) })
	})
}

// goAnswered merges the type checker's answer into the session that asked.
func (a *App) goAnswered(id int, res complete.GoResult) {
	s := a.suggest
	if s == nil || s.goReq != id {
		return
	}
	s.goDone = true
	if !res.OK {
		if s.manual && len(s.shown) == 0 {
			a.closeSuggest()
			a.setStatus(statusInfo, "No suggestions")
		}
		return
	}
	set := complete.NewSet()
	for _, it := range res.Items {
		if n, ok := a.suggestMem[it.Label]; ok && a.suggestTick-n < 200 {
			it.Boost += 20
		}
		set.Add(it)
	}
	if !res.Member {
		// Keep words and keywords too: field names in a composite
		// literal, for one, are not in scope.
		for _, it := range s.items {
			if it.Kind == complete.Word {
				it.Boost = min(it.Boost, 20)
			}
			set.Add(it)
		}
	}
	s.items = set.Items()
	a.refilterSuggest()
	if a.suggest != nil && s.manual && len(s.shown) == 0 {
		a.closeSuggest()
		a.setStatus(statusInfo, "No suggestions")
	}
}

// refilterSuggest ranks the session's items for what is typed now, or ends
// the session when the caret has left its word.
func (a *App) refilterSuggest() {
	s := a.suggest
	if s == nil {
		return
	}
	t := a.activeTab()
	if a.dialog != nil || a.focus != focusEditor || t == nil || t.view != s.view {
		a.closeSuggest()
		return
	}
	v := s.view
	c := v.Primary()
	if c.HasSelection() || c.Pos.Line != s.line || c.Pos.Col < s.start || s.line >= v.Doc.LineCount() {
		a.closeSuggest()
		return
	}
	line := v.Doc.Line(s.line)
	if c.Pos.Col > len(line) || s.start > len(line) || wordStart(line, c.Pos.Col) != s.start {
		a.closeSuggest()
		return
	}
	if s.member && (s.start == 0 || line[s.start-1] != '.') {
		a.closeSuggest()
		return
	}
	prefix := line[s.start:c.Pos.Col]
	if prefix == "" && !s.member && !s.manual {
		a.closeSuggest()
		return
	}
	keep := ""
	if s.sel < len(s.shown) {
		keep = s.shown[s.sel].Label
	}
	s.shown = complete.Rank(prefix, s.items, suggestLimit)
	if s.member && prefix == "" {
		// Nothing typed after the dot: fields first, then methods, each
		// alphabetically, as an IDE lists them.
		sortMembers(s.shown)
	}
	s.sel, s.scroll = 0, 0
	if prefix == s.prefix && s.moved {
		for i, r := range s.shown {
			if r.Label == keep {
				s.sel = i
				break
			}
		}
	}
	if prefix != s.prefix {
		s.moved = false
	}
	s.prefix = prefix
	a.clampSuggestScroll()
}

func sortMembers(rs []complete.Ranked) {
	rank := func(k complete.Kind) int {
		switch k {
		case complete.Field:
			return 0
		case complete.Method, complete.Function:
			return 1
		}
		return 2
	}
	insertionSort(rs, func(x, y complete.Ranked) bool {
		if rank(x.Kind) != rank(y.Kind) {
			return rank(x.Kind) < rank(y.Kind)
		}
		if x.Kind == complete.Word && y.Kind == complete.Word && x.Score != y.Score {
			return x.Score > y.Score
		}
		return strings.ToLower(x.Label) < strings.ToLower(y.Label)
	})
}

func insertionSort(rs []complete.Ranked, less func(x, y complete.Ranked) bool) {
	for i := 1; i < len(rs); i++ {
		for j := i; j > 0 && less(rs[j], rs[j-1]); j-- {
			rs[j], rs[j-1] = rs[j-1], rs[j]
		}
	}
}

func (a *App) clampSuggestScroll() {
	s := a.suggest
	if s == nil {
		return
	}
	n := len(s.shown)
	rows := s.rows
	if rows <= 0 {
		rows = suggestRows
	}
	if s.sel >= n {
		s.sel = max(0, n-1)
	}
	if s.sel < s.scroll {
		s.scroll = s.sel
	}
	if s.sel >= s.scroll+rows {
		s.scroll = s.sel - rows + 1
	}
	s.scroll = max(0, min(s.scroll, n-rows))
}

// suggestKey handles a key while the popup is on screen. It reports whether
// the key was used; other keys go to the editor.
func (a *App) suggestKey(k keyEvent) bool {
	s := a.suggest
	if !a.suggestOpen() || k.text {
		return false
	}
	rows := max(1, s.rows)
	switch {
	case k.is("up"):
		s.sel = (s.sel - 1 + len(s.shown)) % len(s.shown)
	case k.is("down"):
		s.sel = (s.sel + 1) % len(s.shown)
	case k.is("pgup"):
		s.sel = max(0, s.sel-rows)
	case k.is("pgdn"):
		s.sel = min(len(s.shown)-1, s.sel+rows)
	case k.is("enter"):
		a.acceptSuggest(false)
	case k.is("tab"):
		a.acceptSuggest(true)
	case k.is("esc"):
		a.closeSuggest()
	default:
		return false
	}
	s.moved = true
	a.clampSuggestScroll()
	return true
}

// acceptSuggest inserts the selected suggestion. With replace, the rest of
// the word after the caret is replaced too.
func (a *App) acceptSuggest(replace bool) {
	s := a.suggest
	if !a.suggestOpen() {
		return
	}
	it := s.shown[s.sel]
	v := s.view
	a.closeSuggest()
	text, back := it.Label, 0
	if it.Call {
		c := v.Primary().Pos
		line := v.Doc.Line(c.Line)
		after := c.Col
		if replace {
			for after < len(line) {
				r, sz := utf8.DecodeRuneInString(line[after:])
				if !complete.IsIdentRune(r) {
					break
				}
				after += sz
			}
		}
		if after >= len(line) || line[after] != '(' {
			text += "()"
			if it.HasParams() {
				back = 1
			}
		}
	}
	v.Complete(text, replace, back)
	v.ScrollToCursor()
	if back > 0 && a.cfg.Editor.ParameterHints {
		a.showHint(false)
	}
	a.suggestTick++
	a.suggestMem[it.Label] = a.suggestTick
	if len(a.suggestMem) > 2000 {
		for l, n := range a.suggestMem {
			if a.suggestTick-n > 500 {
				delete(a.suggestMem, l)
			}
		}
	}
}

// suggestMouse handles a mouse event while the popup is on screen. It
// reports whether the event was used.
func (a *App) suggestMouse(ev *tcell.EventMouse) bool {
	s := a.suggest
	if !a.suggestOpen() {
		return false
	}
	x, y := ev.Position()
	btn := ev.Buttons()
	inside := s.box.contains(x, y)
	switch {
	case btn&(tcell.WheelUp|tcell.WheelDown) != 0:
		if !inside {
			return false
		}
		if btn&tcell.WheelUp != 0 {
			s.scroll = max(0, s.scroll-1)
		} else {
			s.scroll = min(max(0, len(s.shown)-s.rows), s.scroll+1)
		}
		s.sel = max(s.scroll, min(s.sel, s.scroll+s.rows-1))
		s.moved = true
		return true
	case btn&tcell.Button1 != 0:
		if !inside {
			a.closeSuggest()
			return false
		}
		if i := s.scroll + y - s.box.y - 1; y > s.box.y && y < s.box.y+s.box.h-1 && i < len(s.shown) {
			s.sel = i
			a.acceptSuggest(false)
		}
		return true
	case btn&(tcell.Button2|tcell.Button3) != 0:
		a.closeSuggest()
		return false
	}
	return inside
}

// --- drawing -------------------------------------------------------------------

func bgOf(st tcell.Style) tcell.Color {
	_, bg, _ := st.Decompose()
	return bg
}

// badgeStyle colours a kind's badge like the code it stands for.
func (a *App) badgeStyle(base tcell.Style, k complete.Kind) tcell.Style {
	var sk syntax.Kind
	switch k {
	case complete.Keyword:
		sk = syntax.Keyword
	case complete.Function, complete.Method:
		sk = syntax.Function
	case complete.Type, complete.Interface:
		sk = syntax.Type
	case complete.Constant:
		sk = syntax.Constant
	case complete.Field:
		sk = syntax.Attribute
	case complete.Package:
		sk = syntax.Preproc
	case complete.Variable:
		sk = syntax.Label
	default:
		return a.st.get("dialog.dim").Background(bgOf(base))
	}
	st := a.st.syntaxStyle(base, sk)
	if fgOf(st) == fgOf(base) {
		st = a.accent(base)
	}
	return st.Bold(true)
}

// drawSuggest draws the popup under the word being typed (above it when
// there is no room below), with the label column lined up with the word.
func (a *App) drawSuggest() {
	s := a.suggest
	if s == nil {
		return
	}
	s.box = rect{}
	if len(s.shown) == 0 || a.dialog != nil {
		return
	}
	p := a.activePane
	if p == nil || p.current() == nil || p.current().view != s.view {
		return
	}
	wx, wy, ok := a.caretScreenPos(p, s.view, editor.Pos{Line: s.line, Col: s.start})
	if !ok {
		return
	}
	sw, sh := a.screen.Size()
	bottom := sh
	if a.geo.status.h > 0 {
		bottom = a.geo.status.y
	}

	// Widths: label (with parameters), then the detail column.
	labelW, detailW := 0, 0
	for _, r := range s.shown[:min(len(s.shown), 60)] {
		labelW = max(labelW, textWidth(r.Label)+textWidth(r.Params))
		detailW = max(detailW, textWidth(r.Detail))
	}
	labelW = min(max(labelW, 12), 48)
	detailW = min(detailW, 32)
	w := 4 + labelW + 1
	if detailW > 0 {
		w += 2 + detailW
	}
	w = min(w+1, sw)

	n := len(s.shown)
	rows := min(n, suggestRows)
	below := bottom - (wy + 1) - 2
	above := wy - 2
	y := wy + 1
	switch {
	case below >= rows:
	case above >= rows || above > below:
		rows = min(rows, max(above, 1))
		y = wy - rows - 2
	default:
		rows = max(below, 1)
	}
	if rows < 1 || y < 0 {
		return
	}
	s.rows = rows
	a.clampSuggestScroll()
	x := wx - 4
	if x+w > sw {
		x = sw - w
	}
	x = max(0, x)
	s.box = rect{x, y, w, rows + 2}

	bg := a.st.get("dialog")
	border := a.st.get("dialog.border")
	dim := a.st.get("dialog.dim")
	a.shadow(s.box)
	a.box(s.box, "", border, border, bg)
	for i := 0; i < rows; i++ {
		idx := s.scroll + i
		if idx >= n {
			break
		}
		r := s.shown[idx]
		ry := y + 1 + i
		st := bg
		if idx == s.sel {
			st = a.st.get("dialog.selected")
		}
		a.fill(rect{x + 1, ry, w - 2, 1}, st)
		if idx == s.sel {
			a.screen.SetContent(x+1, ry, accentBar, nil, a.accent(st))
		}
		a.screen.SetContent(x+2, ry, r.Kind.Badge(), nil, a.badgeStyle(st, r.Kind))

		// The label, with the typed characters in the accent colour.
		lx, maxX := x+4, x+4+labelW
		if detailW == 0 {
			maxX = x + w - 2
		}
		matched := map[int]bool{}
		for _, p := range r.Positions {
			matched[p] = true
		}
		hit := a.accent(st).Bold(true)
		for bi, ch := range r.Label {
			if lx >= maxX {
				break
			}
			cs := st
			if matched[bi] {
				cs = hit
			}
			a.screen.SetContent(lx, ry, ch, nil, cs)
			lx += max(1, textWidth(string(ch)))
		}
		if r.Params != "" && lx < maxX {
			a.drawText(lx, ry, maxX-lx, truncate(r.Params, maxX-lx), dim.Background(bgOf(st)))
		}
		if detailW > 0 && r.Detail != "" {
			d := truncate(r.Detail, detailW)
			a.drawText(x+w-2-textWidth(d), ry, textWidth(d), d, dim.Background(bgOf(st)))
		}
	}
	a.scrollThumb(x+w-1, y+1, rows, n, rows, s.scroll, border)

	// A hint on the bottom border, when it fits.
	hint := " Enter insert · Tab replace "
	if s.goReq != 0 && !s.goDone {
		hint = " loading types… "
	}
	if hw := textWidth(hint); hw+4 <= w {
		a.drawText(x+w-1-hw-1, y+rows+1, hw, hint, border)
	}
}

// warmGo loads the imports of a Go file's package in the background when
// the file is opened, so that its first suggestions come without a wait.
func (a *App) warmGo(ds *docState) {
	if !a.cfg.Editor.Suggestions || !a.isGo(ds) || a.goWarmed[filepath.Dir(ds.doc.Path)] {
		return
	}
	a.goWarmed[filepath.Dir(ds.doc.Path)] = true
	if a.goEngine == nil {
		a.goEngine = complete.NewGoEngine()
	}
	eng, path, src := a.goEngine, ds.doc.Path, ds.doc.Text()
	a.goSafe(func(ctx context.Context) { eng.Warm(ctx, path, src) })
}
