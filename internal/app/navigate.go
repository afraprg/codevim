package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"codevim/internal/complete"
	"codevim/internal/editor"
	"codevim/internal/search"
	"codevim/internal/syntax"
)

// Go to Declaration, Find Usages and the navigation history.
//
// In Go files both use the type checker (complete.GoEngine), so a name
// means the same declaration wherever it appears. In other languages, and
// in Go when the type checker cannot place the name, they search the
// project's files of the same language: declarations by common declaration
// patterns, usages by whole word.

// navLoc is a place the caret has been.
type navLoc struct {
	path string
	pos  editor.Pos
}

const maxNavHistory = 100

// navTarget is the symbol at the caret.
type navTarget struct {
	ds    *docState
	view  *editor.View
	word  string
	line  int
	start int // byte column of the word
	off   int // byte offset of the caret in the document
}

// navTarget returns the word at (or just before) the caret.
func (a *App) navTarget() (navTarget, bool) {
	t := a.activeTab()
	if t == nil {
		return navTarget{}, false
	}
	v := t.view
	c := v.Primary().Pos
	line := v.Doc.Line(c.Line)
	s, e := wordStart(line, c.Col), c.Col
	for e < len(line) {
		r := rune(line[e])
		if r >= 0x80 || !complete.IsIdentRune(r) {
			break
		}
		e++
	}
	if s == e || line[s] >= '0' && line[s] <= '9' {
		return navTarget{}, false
	}
	off := v.Doc.Buffer().OffsetOf(editor.Pos{Line: c.Line, Col: s})
	return navTarget{ds: t.ds, view: v, word: line[s:e], line: c.Line, start: s, off: off}, true
}

// goRequest describes the target for the Go engine, with the unsaved text of
// every other open Go file.
func (a *App) goRequest(tg navTarget) complete.GoRequest {
	overlay := map[string]string{}
	for _, o := range a.docs {
		if o != tg.ds && o.doc.Dirty() && strings.HasSuffix(o.doc.Path, ".go") {
			overlay[o.doc.Path] = o.doc.Text()
		}
	}
	return complete.GoRequest{Filename: tg.ds.doc.Path, Src: tg.ds.doc.Text(), Offset: tg.off, Overlay: overlay}
}

func (a *App) useGoEngine(ds *docState) bool {
	return a.isGo(ds) && ds.doc.Path != ""
}

// navStart begins a lookup: it cancels the previous one and returns its
// context and number.
func (a *App) navStart() (context.Context, int) {
	if a.navCancel != nil {
		a.navCancel()
	}
	a.navSeq++
	ctx, cancel := context.WithCancel(a.ctx)
	a.navCancel = cancel
	return ctx, a.navSeq
}

// busy shows msg in the status bar if a lookup takes a while.
func (a *App) navBusy(seq int, msg string) {
	time.AfterFunc(150*time.Millisecond, func() {
		a.post(func() {
			if a.navSeq == seq && a.navCancel != nil {
				a.setStatus(statusInfo, msg)
			}
		})
	})
}

func (a *App) navDone(seq int) bool {
	if a.navSeq != seq {
		return false
	}
	if a.navCancel != nil {
		a.navCancel()
		a.navCancel = nil
	}
	return true
}

// goToDeclaration jumps to where the name at the caret is declared. On the
// declaration itself it finds the name's usages, like GoLand.
func (a *App) goToDeclaration() {
	tg, ok := a.navTarget()
	if !ok {
		a.infof("No name at the caret")
		return
	}
	ctx, seq := a.navStart()
	a.navBusy(seq, fmt.Sprintf("Finding the declaration of %s…", tg.word))
	if a.useGoEngine(tg.ds) {
		req := a.goRequest(tg)
		eng := a.goEng()
		a.goSafe(func(context.Context) {
			sym, err := eng.Definition(ctx, req)
			a.post(func() {
				if !a.navDone(seq) {
					return
				}
				switch {
				case errors.Is(err, complete.ErrNoSymbol):
					a.textDeclaration(tg)
				case sym.AtDecl:
					a.showUsages(tg)
				case sym.Decl.Path == "":
					a.infof("%s is built into Go and has no source", sym.Name)
				default:
					a.jumpTo(sym.Decl)
				}
			})
		})
		return
	}
	a.textDeclaration(tg)
}

