package app

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"

	"codevim/internal/buffer"
	"codevim/internal/editor"
)

const maxFindMatches = 20000

// findBar is the in-file find/replace bar shown at the bottom of the active pane.
type findBar struct {
	open         bool
	replaceMode  bool
	focusReplace bool
	query        textField
	repl         textField
	caseSens     bool
	wholeWord    bool
	regex        bool

	searcher *editor.Searcher
	err      string

	doc       *editor.Document
	version   uint64
	key       string
	matches   []editor.Match
	truncated bool
	cur       int
	origin    editor.Pos

	hits []findHit
}

type findHit struct {
	r      rect
	action string
}

func newFindBar() *findBar { return &findBar{cur: -1} }

func (f *findBar) optsKey() string {
	return fmt.Sprintf("%s\x00%v%v%v", f.query.text, f.caseSens, f.wholeWord, f.regex)
}

// update recomputes matches for v's document when anything changed.
func (f *findBar) update(v *editor.View) {
	if v == nil {
		f.matches = nil
		return
	}
	key := f.optsKey()
	if f.doc == v.Doc && f.version == v.Doc.Version() && f.key == key {
		return
	}
	f.doc, f.version, f.key = v.Doc, v.Doc.Version(), key
	f.err = ""
	s, err := editor.NewSearcher(editor.SearchOptions{Query: f.query.text, CaseSensitive: f.caseSens, WholeWord: f.wholeWord, Regex: f.regex})
	f.searcher = s
	if err != nil {
		f.err = "Invalid regular expression"
		f.matches = nil
		f.cur = -1
		return
	}
	f.matches = s.FindAll(v.Doc, maxFindMatches)
	f.truncated = len(f.matches) >= maxFindMatches
	// Keep "current" pointing at the match under the primary selection.
	f.cur = -1
	p := v.Primary()
	s0, e0 := p.Range()
	for i, m := range f.matches {
		if m.Start == s0 && m.End == e0 {
			f.cur = i
			break
		}
	}
}

func (f *findBar) visibleMatches(a *App, v *editor.View) []editor.Match {
	if f.query.text == "" {
		return nil
	}
	f.update(v)
	return f.matches
}

func (f *findBar) currentMatch() editor.Match {
	if f.cur >= 0 && f.cur < len(f.matches) {
		return f.matches[f.cur]
	}
	return editor.Match{Start: editor.Pos{Line: -1}}
}

// openFind shows the find bar, seeded with the selection or word at the caret.
func (a *App) openFind(replace bool) {
	v := a.activeView()
	if v == nil {
		return
	}
	f := a.find
	f.open = true
	f.replaceMode = replace
	f.focusReplace = false
	p := v.Primary()
	seed := ""
	if p.HasSelection() {
		if t := v.SelectedText(); !strings.Contains(t, "\n") && len(t) < 200 {
			seed = t
		}
	} else if s, e, ok := buffer.WordAt(v.Doc.Line(p.Pos.Line), p.Pos.Col); ok {
		seed = v.Doc.Line(p.Pos.Line)[s:e]
	}
	if seed != "" {
		if f.regex {
			seed = regexpQuote(seed)
		}
		f.query.set(seed)
	}
	f.query.selAll = f.query.text != ""
	s, _ := p.Range()
	f.origin = s
	f.key = "" // force refresh
	a.focus = focusFind
	a.incrementalFind()
}

