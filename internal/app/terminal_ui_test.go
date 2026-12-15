package app

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"codevim/internal/theme"
)

// termHeader returns the text of the panel's header row and its position.
func (h *harness) termHeader() (text string, r rect) {
	h.t.Helper()
	h.do(func(a *App) { a.draw(); r = a.geo.terminal })
	if r.w == 0 {
		h.t.Fatal("terminal panel is not visible")
	}
	row := []rune(h.screen()[r.y])
	return string(row[r.x:]), r
}

func (h *harness) termButton(action string) (x, y int) {
	h.t.Helper()
	found := false
	h.do(func(a *App) {
		a.draw()
		for _, hit := range a.term.hits {
			if hit.action == action {
				x, y, found = hit.r.x+1, hit.r.y, true
			}
		}
	})
	if !found {
		h.t.Fatalf("no %q button in the terminal header", action)
	}
	return x, y
}

func TestTerminalPanelHeader(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no pty on windows")
	}
	root := t.TempDir()
	p := filepath.Join(root, "main.go")
	writeFile(t, p, "package main\n\nfunc main() {}\n")
	h := newHarness(t, root, FileArg{Path: p})
	h.resize(100, 30)
	h.do(func(a *App) { a.cfg.Terminal.Shell = "/bin/sh" })
	h.press("ctrl+k t")
	h.typeText("echo ready-$((1+1))\n")
	h.wantScreen("ready-2")

	// Focused: names the shell and says how to leave with the keyboard.
	hdr, r := h.termHeader()
	for _, want := range []string{"TERMINAL", "sh", "hide", "×"} {
		if !strings.Contains(hdr, want) {
			t.Errorf("focused header lacks %q: %q", want, hdr)
		}
	}
	// Output is padded off the panel's left edge.
	x, _ := h.locate("ready-2")
	if x != r.x+1 {
		t.Errorf("output starts in column %d, want %d (one column of padding)", x, r.x+1)
	}

	// Editor focused: the hint flips, and the shell keeps running.
	h.do(func(a *App) { a.focus = focusEditor })
	if hdr, _ = h.termHeader(); !strings.Contains(hdr, "focus") || strings.Contains(hdr, "hide") {
		t.Errorf("unfocused header should offer focus: %q", hdr)
	}

	// The header is the resize handle: dragging it up makes the panel taller,
	// and a press on it does not move the editor's caret.
	before := r.h
	h.mouseAt(r.x+20, r.y, tcell.Button1)
	h.mouseAt(r.x+20, r.y-4, tcell.Button1)
	h.mouseAt(r.x+20, r.y-4, tcell.ButtonNone)
	h.sync()
	_, r = h.termHeader()
	if r.h != before+4 {
		t.Errorf("panel height after dragging the header up 4 rows: %d, want %d", r.h, before+4)
	}
	h.do(func(a *App) {
		if a.focus != focusTerminal {
			t.Errorf("pressing the header should focus the terminal, focus=%v", a.focus)
		}
		if pos := a.activeView().Primary().Pos; pos.Line != 0 || pos.Col != 0 {
			t.Errorf("resizing moved the editor caret to %v", pos)
		}
	})
	// The last editor row above the panel is an ordinary editor row again.
	h.leftClick(r.x+12, r.y-1)
	h.do(func(a *App) {
		if a.focus != focusEditor {
			t.Errorf("clicking the row above the panel should go to the editor, focus=%v", a.focus)
		}
	})

	// × hides the panel without killing the shell.
	x, y := h.termButton("hide")
	h.leftClick(x, y)
	h.do(func(a *App) {
		if a.term.visible || a.term.t == nil || a.term.t.Exited() {
			t.Errorf("× should hide and keep the shell: visible=%v", a.term.visible)
		}
	})
}

