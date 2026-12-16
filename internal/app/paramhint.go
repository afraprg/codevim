package app

import (
	"context"
	"regexp"
	"strings"
	"time"

	"codevim/internal/complete"
	"codevim/internal/editor"
	"codevim/internal/search"
	"codevim/internal/syntax"
)

// Parameter info: while the caret is inside a call's parentheses, a hint
// above the line shows the function's parameters, the one being typed in
// bold. It opens when "(" is typed after a name, when a function suggestion
// is accepted, or with Show Parameter Info, and follows the caret: it
// updates as arguments are typed and closes when the caret leaves the call.
//
// Go signatures come from the type checker. Other languages read the
// parameter list of the function's declaration, found like Go to
// Declaration finds it.

type hintState struct {
	view   *editor.View
	ds     *docState
	open   editor.Pos // the call's "("
	name   string
	arg    int // the argument the caret is in, 0-based
	sigs   []complete.Signature
	seq    int
	manual bool
	box    rect
}

// call is a function call around the caret.
type call struct {
	open      editor.Pos // its "("
	name      string
	nameStart int // byte column of the name, on open.Line
	member    bool
	arg       int
}

const hintScanLines = 60

// callAt finds the innermost call whose parentheses contain pos, scanning
// at most hintScanLines lines back. Strings and comments are skipped.
func callAt(ds *docState, v *editor.View, pos editor.Pos) (call, bool) {
	type frame struct {
		at     editor.Pos
		ch     byte
		commas int
	}
	var stack []frame
	var lineC, blockS, blockE string
	if ds.lang != nil {
		lineC, blockS, blockE = ds.lang.Comment.Line, ds.lang.Comment.BlockStart, ds.lang.Comment.BlockEnd
	}
	var quote byte // inside a string
	inBlock := false
	for ln := max(0, pos.Line-hintScanLines); ln <= pos.Line; ln++ {
		line := v.Doc.Line(ln)
		end := len(line)
		if ln == pos.Line {
			end = min(pos.Col, len(line))
		}
		if quote != '`' {
			quote = 0 // other strings end with the line
		}
		for i := 0; i < end; i++ {
			c := line[i]
			switch {
			case inBlock:
				if blockE != "" && strings.HasPrefix(line[i:], blockE) {
					inBlock = false
					i += len(blockE) - 1
				}
			case quote != 0:
				if c == '\\' {
					i++
				} else if c == quote {
					quote = 0
				}
			case lineC != "" && strings.HasPrefix(line[i:], lineC):
				i = end
			case blockS != "" && strings.HasPrefix(line[i:], blockS):
				inBlock = true
				i += len(blockS) - 1
			case c == '"' || c == '`' || c == '\'' && !lifetime(line, i):
				quote = c
			case c == '(' || c == '[' || c == '{':
				stack = append(stack, frame{at: editor.Pos{Line: ln, Col: i}, ch: c})
			case c == ')' || c == ']' || c == '}':
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
			case c == ',' && len(stack) > 0:
				stack[len(stack)-1].commas++
			}
		}
	}
	// Typing a string argument stays in the call.
	if inBlock || len(stack) == 0 {
		return call{}, false
	}
	top := stack[len(stack)-1]
	if top.ch != '(' {
		return call{}, false
	}
	line := v.Doc.Line(top.at.Line)
	s := wordStart(line, top.at.Col)
	if s == top.at.Col || line[s] >= '0' && line[s] <= '9' {
		return call{}, false
	}
	name := line[s:top.at.Col]
	if ds.lang != nil {
		for _, k := range complete.Keywords(ds.lang.ID) {
			if k == name {
				return call{}, false // if (, for (, while (…
			}
		}
	}
	if declHead.MatchString(line[:s]) {
		return call{}, false // the function's own declaration
	}
	member := s > 0 && line[s-1] == '.'
	return call{open: top.at, name: name, nameStart: s, member: member, arg: top.commas}, true
}

// lifetime reports whether the quote at i starts a Rust lifetime or a
// label ('a) rather than a character literal.
func lifetime(line string, i int) bool {
	j := i + 1
	for j < len(line) && (line[j] == '_' || line[j] >= 'a' && line[j] <= 'z' || line[j] >= 'A' && line[j] <= 'Z' || line[j] >= '0' && line[j] <= '9') {
		j++
	}
	return j > i+2 && (j >= len(line) || line[j] != '\'')
}

// declHead matches the text before a function's name in its declaration.
var declHead = regexp.MustCompile(`(?:^|[\s;{}])(?:func|def|fn|fun|function|sub|macro)\s+(?:\([^)]*\)\s*)?(?:[\w$]+\s*(?:\.|::)\s*)?$`)

func (a *App) hintOpen() bool { return a.hint != nil && len(a.hint.sigs) > 0 }

func (a *App) closeHint() {
	if a.hint != nil {
		a.hint.seq = -1
	}
	a.hint = nil
}