// textDeclaration finds declarations of the word by pattern in files of the
// same language.
func (a *App) textDeclaration(tg navTarget) {
	ctx, seq := a.navStart()
	a.navBusy(seq, fmt.Sprintf("Finding the declaration of %s…", tg.word))
	q := search.Query{Pattern: declPattern(tg.word), Regex: true, CaseSensitive: true, MaxResults: 200,
		Exclude: a.cfg.Search.Exclude, RespectGitignore: a.cfg.Files.RespectGitignore}
	a.textSearch(ctx, tg, q, func(locs []complete.Location) {
		if !a.navDone(seq) {
			return
		}
		// The pattern matches from the keyword: put the caret on the name.
		word := regexp.MustCompile(`\b` + regexp.QuoteMeta(tg.word) + `\b`)
		for i := range locs {
			l := &locs[i]
			l.Decl = true
			if l.Col <= len(l.Text) {
				if m := word.FindStringIndex(l.Text[l.Col:]); m != nil {
					l.Col += m[0]
					l.Len = len(tg.word)
				}
			}
		}
		here := func(l complete.Location) bool {
			return l.Path == tg.ds.doc.Path && l.Line == tg.line && l.Col <= tg.start && tg.start < l.Col+l.Len
		}
		switch {
		case len(locs) == 0:
			a.infof("No declaration of %s found", tg.word)
		case len(locs) == 1 && here(locs[0]):
			a.showUsages(tg)
		case len(locs) == 1:
			a.jumpTo(locs[0])
		default:
			a.locationsDialog("Declarations of "+tg.word, tg.word, locs, "declaration")
		}
	})
}

// findUsages lists every use of the name at the caret.
func (a *App) findUsages() {
	tg, ok := a.navTarget()
	if !ok {
		a.infof("No name at the caret")
		return
	}
	a.showUsages(tg)
}

// showUsages finds the usages of tg and lists them in a dialog, even when
// there is only one, so that the user picks where to go.
func (a *App) showUsages(tg navTarget) {
	ctx, seq := a.navStart()
	a.navBusy(seq, fmt.Sprintf("Finding usages of %s…", tg.word))
	show := func(name string, locs []complete.Location, approx bool) {
		uses := 0
		for _, l := range locs {
			if !l.Decl {
				uses++
			}
		}
		switch {
		case uses == 0:
			a.infof("%s is not used anywhere", name)
		default:
			title := "Usages of " + name
			if approx {
				title += " (text matches)"
			}
			a.locationsDialog(title, name, locs, "usage")
		}
	}
	if a.useGoEngine(tg.ds) {
		req := a.goRequest(tg)
		eng := a.goEng()
		a.goSafe(func(context.Context) {
			progress := func(done, total int) {
				if total > 1 {
					a.post(func() {
						if a.navSeq == seq && a.navCancel != nil {
							a.setStatus(statusInfo, fmt.Sprintf("Finding usages of %s… %d/%d packages", tg.word, done, total))
						}
					})
				}
			}
			sym, locs, err := eng.Usages(ctx, req, progress)
			a.post(func() {
				if !a.navDone(seq) {
					return
				}
				switch {
				case errors.Is(err, complete.ErrNoSymbol):
					a.textUsages(tg, show)
				case err != nil:
					a.infof("%v", err)
				default:
					a.setStatus(statusInfo, "")
					show(sym.Name, locs, false)
				}
			})
		})
		return
	}
	a.textUsages(tg, show)
}

func (a *App) textUsages(tg navTarget, show func(string, []complete.Location, bool)) {
	ctx, seq := a.navStart()
	a.navBusy(seq, fmt.Sprintf("Finding usages of %s…", tg.word))
	q := search.Query{Pattern: tg.word, WholeWord: true, CaseSensitive: true, MaxResults: a.cfg.Search.MaxResults,
		Exclude: a.cfg.Search.Exclude, RespectGitignore: a.cfg.Files.RespectGitignore}
	decl := regexp.MustCompile(declPattern(tg.word))
	a.textSearch(ctx, tg, q, func(locs []complete.Location) {
		if !a.navDone(seq) {
			return
		}
		a.setStatus(statusInfo, "")
		for i := range locs {
			if m := decl.FindStringIndex(locs[i].Text); m != nil && m[0] <= locs[i].Col && locs[i].Col < m[1] {
				locs[i].Decl = true
			}
		}
		show(tg.word, locs, true)
	})
}

