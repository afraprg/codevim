package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v2"

	"codevim/internal/termpanel"
)

type termState struct {
	t       *termpanel.Terminal
	visible bool
	height  int
	pending atomic.Bool // a redraw is already queued
	hits    []termHit   // header buttons, set while drawing
}

type termHit struct {
	r      rect
	action string // "hide" or "restart"
}

func (a *App) focusTerminal() {
	if a.term.t == nil || a.term.t.Exited() {
		if !a.startTerminal() {
			return
		}
	}
	a.term.visible = true
	a.focus = focusTerminal
}

// toggleTerminal: hidden → show+focus; shown → focus; focused → hide.
func (a *App) toggleTerminal() {
	switch {
	case !a.term.visible:
		a.focusTerminal()
	case a.focus != focusTerminal:
		a.focusTerminal()
	default:
		a.term.visible = false
		a.focus = focusEditor
	}
}

func (a *App) startTerminal() bool {
	if a.term.t != nil {
		a.term.t.Close()
		a.term.t = nil
	}
	a.term.visible = true
	a.computeLayout()
	r := a.geo.terminal
	cols, rows := r.w-1, r.h-1
	if cols < 10 {
		cols = 80
	}
	if rows < 2 {
		rows = 10
	}
	var started *termpanel.Terminal // set before the callbacks run: they post to this goroutine
	t, err := termpanel.Start(a.cfg.Terminal.Shell, a.root, cols, rows, func() {
		// Coalesce bursts of output into one redraw.
		if a.term.pending.CompareAndSwap(false, true) {
			time.AfterFunc(8*time.Millisecond, func() {
				a.post(func() { a.term.pending.Store(false) })
			})
		}
	}, func() {
		a.post(func() {
			if why := started.Failure(); why != "" {
				a.errorf("Terminal stopped: it could not display the shell's output (%s). Press Restart to start a new shell.", why)
			} else {
				a.infof("Terminal exited")
			}
			if a.focus == focusTerminal {
				a.focus = focusEditor
			}
		})
	})
	if err != nil {
		a.term.visible = false
		a.errorf("Terminal: %v", err)
		return false
	}
	started = t
	a.term.t = t
	return true
}

func (a *App) closeTerminal() {
	if a.term.t != nil {
		a.term.t.Close()
		a.term.t = nil
	}
}

// restartTerminal starts a fresh shell in the panel and focuses it.
func (a *App) restartTerminal() {
	if a.startTerminal() {
		a.focus = focusTerminal
	}
}

// termTitle is what the header shows after "TERMINAL": the window title the
// shell set, or else the shell's name.
func (a *App) termTitle() string {
	t := a.term.t
	if t == nil {
		return ""
	}
	if title := strings.TrimSpace(t.Title()); title != "" {
		return title
	}
	return filepath.Base(t.Shell())
}