// hintTyped opens parameter info when "(" is typed after a name.
func (a *App) hintTyped(r rune) {
	if r != '(' || !a.cfg.Editor.ParameterHints {
		return
	}
	t := a.activeTab()
	if t == nil || !codeLanguage(t.ds) || t.view.Primary().HasSelection() {
		return
	}
	c := t.view.Primary().Pos
	line := t.view.Doc.Line(c.Line)
	if c.Col < 1 {
		return
	}
	switch kindAt(t.ds, c.Line, c.Col-1, line) {
	case syntax.Comment, syntax.String, syntax.Escape, syntax.Regex:
		return
	}
	a.showHint(false)
}

// showHint shows parameter info for the call around the caret.
func (a *App) showHint(manual bool) {
	t := a.activeTab()
	if t == nil {
		return
	}
	cl, ok := callAt(t.ds, t.view, t.view.Primary().Pos)
	if !ok {
		a.closeHint()
		if manual {
			a.infof("The caret is not inside a call")
		}
		return
	}
	a.requestHint(t.ds, t.view, cl, manual)
}

// refreshHint follows the caret after a key or click: the hint moves to the
// call the caret is in, updates the argument, or closes.
func (a *App) refreshHint() {
	h := a.hint
	if h == nil {
		return
	}
	t := a.activeTab()
	if t == nil || t.view != h.view || a.focus != focusEditor || len(t.view.Cursors) > 1 {
		a.closeHint()
		return
	}
	cl, ok := callAt(h.ds, h.view, h.view.Primary().Pos)
	if !ok {
		a.closeHint()
		return
	}
	if cl.open == h.open && cl.name == h.name {
		h.arg = cl.arg
		return
	}
	a.requestHint(h.ds, h.view, cl, h.manual)
}

func (a *App) requestHint(ds *docState, v *editor.View, cl call, manual bool) {
	a.hintSeq++
	seq := a.hintSeq
	h := &hintState{view: v, ds: ds, open: cl.open, name: cl.name, arg: cl.arg, seq: seq, manual: manual}
	if old := a.hint; old != nil && old.view == v && old.open == cl.open && old.name == cl.name {
		h.sigs = old.sigs // keep showing it while the new answer comes
	}
	a.hint = h
	answer := func(sigs []complete.Signature) {
		if a.hint != h || h.seq != seq {
			return
		}
		h.sigs = sigs
		if len(sigs) == 0 {
			a.hint = nil
			if manual {
				a.infof("No parameter info for %s", cl.name)
			}
		}
	}
	text := func() {
		a.textSignatures(ds, cl, func(sigs []complete.Signature) { answer(sigs) })
	}
	if a.useGoEngine(ds) {
		buf := v.Doc.Buffer()
		tg := navTarget{ds: ds, view: v, word: cl.name, off: buf.OffsetOf(editor.Pos{Line: cl.open.Line, Col: cl.nameStart})}
		req := a.goRequest(tg)
		caret := buf.OffsetOf(v.Primary().Pos)
		eng := a.goEng()
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		a.goSafe(func(context.Context) {
			sig, ok := eng.Signature(ctx, req, caret)
			cancel()
			a.post(func() {
				if ok {
					answer([]complete.Signature{sig})
				} else if a.hint == h {
					text()
				}
			})
		})
		return
	}
	text()
}

// sigCache keeps signatures found by text for a short while, so that typing
// "(" again does not search the project again.
type sigCacheEntry struct {
	sigs []complete.Signature
	at   time.Time
}

const sigCacheTTL = 30 * time.Second