// textSearch runs q over the project's files in the language of tg and calls
// done with the hits on the UI goroutine.
func (a *App) textSearch(ctx context.Context, tg navTarget, q search.Query, done func([]complete.Location)) {
	a.loadFiles(func() {
		root, files := a.root, a.files
		lang := ""
		if tg.ds.lang != nil {
			lang = tg.ds.lang.ID
		}
		overlay := map[string]string{}
		for _, o := range a.docs {
			if o.doc.Path != "" && o.doc.Dirty() {
				overlay[o.doc.Path] = o.doc.Text()
			}
		}
		a.goSafe(func(context.Context) {
			var in []string
			for _, f := range files {
				if lang == "" || syntax.Detect(f, "").ID == lang {
					in = append(in, f)
				}
			}
			var mu sync.Mutex
			var hits []search.Hit
			search.SearchNative(ctx, root, in, q, func(b []search.Hit) bool {
				mu.Lock()
				hits = append(hits, b...)
				mu.Unlock()
				return ctx.Err() == nil
			})
			locs := make([]complete.Location, 0, len(hits))
			for _, h := range hits {
				locs = append(locs, complete.Location{Path: h.Path, Line: h.Line, Col: h.Col, Len: h.MatchEnd - h.MatchStart})
			}
			sortLocations(locs)
			complete.FillText(locs, overlay)
			a.post(func() { done(locs) })
		})
	})
}

func sortLocations(locs []complete.Location) {
	sort.Slice(locs, func(i, j int) bool {
		x, y := locs[i], locs[j]
		if x.Path != y.Path {
			return x.Path < y.Path
		}
		if x.Line != y.Line {
			return x.Line < y.Line
		}
		return x.Col < y.Col
	})
}

// declPattern matches a line that declares name in a common language: after
// a declaration keyword, as a function-valued assignment, as a method in a
// class body, or as a C-style function definition.
func declPattern(name string) string {
	w := regexp.QuoteMeta(name)
	return `\b(?:func|def|class|fn|function|type|struct|union|interface|enum|trait|const|let|var|val|module|mod|namespace|record|protocol|object|impl|macro|sub|alias|typedef|data|newtype|local|static|extension)\s+(?:\([^)]*\)\s*)?(?:[\w$]+\s*(?:\.|::)\s*)?` + w + `\b` +
		`|#\s*define\s+` + w + `\b` +
		`|\b` + w + `\s*[:=]\s*(?:async\s+)?(?:function\b|\([^()]*\)\s*=>|[\w$]+\s*=>|lambda\b)` +
		`|^\s*(?:(?:public|private|protected|static|async|override|final|abstract|export|default|readonly|get|set|internal|virtual)\s+)*` + w + `\s*\([^;]*\)\s*(?::\s*[^{;=]+)?\{\s*$` +
		`|^(?:[\w:<>,*&]+[ \t]+)+[*&]*` + w + `\s*\([^;]*$`
}