// drawTerminal draws the panel: a header that is also the resize handle,
// then the shell's screen.
//
//	TERMINAL  zsh                                   Ctrl+` hide   ×
//
// The title takes the accent colour while the shell has the keyboard, like
// the explorer's. The right side says how to leave or enter with the keyboard
// and carries the buttons: Restart once the shell has exited, × to hide.
func (a *App) drawTerminal() {
	r := a.geo.terminal
	bg := a.st.get("terminal")
	a.fill(r, bg)
	t := a.term.t
	exited := t != nil && t.Exited()
	focused := a.focus == focusTerminal && a.dialog == nil && t != nil && !exited
	a.term.hits = a.term.hits[:0]

	hdr := a.st.get("tabs")
	a.fill(rect{r.x, r.y, r.w, 1}, hdr)
	titleSt := hdr.Bold(true)
	if focused {
		titleSt = a.accent(titleSt)
	}
	// Right side first, so the title knows how much room is left.
	rx := r.x + r.w
	button := func(label, action string, st tcell.Style) {
		w := textWidth(label)
		if rx-w <= r.x+12 {
			return
		}
		rx -= w
		a.drawText(rx, r.y, w, label, st)
		a.term.hits = append(a.term.hits, termHit{rect{rx, r.y, w, 1}, action})
	}
	button(" × ", "hide", hdr)
	if exited || t == nil {
		rx--
		label := " Restart "
		if t == nil {
			label = " Start "
		}
		button(label, "restart", a.st.get("dialog.button"))
	} else if key := a.keyHint("view.toggleTerminal"); key != "" {
		hint := key + " focus "
		if focused {
			hint = key + " hide "
		}
		if w := textWidth(hint); rx-w > r.x+24 {
			rx -= w
			a.drawText(rx, r.y, w, hint, hdr)
		}
	}
	x := r.x + 1
	x += a.drawText(x, r.y, rx-x, "TERMINAL", titleSt)
	if exited {
		x += 2
		x += a.drawText(x, r.y, rx-x, " exited ", a.st.get("statusbar.warn"))
	}
	if title := a.termTitle(); title != "" && rx-x > 6 {
		a.drawText(x+2, r.y, rx-x-3, truncate(title, rx-x-3), hdr)
	}

	// One column of padding keeps output off the panel's left edge.
	body := rect{r.x + 1, r.y + 1, r.w - 1, r.h - 1}
	if body.w < 2 || body.h < 1 {
		return
	}
	if t == nil {
		// Empty state, in the voice of the start screen.
		msg := "No shell running"
		hint := "Press " + a.keyHint("view.toggleTerminal") + " or click Start"
		y := body.y + (body.h-2)/2
		a.drawText(body.x+max(0, (body.w-textWidth(msg))/2), y, body.w, msg, a.withFg(bg, "sidebar"))
		if y+1 < body.y+body.h {
			a.drawText(body.x+max(0, (body.w-textWidth(hint))/2), y+1, body.w, hint, a.withFg(bg, "tabs"))
		}
		return
	}
	t.Resize(body.w, body.h)
	cells, cx, cy, cursorVisible := t.Snapshot()
	defFg, defBg, _ := bg.Decompose()
	for y := 0; y < len(cells) && y < body.h; y++ {
		for x := 0; x < len(cells[y]) && x < body.w; x++ {
			c := cells[y][x]
			st := tcell.StyleDefault.Foreground(a.termColor(c.FG, defFg, c.BG < 1<<24)).Background(a.termColor(c.BG, defBg, true))
			if c.Attr&termpanel.AttrReverse != 0 {
				st = st.Reverse(true)
			}
			if c.Attr&termpanel.AttrBold != 0 {
				st = st.Bold(true)
			}
			if c.Attr&termpanel.AttrUnderline != 0 {
				st = st.Underline(true)
			}
			if c.Attr&termpanel.AttrItalic != 0 {
				st = st.Italic(true)
			}
			if exited {
				// What is left of a finished shell is history, not a prompt.
				st = st.Dim(true)
			}
			ch := c.Ch
			if ch == 0 {
				ch = ' '
			}
			a.screen.SetContent(body.x+x, body.y+y, ch, nil, st)
		}
	}
	if !cursorVisible || exited || cx >= body.w || cy >= body.h {
		return
	}
	if focused {
		a.screen.ShowCursor(body.x+cx, body.y+cy)
		a.screen.SetCursorStyle(tcell.CursorStyleSteadyBlock)
		return
	}
	// Without the keyboard the caret is a quiet block: it shows where
	// typing will resume, and that it will not go there now.
	ch, comb, st, _ := a.screen.GetContent(body.x+cx, body.y+cy)
	a.screen.SetContent(body.x+cx, body.y+cy, ch, comb, st.Background(fgOf(a.st.get("scrollbar"))))
}

// termColor maps an emulator colour to the screen: the first 16 come from the
// theme when it defines them, the rest of the 256 from the host palette, and
// 24-bit colours as they are.
//
// A light theme has to turn "white" text dark or it vanishes on the light
// panel. That is only right for text on the panel's own background, so onColor
// (a background, or text on an explicit background) gets real white instead:
// white-on-red stays white-on-red.
func (a *App) termColor(c uint32, def tcell.Color, onColor bool) tcell.Color {
	switch {
	case c >= 1<<24:
		return def
	case c < 16 && a.st.ansiOK[c]:
		if onColor && !a.theme.Dark {
			switch c {
			case 7:
				return tcell.NewRGBColor(0xdf, 0xe2, 0xe7)
			case 15:
				return tcell.NewRGBColor(0xff, 0xff, 0xff)
			}
		}
		return a.st.ansi[c]
	case c < 256:
		return tcell.PaletteColor(int(c))
	}
	return tcell.NewRGBColor(int32(c>>16&0xff), int32(c>>8&0xff), int32(c&0xff))
}