func TestTerminalPanelExitedAndRestart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no pty on windows")
	}
	h := newHarness(t, t.TempDir())
	h.resize(100, 30)
	h.do(func(a *App) { a.cfg.Terminal.Shell = "/bin/sh" })
	h.press("ctrl+k t")
	h.typeText("echo keep-$((40+2))\n")
	h.wantScreen("keep-42")
	h.typeText("exit\n")
	h.wantScreen(" exited ")
	hdr, r := h.termHeader()
	if !strings.Contains(hdr, "Restart") {
		t.Errorf("exited header lacks a Restart button: %q", hdr)
	}
	// The output of a finished shell stays readable; clicking it does not
	// throw it away.
	h.leftClick(r.x+5, r.y+3)
	h.wantScreen("keep-42")
	h.do(func(a *App) {
		if !a.term.t.Exited() {
			t.Error("clicking the body restarted the shell")
		}
	})
	x, y := h.termButton("restart")
	h.leftClick(x, y)
	h.do(func(a *App) {
		if a.term.t == nil || a.term.t.Exited() || a.focus != focusTerminal {
			t.Errorf("Restart should start a focused shell (focus=%v)", a.focus)
		}
	})
	h.typeText("echo again-$((2*4))\n")
	h.wantScreen("again-8")
	if strings.Contains(h.screenText(), " exited ") {
		t.Error("the exited chip is still shown after a restart")
	}
	// Restart is also a palette command.
	h.do(func(a *App) {
		if a.cmds.get("view.restartTerminal") == nil {
			t.Error("no Restart Terminal command")
		}
	})
}

func TestTerminalColours(t *testing.T) {
	h := newHarness(t, t.TempDir())
	def := tcell.ColorGray
	rgb := func(c tcell.Color) [3]int32 { r, g, b := c.RGB(); return [3]int32{r, g, b} }
	h.do(func(a *App) {
		// Midnight and Daylight bring their own 16 colours.
		for _, name := range []string{"midnight", "daylight"} {
			a.setTheme(theme.Builtin(name))
			for i := uint32(0); i < 16; i++ {
				if !a.st.ansiOK[i] {
					t.Errorf("%s: terminal.ansi%d is not defined", name, i)
				}
			}
			if a.termColor(1, def, false) == tcell.PaletteColor(1) {
				t.Errorf("%s: ANSI red should come from the theme", name)
			}
		}
		// On a light panel "white" text is dark, but white on a colour, and
		// a white background, stay white.
		a.setTheme(theme.Builtin("daylight"))
		if c := rgb(a.termColor(15, def, false)); c[0] > 0x80 {
			t.Errorf("daylight: bright white text on the panel is %v, unreadable on a light background", c)
		}
		if c := rgb(a.termColor(15, def, true)); c != [3]int32{255, 255, 255} {
			t.Errorf("daylight: bright white on a colour is %v, want white", c)
		}
		// The 16-colour theme leaves them to the host terminal.
		a.setTheme(theme.Builtin("contrast"))
		if a.termColor(1, def, false) != tcell.PaletteColor(1) {
			t.Error("contrast: ANSI red should be the host terminal's")
		}
		// Defaults, the 256 palette and 24-bit colour.
		if a.termColor(1<<24, def, false) != def || a.termColor(1<<24+1, def, true) != def {
			t.Error("default colours should map to the panel's own")
		}
		if a.termColor(208, def, false) != tcell.PaletteColor(208) {
			t.Error("palette colour 208")
		}
		if c := rgb(a.termColor(0xff8700, def, false)); c != [3]int32{255, 135, 0} {
			t.Errorf("24-bit colour came out as %v", c)
		}
	})
}

func TestTerminalEmptyState(t *testing.T) {
	h := newHarness(t, t.TempDir())
	h.resize(100, 30)
	h.do(func(a *App) { a.term.visible = true })
	h.wantScreen("No shell running")
	if hdr, _ := h.termHeader(); !strings.Contains(hdr, "Start") {
		t.Errorf("empty panel lacks a Start button: %q", hdr)
	}
}