// textSignatures reads parameter lists from declarations of cl.name: in the
// open documents of the language first, then in the project.
func (a *App) textSignatures(ds *docState, cl call, done func([]complete.Signature)) {
	lang := ""
	if ds.lang != nil {
		lang = ds.lang.ID
	}
	key := lang + "\x00" + cl.name
	if e, ok := a.sigCache[key]; ok && time.Since(e.at) < sigCacheTTL {
		done(e.sigs)
		return
	}
	decl := regexp.MustCompile(declPattern(cl.name))
	word := regexp.MustCompile(`\b` + regexp.QuoteMeta(cl.name) + `\b`)
	python := strings.EqualFold(lang, "python")
	var sigs []complete.Signature
	seen := map[string]bool{}
	add := func(line string, at int) {
		if len(sigs) >= 5 {
			return
		}
		m := word.FindStringIndex(line[at:])
		if m == nil {
			return
		}
		params, ok := paramList(line[at+m[1]:])
		if !ok {
			return
		}
		ps := complete.SplitParams(params)
		if python && len(ps) > 0 && (ps[0] == "self" || ps[0] == "cls") {
			ps = ps[1:]
		}
		k := strings.Join(ps, ",")
		if seen[k] {
			return
		}
		seen[k] = true
		sig := complete.Signature{Name: cl.name, Params: ps}
		if n := len(ps); n > 0 {
			last := ps[n-1]
			sig.Variadic = strings.Contains(last, "...") || strings.HasPrefix(last, "*") && !strings.HasPrefix(last, "*)") || strings.HasPrefix(last, "&")
		}
		sigs = append(sigs, sig)
	}
	for _, o := range a.docs {
		if o.lang == nil || o.lang.ID != lang {
			continue
		}
		n := o.doc.LineCount()
		if n > 20000 {
			continue
		}
		for i := 0; i < n; i++ {
			line := o.doc.Line(i)
			if !strings.Contains(line, cl.name) {
				continue
			}
			if m := decl.FindStringIndex(line); m != nil {
				add(line, m[0])
			}
		}
	}
	finish := func() {
		a.sigCache[key] = sigCacheEntry{sigs: sigs, at: time.Now()}
		done(sigs)
	}
	if len(sigs) > 0 || ds.doc.Path == "" {
		finish()
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	q := search.Query{Pattern: declPattern(cl.name), Regex: true, CaseSensitive: true, MaxResults: 50,
		Exclude: a.cfg.Search.Exclude, RespectGitignore: a.cfg.Files.RespectGitignore}
	a.textSearch(ctx, navTarget{ds: ds, word: cl.name}, q, func(locs []complete.Location) {
		cancel()
		for _, l := range locs {
			if l.Col <= len(l.Text) {
				add(l.Text, l.Col)
			}
		}
		finish()
	})
}

// afterName matches what may come between a function's name and its
// parameter list in a declaration: nothing, or an assignment of a function.
var afterName = regexp.MustCompile(`^\s*(?:<[^>]*>\s*)?(?:[:=]\s*(?:async\s+)?(?:function\b\s*\w*\s*)?)?\(`)
var arrowParam = regexp.MustCompile(`^\s*[:=]\s*(?:async\s+)?([\w$]+)\s*=>`)

// paramList returns the parameter list that follows a declared name: the
// text between its parentheses, up to the end of the line if they don't
// close on it.
func paramList(rest string) (string, bool) {
	if m := arrowParam.FindStringSubmatch(rest); m != nil {
		return m[1], true
	}
	m := afterName.FindStringIndex(rest)
	if m == nil {
		return "", false
	}
	depth := 0
	for i := m[1]; i < len(rest); i++ {
		switch rest[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth == 0 {
				return rest[m[1]:i], true
			}
			depth--
		}
	}
	return rest[m[1]:], true
}

// hintPiece is a run of the hint's text: style 0 is normal, 1 the active
// parameter, 2 dimmed.
type hintPiece struct {
	s     string
	style int
}

// hintKey closes the hint with Esc.
func (a *App) hintKey(k keyEvent) bool {
	if !a.hintOpen() || k.text || !k.is("esc") {
		return false
	}
	a.closeHint()
	return true
}

// drawHint draws the hint above the line of the call's "(", or below it
// when there is no room.
func (a *App) drawHint() {
	h := a.hint
	if h == nil {
		return
	}
	h.box = rect{}
	if len(h.sigs) == 0 || a.dialog != nil {
		return
	}
	p := a.activePane
	if p == nil || p.current() == nil || p.current().view != h.view {
		return
	}
	caret := h.view.Primary().Pos
	ax, ay, ok := a.caretScreenPos(p, h.view, editor.Pos{Line: caret.Line, Col: min(h.open.Col+1, len(h.view.Doc.Line(caret.Line)))})
	if !ok {
		return
	}
	if h.open.Line != caret.Line {
		if x, _, ok := a.caretScreenPos(p, h.view, editor.Pos{Line: caret.Line, Col: 0}); ok {
			ax = x
		}
	}
	sw, _ := a.screen.Size()
	bg := a.st.get("dialog")
	dim := a.st.get("dialog.dim")
	hit := a.accent(bg).Bold(true)

	rows := make([][]hintPiece, 0, len(h.sigs))
	w := 0
	for _, sig := range h.sigs {
		active := sig.Active(h.arg)
		fits := active >= 0 || len(sig.Params) == 0 && h.arg == 0
		var row []hintPiece
		add := func(s string, style int) {
			if !fits {
				style = 2
			}
			row = append(row, hintPiece{s, style})
		}
		if len(sig.Params) == 0 {
			add("no parameters", 2)
		}
		for i, ps := range sig.Params {
			if i > 0 {
				add(", ", 0)
			}
			st := 0
			if i == active {
				st = 1
			}
			add(ps, st)
		}
		if sig.Results != "" {
			add("  → "+sig.Results, 2)
		}
		n := 0
		for _, r := range row {
			n += textWidth(r.s)
		}
		w = max(w, n)
		rows = append(rows, row)
	}
	w = min(w+2, sw)
	height := len(rows)
	top := p.text.y
	y := ay - height
	if y < top {
		y = ay + 1
	}
	x := min(max(0, ax-1), max(0, sw-w))
	h.box = rect{x, y, w, height}
	a.shadow(h.box)
	a.fill(h.box, bg)
	for i, row := range rows {
		cx, maxX := x+1, x+w-1
		for _, r := range row {
			st := bg
			switch r.style {
			case 1:
				st = hit
			case 2:
				st = dim.Background(bgOf(bg))
			}
			if cx >= maxX {
				break
			}
			cx += a.drawText(cx, y+i, maxX-cx, truncate(r.s, maxX-cx), st)
		}
	}
}