// termHeaderClick handles a press on the panel header: its buttons, or else
// focus plus the start of a resize drag (the header is the handle).
func (a *App) termHeaderClick(x, y int) {
	for _, h := range a.term.hits {
		if h.r.contains(x, y) {
			switch h.action {
			case "hide":
				a.term.visible = false
				if a.focus == focusTerminal {
					a.focus = focusEditor
				}
			case "restart":
				a.restartTerminal()
			}
			return
		}
	}
	if a.term.t != nil && !a.term.t.Exited() {
		a.focus = focusTerminal
	}
	a.mouse.drag = dragTerminal
}

// termKey encodes a key press for the shell.
func (a *App) termKey(k keyEvent) {
	t := a.term.t
	if t == nil {
		return
	}
	if k.text {
		t.Write([]byte(string(k.r)))
		return
	}
	appCursor := t.AppCursor()
	ev := k.ev
	mod := ev.Modifiers()
	prefix := ""
	if mod&tcell.ModAlt != 0 {
		prefix = "\x1b"
	}
	csiMod := 1
	if mod&tcell.ModShift != 0 {
		csiMod += 1
	}
	if mod&tcell.ModAlt != 0 {
		csiMod += 2
	}
	if mod&tcell.ModCtrl != 0 {
		csiMod += 4
	}
	arrow := func(c byte) string {
		if csiMod > 1 {
			return fmt.Sprintf("\x1b[1;%d%c", csiMod, c)
		}
		if appCursor {
			return "\x1bO" + string(c)
		}
		return "\x1b[" + string(c)
	}
	tilde := func(n int) string {
		if csiMod > 1 {
			return fmt.Sprintf("\x1b[%d;%d~", n, csiMod)
		}
		return fmt.Sprintf("\x1b[%d~", n)
	}
	var s string
	switch key := ev.Key(); {
	case key == tcell.KeyRune:
		r := ev.Rune()
		if mod&tcell.ModCtrl != 0 && r >= 'a' && r <= 'z' {
			s = string(rune(r - 'a' + 1))
		} else {
			s = prefix + string(r)
			prefix = ""
		}
	case key >= tcell.KeyCtrlA && key <= tcell.KeyCtrlZ:
		s = string(rune(key - tcell.KeyCtrlA + 1))
	case key == tcell.KeyCtrlSpace:
		s = "\x00"
	case key == tcell.KeyCtrlBackslash:
		s = "\x1c"
	case key == tcell.KeyCtrlRightSq:
		s = "\x1d"
	case key == tcell.KeyCtrlCarat:
		s = "\x1e"
	case key == tcell.KeyCtrlUnderscore:
		s = "\x1f"
	case key == tcell.KeyEnter:
		s = "\r"
	case key == tcell.KeyTab:
		s = "\t"
	case key == tcell.KeyBacktab:
		s = "\x1b[Z"
	case key == tcell.KeyBackspace:
		s = "\x7f"
		if mod&tcell.ModCtrl != 0 {
			s = "\x08"
		}
	case key == tcell.KeyEsc:
		s = "\x1b"
	case key == tcell.KeyUp:
		s = arrow('A')
	case key == tcell.KeyDown:
		s = arrow('B')
	case key == tcell.KeyRight:
		s = arrow('C')
	case key == tcell.KeyLeft:
		s = arrow('D')
	case key == tcell.KeyHome:
		s = arrow('H')
	case key == tcell.KeyEnd:
		s = arrow('F')
	case key == tcell.KeyInsert:
		s = tilde(2)
	case key == tcell.KeyDelete:
		s = tilde(3)
	case key == tcell.KeyPgUp:
		s = tilde(5)
	case key == tcell.KeyPgDn:
		s = tilde(6)
	case key >= tcell.KeyF1 && key <= tcell.KeyF4:
		s = "\x1bO" + string(rune('P'+key-tcell.KeyF1))
	case key >= tcell.KeyF5 && key <= tcell.KeyF12:
		codes := []int{15, 17, 18, 19, 20, 21, 23, 24}
		s = tilde(codes[key-tcell.KeyF5])
	default:
		return
	}
	if prefix != "" && s != "" && s[0] != '\x1b' {
		s = prefix + s
	}
	t.Write([]byte(s))
}