func regexpQuote(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`\.+*?()|[]{}^$`, r) {
			sb.WriteByte('\\')
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

func (a *App) closeFind() {
	a.find.open = false
	if a.focus == focusFind {
		a.focus = focusEditor
	}
}

// incrementalFind selects the first match at or after the search origin.
func (a *App) incrementalFind() {
	v := a.activeView()
	f := a.find
	if v == nil {
		return
	}
	f.update(v)
	if f.query.text == "" || len(f.matches) == 0 {
		return
	}
	i, _ := editor.Next(f.matches, f.origin)
	a.selectMatch(v, i)
}

func (a *App) selectMatch(v *editor.View, i int) {
	f := a.find
	m := f.matches[i]
	f.cur = i
	v.SetSelection(m.Start, m.End)
	v.Doc.SealUndo()
	v.ScrollToPos(m.End)
	if line := m.Start.Line; line < v.TopLine || line >= v.TopLine+v.Height {
		v.CenterOn(m.Start)
	}
}

// findStep moves to the next (dir=1) or previous (dir=-1) match.
func (a *App) findStep(dir int) {
	v := a.activeView()
	f := a.find
	if v == nil {
		return
	}
	if f.query.text == "" {
		a.openFind(false)
		return
	}
	f.update(v)
	if len(f.matches) == 0 {
		a.setStatus(statusWarn, "No matches for "+f.query.text)
		return
	}
	s, e := v.Primary().Range()
	var i int
	if dir > 0 {
		i, _ = editor.Next(f.matches, e)
		if f.matches[i].Start == s && f.matches[i].End == e {
			i = (i + 1) % len(f.matches)
		}
	} else {
		i, _ = editor.Prev(f.matches, s)
	}
	a.selectMatch(v, i)
}

func (a *App) replaceCurrent() {
	v := a.activeView()
	f := a.find
	if v == nil || f.searcher == nil {
		return
	}
	f.update(v)
	m := f.currentMatch()
	if m.Start.Line < 0 {
		a.findStep(1)
		return
	}
	v.ReplaceMatch(f.searcher, m, f.repl.text)
	f.update(v)
	if len(f.matches) > 0 {
		end := v.Primary().Pos
		i, _ := editor.Next(f.matches, end)
		a.selectMatch(v, i)
	}
}

func (a *App) replaceAll() {
	v := a.activeView()
	f := a.find
	if v == nil {
		return
	}
	f.update(v)
	if f.searcher == nil {
		return
	}
	n := v.ReplaceAll(f.searcher, f.repl.text)
	a.infof("Replaced %d occurrence(s)", n)
	v.ScrollToCursor()
}

// findKey handles keys while the find bar has focus. It returns false for
// keys that should go to the global keymap.
func (a *App) findKey(k keyEvent) bool {
	f := a.find
	switch {
	case k.is("esc"):
		a.closeFind()
		return true
	case k.is("enter"), k.is("down"):
		if f.focusReplace && k.is("enter") {
			a.replaceCurrent()
		} else {
			a.findStep(1)
		}
		return true
	case k.is("shift+enter"), k.is("up"):
		a.findStep(-1)
		return true
	case k.is("tab"), k.is("shift+tab"):
		if f.replaceMode {
			f.focusReplace = !f.focusReplace
		}
		return true
	case k.is("alt+c"):
		f.caseSens = !f.caseSens
		a.incrementalFind()
		return true
	case k.is("alt+w"):
		f.wholeWord = !f.wholeWord
		a.incrementalFind()
		return true
	case k.is("alt+x"), k.is("alt+r"):
		f.regex = !f.regex
		a.incrementalFind()
		return true
	case k.is("alt+a"), k.is("ctrl+alt+enter"):
		if f.replaceMode {
			a.replaceAll()
		}
		return true
	}
	field := &f.query
	if f.focusReplace {
		field = &f.repl
	}
	handled, changed := field.key(a, k)
	if changed && !f.focusReplace {
		a.incrementalFind()
	}
	return handled
}

func (a *App) drawFindBar(r rect) {
	f := a.find
	bg := a.st.get("dialog")
	a.fill(r, bg)
	f.hits = f.hits[:0]
	v := a.activeView()
	f.update(v)
	labelW := 9
	// Right side: toggles and counter.
	count := "No results"
	if f.err != "" {
		count = f.err
	} else if f.query.text == "" {
		count = ""
	} else if len(f.matches) > 0 {
		total := fmt.Sprint(len(f.matches))
		if f.truncated {
			total += "+"
		}
		if f.cur >= 0 {
			count = fmt.Sprintf("%d/%s", f.cur+1, total)
		} else {
			count = total + " matches"
		}
	}
	toggles := []struct {
		label  string
		on     bool
		action string
	}{{"Aa", f.caseSens, "case"}, {"W", f.wholeWord, "word"}, {".*", f.regex, "regex"}}
	rightW := textWidth(count) + 2
	for _, t := range toggles {
		rightW += textWidth(t.label) + 3
	}
	fieldW := r.w - labelW - rightW - 2
	if fieldW < 10 {
		fieldW = r.w - labelW - 1
		rightW = 0
	}
	dim := a.st.get("dialog.dim")
	a.drawText(r.x+1, r.y, labelW-1, "Find", dim)
	inSt := a.st.get("dialog.input")
	if f.err != "" || (f.query.text != "" && len(f.matches) == 0) {
		inSt = a.st.layer(inSt, "syntax.deleted")
	}
	focused := a.focus == focusFind && a.dialog == nil
	f.query.draw(a, r.x+labelW, r.y, fieldW, inSt, focused && !f.focusReplace, "")
	f.hits = append(f.hits, findHit{rect{r.x + labelW, r.y, fieldW, 1}, "query"})
	if rightW > 0 {
		x := r.x + labelW + fieldW + 1
		for _, t := range toggles {
			st := dim
			if t.on {
				st = a.st.get("dialog.selected")
			}
			n := a.drawText(x, r.y, r.x+r.w-x, " "+t.label+" ", st)
			f.hits = append(f.hits, findHit{rect{x, r.y, n, 1}, t.action})
			x += n + 1
		}
		a.drawText(x+1, r.y, r.x+r.w-x-1, count, dim)
	}
	if f.replaceMode && r.h > 1 {
		y := r.y + 1
		a.drawText(r.x+1, y, labelW-1, "Replace", dim)
		f.repl.draw(a, r.x+labelW, y, fieldW, a.st.get("dialog.input"), focused && f.focusReplace, "")
		f.hits = append(f.hits, findHit{rect{r.x + labelW, y, fieldW, 1}, "repl"})
		x := r.x + labelW + fieldW + 1
		for _, b := range []struct{ label, action string }{{" Replace ", "replace"}, {" All ", "all"}} {
			n := a.drawText(x, y, r.x+r.w-x, b.label, a.st.get("dialog.key"))
			f.hits = append(f.hits, findHit{rect{x, y, n, 1}, b.action})
			x += n + 1
		}
	}
}

func (a *App) findMouse(ev *tcell.EventMouse) {
	x, y := ev.Position()
	f := a.find
	for _, h := range f.hits {
		if !h.r.contains(x, y) {
			continue
		}
		a.focus = focusFind
		switch h.action {
		case "query":
			f.focusReplace = false
		case "repl":
			f.focusReplace = true
		case "case":
			f.caseSens = !f.caseSens
			a.incrementalFind()
		case "word":
			f.wholeWord = !f.wholeWord
			a.incrementalFind()
		case "regex":
			f.regex = !f.regex
			a.incrementalFind()
		case "replace":
			a.replaceCurrent()
		case "all":
			a.replaceAll()
		}
		return
	}
}
