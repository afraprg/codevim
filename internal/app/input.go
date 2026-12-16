package app

import (
	"strings"
	"time"
	"unicode"

	"github.com/gdamore/tcell/v2"

	"codevim/internal/editor"
	"codevim/internal/keymap"
)

// commandsAllowedInTerminal may be triggered by single-chord bindings while
// the integrated terminal has focus; every other key goes to the shell.
var commandsAllowedInTerminal = map[string]bool{
	"view.toggleTerminal": true,
	"view.toggleExplorer": true,
	"view.commandPalette": true,
}

func (a *App) handleKey(ev *tcell.EventKey) {
	// Whatever the key did, the suggestion popup follows the caret (or
	// closes when it has left the word).
	defer a.refreshHint()
	defer a.refilterSuggest()
	if a.pasting {
		switch ev.Key() {
		case tcell.KeyRune:
			a.pasteBuf = append(a.pasteBuf, ev.Rune())
		case tcell.KeyEnter:
			a.pasteBuf = append(a.pasteBuf, '\n')
		case tcell.KeyTab:
			a.pasteBuf = append(a.pasteBuf, '\t')
		}
		return
	}
	chord, r, isText := keymap.FromEvent(ev)
	k := keyEvent{ev: ev, chord: chord, r: r, text: isText}
	if k.is("esc") && a.cancelDrag() {
		return
	}
	if !isText {
		a.noteExtendedKey(chord)
	}

	if a.dialog != nil {
		a.dialog.key(a, k)
		return
	}
	if a.focus == focusTerminal && a.term.t != nil && !a.term.t.Exited() && a.term.visible {
		if !isText && len(a.pendingSeq) == 0 {
			if cmd, _ := a.keys.Lookup(keymap.Global, keymap.Sequence{chord}); commandsAllowedInTerminal[cmd] {
				a.runCommand(cmd)
				return
			}
		}
		a.termKey(k)
		return
	}
	if a.focus == focusTerminal {
		a.focus = focusEditor
	}
	if a.focus == focusFind && !a.find.open {
		a.focus = focusEditor
	}
	if a.focus == focusFind && len(a.pendingSeq) == 0 && a.findKey(k) {
		return
	}

	ctx := keymap.Global
	if a.focus == focusExplorer && a.explorer.visible {
		ctx = keymap.Explorer
		if isText {
			// Plain letters are commands in the explorer ("n", "shift+n").
			lc := unicode.ToLower(r)
			chord = keymap.Chord{Key: string(lc)}
			if lc != r {
				chord.Mod = keymap.Shift
			}
			isText = false
		}
	} else if a.focus == focusExplorer {
		a.focus = focusEditor
	}

	if a.focus == focusEditor && len(a.pendingSeq) == 0 && a.suggestKey(k) {
		return
	}
	if a.focus == focusEditor && len(a.pendingSeq) == 0 && a.hintKey(k) {
		return
	}
	if isText && len(a.pendingSeq) == 0 {
		if v := a.activeView(); v != nil && a.focus == focusEditor {
			v.Type(r)
			v.ScrollToCursor()
			a.suggestTyped(r)
			a.hintTyped(r)
		}
		return
	}
	if isText {
		chord = keymap.Chord{Key: string(unicode.ToLower(r))}
		if unicode.IsUpper(r) {
			chord.Mod = keymap.Shift
		}
	}
	seq := append(append(keymap.Sequence(nil), a.pendingSeq...), chord)
	cmd, prefix := a.keys.Lookup(ctx, seq)
	switch {
	case cmd != "":
		single := len(seq) == 1
		a.pendingSeq = nil
		a.runCommand(cmd)
		if single {
			a.tipAmbiguousKey(ctx, chord, cmd)
		}
	case prefix:
		a.pendingSeq = seq
	case len(a.pendingSeq) > 0:
		a.pendingSeq = nil
		a.setStatus(statusWarn, seq.Display(a.mac)+" is not bound")
	case ctx == keymap.Explorer && r != 0:
		a.explorerTypeAhead(r)
	}
}

// runCommand executes a registered command by id.
func (a *App) runCommand(id string) {
	c := a.cmds.get(id)
	if c == nil {
		a.errorf("Unknown command %s", id)
		return
	}
	c.run(a)
}

func (a *App) handlePaste(text string) {
	if text == "" {
		return
	}
	if a.dialog != nil {
		a.dialog.paste(a, text)
		return
	}
	switch a.focus {
	case focusExplorer:
		if a.explorerPaste(text) {
			return
		}
	case focusTerminal:
		if a.term.t != nil {
			a.term.t.Write([]byte("\x1b[200~" + text + "\x1b[201~"))
		}
		return
	case focusFind:
		if a.find.focusReplace {
			a.find.repl.insert(text)
		} else {
			a.find.query.insert(text)
			a.incrementalFind()
		}
		return
	}
	if v := a.activeView(); v != nil {
		a.focus = focusEditor
		v.Paste(strings.ReplaceAll(text, "\r\n", "\n"), false)
		v.ScrollToCursor()
	}
}