// locationsDialog lists locations; Enter opens one. Typing filters them.
func (a *App) locationsDialog(title, name string, locs []complete.Location, noun string) {
	files := map[string]bool{}
	uses := 0
	for _, l := range locs {
		if !l.Decl || noun != "usage" {
			files[l.Path] = true
			uses++
		}
	}
	all := make([]listItem, 0, len(locs))
	for _, l := range locs {
		raw := strings.ReplaceAll(l.Text, "\t", " ")
		text := strings.TrimLeft(raw, " ")
		trim := len(raw) - len(text)
		var pos []int
		for i := l.Col - trim; i < l.Col-trim+l.Len && i < len(text); i++ {
			if i >= 0 {
				pos = append(pos, i)
			}
		}
		it := listItem{label: text, positions: pos, hint: fmt.Sprintf("%s:%d", a.relPath(l.Path), l.Line+1), data: l}
		if l.Decl && noun == "usage" {
			it.detail = "declaration"
		}
		all = append(all, it)
	}
	var summary string
	if noun == "usage" {
		summary = fmt.Sprintf("%s in %s", plural(uses, "usage", "usages"), plural(len(files), "file", "files"))
	} else {
		summary = fmt.Sprintf("%s in %s", plural(len(locs), noun, noun+"s"), plural(len(files), "file", "files"))
	}
	d := &listDialog{title: title, placeholder: "Filter by text or file", width: 110}
	d.onQuery = func(d *listDialog, q string) {
		q = strings.ToLower(strings.TrimSpace(q))
		if q == "" {
			d.setItems(all)
			d.status = summary + " · Enter opens"
			return
		}
		var shown []listItem
		for _, it := range all {
			if strings.Contains(strings.ToLower(it.label), q) || strings.Contains(strings.ToLower(it.hint), q) {
				shown = append(shown, it)
			}
		}
		d.setItems(shown)
		d.status = fmt.Sprintf("%d of %d shown", len(shown), len(all))
	}
	d.onAccept = func(d *listDialog, it listItem) {
		a.jumpTo(it.data.(complete.Location))
	}
	d.refresh()
	// Start on the first usage after the caret in the current file, else on
	// the first usage: never on the declaration, which is where the caret is
	// when Go to Declaration lists usages.
	first, after := -1, -1
	t := a.activeTab()
	for i, it := range d.items {
		l := it.data.(complete.Location)
		if l.Decl && noun == "usage" {
			continue
		}
		if first < 0 {
			first = i
		}
		if t != nil && l.Path == t.ds.doc.Path {
			c := t.view.Primary().Pos
			if l.Line > c.Line || l.Line == c.Line && l.Col+l.Len > c.Col {
				after = i
				break
			}
		}
	}
	if after >= 0 {
		d.sel = after
	} else if first >= 0 {
		d.sel = first
	}
	d.ensureVisible()
	a.openDialog(d)
}

// jumpTo opens a location, remembering where the caret was.
func (a *App) jumpTo(l complete.Location) {
	a.pushNav()
	if !a.openAt(l.Path, editor.Pos{Line: l.Line, Col: l.Col}) {
		return
	}
	a.navFwd = a.navFwd[:0]
}

// openAt opens path with the caret at pos.
func (a *App) openAt(path string, pos editor.Pos) bool {
	if err := a.openFile(path, 0, 0); err != nil {
		a.errorf("%v", err)
		return false
	}
	v := a.activeView()
	if v == nil {
		return false
	}
	pos = v.Doc.Buffer().Clamp(pos)
	v.SetCursor(pos)
	v.Doc.SealUndo()
	v.CenterOn(pos)
	a.focus = focusEditor
	return true
}

// here is the caret's place in the active editor.
func (a *App) here() (navLoc, bool) {
	t := a.activeTab()
	if t == nil || t.ds.doc.Path == "" {
		return navLoc{}, false
	}
	return navLoc{path: t.ds.doc.Path, pos: t.view.Primary().Pos}, true
}

// pushNav records the caret's place before a jump.
func (a *App) pushNav() {
	l, ok := a.here()
	if !ok {
		return
	}
	if n := len(a.navBack); n > 0 && a.navBack[n-1] == l {
		return
	}
	a.navBack = append(a.navBack, l)
	if len(a.navBack) > maxNavHistory {
		a.navBack = a.navBack[len(a.navBack)-maxNavHistory:]
	}
}

// navigate goes back (dir < 0) or forward in the history of jumps.
func (a *App) navigate(dir int) {
	from, to := &a.navBack, &a.navFwd
	if dir > 0 {
		from, to = to, from
	}
	for len(*from) > 0 {
		l := (*from)[len(*from)-1]
		*from = (*from)[:len(*from)-1]
		if _, err := os.Stat(l.path); err != nil && a.findDoc(l.path) == nil {
			continue // the file is gone
		}
		if cur, ok := a.here(); ok {
			if cur == l {
				continue
			}
			*to = append(*to, cur)
		}
		a.openAt(l.path, l.pos)
		return
	}
	if dir < 0 {
		a.infof("No earlier place to go back to")
	} else {
		a.infof("No later place to go forward to")
	}
}

// goEng returns the Go engine, created on first use.
func (a *App) goEng() *complete.GoEngine {
	if a.goEngine == nil {
		a.goEngine = complete.NewGoEngine()
	}
	return a.goEngine
}

// focusEditorForNav moves focus from the find bar back to the editor, whose
// caret the lookup uses.
func (a *App) focusEditorForNav() {
	if a.focus == focusFind {
		a.focus = focusEditor
	}
}