// --- mouse -----------------------------------------------------------------

type dragKind int

const (
	dragNone dragKind = iota
	dragText
	dragGutter
	dragSidebar
	dragSplit
	dragTerminal
	dragExplorer
)

type mouseState struct {
	down      bool
	rightDown bool
	lastClick time.Time
	lastX     int
	lastY     int
	clicks    int
	drag      dragKind
	dragPane  *pane
	dragSplit splitBar
	lineFrom  int
	wordFrom  [2]editor.Pos
}

func (m *mouseState) click(x, y int) int {
	now := time.Now()
	if now.Sub(m.lastClick) < 400*time.Millisecond && abs(x-m.lastX) <= 1 && y == m.lastY {
		m.clicks++
	} else {
		m.clicks = 1
	}
	if m.clicks > 3 {
		m.clicks = 1
	}
	m.lastClick, m.lastX, m.lastY = now, x, y
	return m.clicks
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func (a *App) paneAt(x, y int) *pane {
	for _, p := range a.allPanes() {
		if p.rect.contains(x, y) {
			return p
		}
	}
	return nil
}

func (a *App) handleMouse(ev *tcell.EventMouse) {
	defer a.refreshHint()
	x, y := ev.Position()
	btn := ev.Buttons()
	rightPress := btn&tcell.Button2 != 0 && !a.mouse.rightDown
	a.mouse.rightDown = btn&tcell.Button2 != 0
	if a.dialog != nil {
		a.dialog.mouse(a, ev)
		return
	}
	if a.suggestMouse(ev) {
		return
	}
	// Wheel scrolling.
	if btn&(tcell.WheelUp|tcell.WheelDown) != 0 {
		delta := 3
		if btn&tcell.WheelUp != 0 {
			delta = -3
		}
		switch {
		case a.geo.sidebar.contains(x, y):
			a.explorer.scrollBy(delta)
		case a.geo.terminal.contains(x, y):
			// The emulator has no scrollback; send arrow keys only in
			// full-screen apps would be surprising, so ignore.
		default:
			if p := a.paneAt(x, y); p != nil {
				if t := p.current(); t != nil {
					t.view.ScrollBy(delta)
				}
			}
		}
		return
	}
	pressed := btn&tcell.Button1 != 0
	if !pressed && btn&tcell.Button2 != 0 {
		if rightPress && !a.mouse.down {
			a.rightClick(x, y, true)
		}
		return
	}
	if !pressed && btn&tcell.Button3 != 0 {
		// Middle click closes tabs.
		if p := a.paneAt(x, y); p != nil && p.tabBar.contains(x, y) && !a.mouse.down {
			for _, h := range p.tabHits {
				if x >= h.x0 && x < h.x1 {
					a.activePane = p
					a.closeTab(p, h.index)
					return
				}
			}
		}
		return
	}
	if !pressed {
		if a.mouse.drag == dragExplorer {
			a.explorerDrop(x, y, ev.Modifiers())
		}
		a.mouse.down = false
		a.mouse.drag = dragNone
		return
	}
	if a.mouse.down {
		if a.mouse.drag == dragExplorer {
			a.explorerDrag(x, y, ev.Modifiers())
			return
		}
		a.mouseDrag(x, y)
		return
	}
	a.mouse.down = true
	a.mouseDown(x, y, ev.Modifiers())
}

func (a *App) mouseDown(x, y int, mods tcell.ModMask) {
	clicks := a.mouse.click(x, y)
	g := &a.geo
	// Resize handles.
	if g.divider >= 0 && x == g.divider && y < g.sidebar.h {
		a.mouse.drag = dragSidebar
		return
	}
	for _, b := range g.splitBars {
		if b.vertical && x == b.pos && y >= b.area.y && y < b.area.y+b.area.h {
			a.mouse.drag = dragSplit
			a.mouse.dragSplit = b
			return
		}
	}
	if g.terminal.w > 0 && y == g.terminal.y && x >= g.terminal.x {
		a.termHeaderClick(x, y)
		return
	}
	switch {
	case g.status.contains(x, y):
		for _, h := range g.statusHits {
			if x >= h.x0 && x < h.x1 {
				a.runCommand(h.cmd)
				return
			}
		}
		return
	case g.sidebar.contains(x, y):
		a.explorerClick(x, y, clicks, mods)
		return
	case g.terminal.contains(x, y):
		// A finished shell keeps its output until Restart is asked for.
		if a.term.t == nil || !a.term.t.Exited() {
			a.focusTerminal()
		}
		return
	}
	p := a.paneAt(x, y)
	if p == nil {
		return
	}
	a.activePane = p
	if p.tabBar.contains(x, y) {
		a.focus = focusEditor
		for _, h := range p.tabHits {
			if x >= h.x0 && x < h.x1 {
				if x == h.closeX {
					a.closeTab(p, h.index)
				} else {
					p.active = h.index
					a.onTabActivated()
				}
				return
			}
		}
		return
	}
	if p.findRect.contains(x, y) {
		a.findMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
		return
	}
	t := p.current()
	if t == nil {
		a.focus = focusEditor
		for _, h := range p.welcomeHits {
			if h.r.contains(x, y) {
				a.runCommand(h.cmd)
				break
			}
		}
		return
	}
	v := t.view
	a.focus = focusEditor
	if x < p.text.x {
		// Gutter: select lines.
		pos := a.screenToPos(p, v, p.text.x, y)
		v.SelectLine(pos.Line)
		a.mouse.drag = dragGutter
		a.mouse.dragPane = p
		a.mouse.lineFrom = pos.Line
		return
	}
	pos := a.screenToPos(p, v, x, y)
	switch {
	case mods&(tcell.ModAlt|tcell.ModMeta) != 0:
		v.ToggleCursorAt(pos)
		return
	case mods&tcell.ModCtrl != 0 && clicks == 1:
		// Ctrl+Click: go to the declaration of the name clicked.
		v.SetCursor(pos)
		v.Doc.SealUndo()
		a.goToDeclaration()
		return
	case mods&tcell.ModShift != 0:
		v.ExtendTo(pos)
	case clicks == 2:
		v.SelectWordAt(pos)
		s, e := v.Primary().Range()
		a.mouse.wordFrom = [2]editor.Pos{s, e}
	case clicks == 3:
		v.SelectLine(pos.Line)
		a.mouse.lineFrom = pos.Line
		a.mouse.drag = dragGutter
		a.mouse.dragPane = p
		return
	default:
		v.SetCursor(pos)
		a.mouse.wordFrom = [2]editor.Pos{pos, pos}
	}
	v.Doc.SealUndo()
	a.mouse.drag = dragText
	a.mouse.dragPane = p
}

func (a *App) mouseDrag(x, y int) {
	switch a.mouse.drag {
	case dragSidebar:
		w := x
		if w < 12 {
			w = 12
		}
		a.explorer.width = w
		a.explorer.userSized = true
	case dragSplit:
		b := a.mouse.dragSplit
		if b.area.w > 2 {
			r := float64(x-b.area.x) / float64(b.area.w)
			if r < 0.1 {
				r = 0.1
			}
			if r > 0.9 {
				r = 0.9
			}
			b.node.ratio = r
		}
	case dragTerminal:
		h := a.geo.status.y - y
		if a.geo.status.h == 0 {
			h = a.geo.h - y
		}
		if h >= 3 {
			a.term.height = h
		}
	case dragText, dragGutter:
		p := a.mouse.dragPane
		t := p.current()
		if t == nil {
			return
		}
		v := t.view
		// Auto-scroll when dragging past the edges.
		if y < p.text.y {
			v.ScrollBy(-1)
			y = p.text.y
		} else if y >= p.text.y+p.text.h {
			v.ScrollBy(1)
			y = p.text.y + p.text.h - 1
		}
		cx := x
		if cx < p.text.x {
			cx = p.text.x
		}
		pos := a.screenToPos(p, v, cx, y)
		if a.mouse.drag == dragGutter {
			from := a.mouse.lineFrom
			if pos.Line >= from {
				end := editor.Pos{Line: pos.Line + 1}
				if pos.Line+1 >= v.Doc.LineCount() {
					end = editor.Pos{Line: pos.Line, Col: len(v.Doc.Line(pos.Line))}
				}
				v.SetSelection(editor.Pos{Line: from}, end)
			} else {
				end := editor.Pos{Line: from + 1}
				if from+1 >= v.Doc.LineCount() {
					end = editor.Pos{Line: from, Col: len(v.Doc.Line(from))}
				}
				v.SetSelection(end, editor.Pos{Line: pos.Line})
			}
			return
		}
		ws, we := a.mouse.wordFrom[0], a.mouse.wordFrom[1]
		if pos.Less(ws) {
			v.SetSelection(we, pos)
		} else {
			v.SetSelection(ws, pos)
			if we.Less(pos) || pos == we {
				v.SetSelection(ws, pos)
			} else {
				v.SetSelection(ws, we)
			}
		}
	}
}
