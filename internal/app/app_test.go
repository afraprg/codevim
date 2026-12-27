package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"

	"codevim/internal/keymap"
	"codevim/internal/termcaps"
)

func TestMain(m *testing.M) {
	// Never touch the developer's real clipboard from tests.
	os.Setenv("CODEVIM_NO_SYSTEM_CLIPBOARD", "1")
	os.Exit(m.Run())
}

// harness runs a real App on a simulated screen.
type harness struct {
	t    testing.TB
	a    *App
	s    tcell.SimulationScreen
	errc chan error
	root string
	once sync.Once
}

func newHarness(t testing.TB, root string, files ...FileArg) *harness {
	t.Helper()
	return newHarnessOn(t, root, nil, files...)
}

// newHarnessOn is newHarness with the editor drawing on wrap(s) instead of
// the simulation screen s itself.
func newHarnessOn(t testing.TB, root string, wrap func(tcell.SimulationScreen) tcell.Screen, files ...FileArg) *harness {
	t.Helper()
	s := tcell.NewSimulationScreen("UTF-8")
	var screen tcell.Screen = s
	if wrap != nil {
		screen = wrap(s)
	}
	if root == "" {
		root = t.TempDir()
	}
	a, err := New(Options{
		Root: root, Files: files, NoSession: true, Screen: screen,
		ConfigDir: t.TempDir(), StateDir: t.TempDir(), GOOS: "linux",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Suggestions would take Enter, Tab and the arrows after typing; the
	// tests that want them turn them on (enableSuggestions).
	a.cfg.Editor.Suggestions = false
	a.cfg.Editor.ParameterHints = false
	h := &harness{t: t, a: a, s: s, errc: make(chan error, 1), root: root}
	s.SetSize(120, 36) // before the loop starts: no concurrent access
	go func() { h.errc <- a.Run() }()
	t.Cleanup(h.close)
	h.sync()
	return h
}

// do runs fn on the event loop and waits for it (and everything queued
// before it) to finish.
func (h *harness) do(fn func(a *App)) {
	h.t.Helper()
	done := make(chan struct{})
	h.a.post(func() {
		if fn != nil {
			fn(h.a)
		}
		close(done)
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		h.t.Fatal("event loop did not respond")
	}
}

func (h *harness) sync() { h.do(nil) }

func (h *harness) close() { h.once.Do(h.doClose) }

func (h *harness) doClose() {
	select {
	case <-h.a.done:
	default:
		h.a.post(func() { h.a.quit = true })
	}
	select {
	case err := <-h.errc:
		if err != nil {
			h.t.Errorf("Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		h.t.Error("app did not exit")
	}
}

var namedKeys = map[string]tcell.Key{
	"enter": tcell.KeyEnter, "esc": tcell.KeyEsc, "tab": tcell.KeyTab, "backspace": tcell.KeyBackspace,
	"delete": tcell.KeyDelete, "up": tcell.KeyUp, "down": tcell.KeyDown, "left": tcell.KeyLeft,
	"right": tcell.KeyRight, "home": tcell.KeyHome, "end": tcell.KeyEnd, "pgup": tcell.KeyPgUp,
	"pgdn": tcell.KeyPgDn, "f1": tcell.KeyF1, "f2": tcell.KeyF2, "f3": tcell.KeyF3, "f5": tcell.KeyF5, "f6": tcell.KeyF6, "f7": tcell.KeyF7, "f10": tcell.KeyF10, "f12": tcell.KeyF12,
	"insert": tcell.KeyInsert,
}

// press injects key chords like "ctrl+s" or sequences like "ctrl+k w".
func (h *harness) press(keys string) {
	h.t.Helper()
	seq, err := keymap.ParseSequence(keys)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, c := range seq {
		var mod tcell.ModMask
		if c.Mod&keymap.Ctrl != 0 {
			mod |= tcell.ModCtrl
		}
		if c.Mod&keymap.Alt != 0 {
			mod |= tcell.ModAlt
		}
		if c.Mod&keymap.Shift != 0 {
			mod |= tcell.ModShift
		}
		if k, ok := namedKeys[c.Key]; ok {
			h.s.InjectKey(k, 0, mod)
		} else {
			r := []rune(c.Key)[0]
			if c.Key == "space" {
				r = ' '
			} else if len([]rune(c.Key)) != 1 {
				h.t.Fatalf("press: unsupported key %q", c.Key)
			}
			h.s.InjectKey(tcell.KeyRune, r, mod)
		}
	}
	h.sync()
}

func (h *harness) typeText(s string) {
	for _, r := range s {
		if r == '\n' {
			h.s.InjectKey(tcell.KeyEnter, 0, 0)
			continue
		}
		h.s.InjectKey(tcell.KeyRune, r, 0)
	}
	h.sync()
}

// screen renders a frame and returns it as text lines.
func (h *harness) screen() []string {
	var cells []tcell.SimCell
	var w, ht int
	h.do(func(a *App) {
		a.draw()
		cells, w, ht = h.s.GetContents()
		cells = append([]tcell.SimCell(nil), cells...)
	})
	lines := make([]string, ht)
	for y := 0; y < ht; y++ {
		var b strings.Builder
		for x := 0; x < w; x++ {
			c := cells[y*w+x]
			if len(c.Runes) == 0 {
				b.WriteByte(' ')
				continue
			}
			b.WriteString(string(c.Runes))
			if cw := uniseg.StringWidth(string(c.Runes)); cw > 1 {
				x += cw - 1 // skip the continuation cell of wide characters
			}
		}
		lines[y] = strings.TrimRight(b.String(), " ")
	}
	return lines
}

func (h *harness) resize(w, ht int) {
	h.do(func(a *App) {
		h.s.SetSize(w, ht)
		a.handleEvent(tcell.NewEventResize(w, ht))
	})
}

func (h *harness) screenText() string { return strings.Join(h.screen(), "\n") }

func (h *harness) wantScreen(sub string) {
	h.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		s := h.screenText()
		if strings.Contains(s, sub) {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("screen does not contain %q:\n%s", sub, s)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (h *harness) docText() string {
	var s string
	h.do(func(a *App) {
		if v := a.activeView(); v != nil {
			s = v.Doc.Text()
		}
	})
	return s
}

func writeFile(t testing.TB, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestOpenEditSave(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "main.go")
	writeFile(t, p, "package main\n\nfunc main() {\n}\n")
	h := newHarness(t, root, FileArg{Path: p, Line: 3, Col: 14})

	scr := h.screenText()
	for _, want := range []string{"main.go", "package main", "Go", "Ln 3, Col 14", "LF", "UTF-8"} {
		if !strings.Contains(scr, want) {
			t.Errorf("screen missing %q:\n%s", want, scr)
		}
	}
	h.press("enter")
	h.typeText(`println("hi")`)
	if got := h.docText(); !strings.Contains(got, "func main() {\n\tprintln(\"hi\")\n}") {
		t.Fatalf("auto-indent/auto-close failed:\n%q", got)
	}
	h.wantScreen("main.go ●")
	h.press("ctrl+s")
	data, _ := os.ReadFile(p)
	if !strings.Contains(string(data), "\tprintln(\"hi\")") {
		t.Fatalf("file not saved: %q", data)
	}
	h.press("ctrl+z")
	if strings.Contains(h.docText(), "println") {
		t.Fatalf("undo did not remove typed text: %q", h.docText())
	}
	h.press("ctrl+shift+z")
	if !strings.Contains(h.docText(), "println") {
		t.Fatal("redo failed")
	}
}

func TestCommandPaletteAndSequences(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a.txt")
	writeFile(t, p, strings.Repeat("word ", 60)+"\n")
	h := newHarness(t, root, FileArg{Path: p})
	h.press("ctrl+shift+a")
	h.wantScreen("Command Palette")
	h.typeText("togwrap")
	h.wantScreen("Toggle Word Wrap")
	h.press("enter")
	var wrap bool
	h.do(func(a *App) { wrap = a.opts.WordWrap })
	if !wrap {
		t.Fatal("word wrap not toggled from palette")
	}
	h.press("ctrl+k w") // chord sequence fallback
	h.do(func(a *App) { wrap = a.opts.WordWrap })
	if wrap {
		t.Fatal("ctrl+k w did not toggle word wrap")
	}
	h.press("f1")
	h.wantScreen("Command Palette")
	h.press("esc")
	h.do(func(a *App) {
		if a.dialog != nil {
			t.Error("esc did not close the palette")
		}
	})
}

func TestFindReplace(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a.txt")
	writeFile(t, p, "foo bar foo\nbaz foo\n")
	h := newHarness(t, root, FileArg{Path: p})
	h.press("ctrl+f")
	h.typeText("foo")
	h.wantScreen("1/3")
	h.press("enter")
	h.wantScreen("2/3")
	h.press("ctrl+r")
	h.press("tab")
	h.typeText("qux")
	h.press("alt+a")
	if got := h.docText(); got != "qux bar qux\nbaz qux\n" {
		t.Fatalf("replace all: %q", got)
	}
	h.press("esc")
	h.do(func(a *App) {
		if a.find.open {
			t.Error("find bar still open")
		}
	})
}

func TestFileSearchOpensFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "pkg", "server", "handler.go"), "package server\n")
	writeFile(t, filepath.Join(root, "README.md"), "# hi\n")
	writeFile(t, filepath.Join(root, "node_modules", "x", "handler.js"), "x\n")
	writeFile(t, filepath.Join(root, ".gitignore"), "node_modules/\n")
	h := newHarness(t, root)
	h.press("ctrl+shift+n")
	h.typeText("hand")
	h.wantScreen("pkg/server/handler.go")
	if strings.Contains(h.screenText(), "node_modules") {
		t.Error("gitignored file listed")
	}
	h.typeText(":1")
	h.press("enter")
	h.wantScreen("package server")
	h.do(func(a *App) {
		if v := a.activeView(); v == nil || !strings.HasSuffix(v.Doc.Path, "handler.go") {
			t.Error("handler.go not opened")
		}
	})
}

func TestProjectSearch(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package a\n// TODO: one\n")
	writeFile(t, filepath.Join(root, "sub", "b.go"), "package b\nvar x = 1 // TODO two\n")
	h := newHarness(t, root)
	h.do(func(a *App) { a.cfg.Search.UseRipgrep = false })
	h.press("ctrl+shift+f")
	h.typeText("TODO")
	h.wantScreen("2 matches in 2 files")
	h.wantScreen("sub/b.go:2")
	h.press("down")
	h.press("enter")
	h.do(func(a *App) {
		v := a.activeView()
		if v == nil {
			t.Error("no file opened")
		}
		if got := v.SelectedText(); got != "TODO" {
			t.Errorf("selection = %q", got)
		}
	})
}

func TestExplorerCreateRenameDelete(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "keep.txt"), "x\n")
	h := newHarness(t, root)
	h.do(func(a *App) {
		a.explorer.visible = true
		a.focus = focusExplorer
	})
	h.wantScreen("keep.txt")
	h.press("n")
	h.wantScreen("New File")
	h.typeText("dir/new.txt")
	h.press("enter")
	if !fileExists(filepath.Join(root, "dir", "new.txt")) {
		t.Fatal("file not created")
	}
	h.do(func(a *App) {
		if v := a.activeView(); v == nil || filepath.Base(v.Doc.Path) != "new.txt" {
			t.Error("new file not opened")
		}
		a.focus = focusExplorer
		a.selectNode(a.tree.Reveal(filepath.Join(root, "keep.txt")))
	})
	h.press("r")
	h.wantScreen("Rename")
	h.press("ctrl+a")
	h.typeText("kept.txt")
	h.press("enter")
	if !fileExists(filepath.Join(root, "kept.txt")) || fileExists(filepath.Join(root, "keep.txt")) {
		t.Fatal("rename failed")
	}
	h.do(func(a *App) {
		a.focus = focusExplorer
		a.selectNode(a.tree.Reveal(filepath.Join(root, "kept.txt")))
	})
	h.press("delete")
	h.wantScreen("Delete")
	h.press("enter") // default button is Cancel
	if !fileExists(filepath.Join(root, "kept.txt")) {
		t.Fatal("Enter deleted although Cancel is the default")
	}
	h.press("delete")
	h.typeText("d") // button hotkey
	if fileExists(filepath.Join(root, "kept.txt")) {
		t.Fatal("delete failed")
	}
}

func TestQuitConfirmsUnsaved(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a.txt")
	writeFile(t, p, "hello\n")
	h := newHarness(t, root, FileArg{Path: p})
	h.typeText("X")
	h.press("ctrl+q")
	h.wantScreen("unsaved changes")
	h.press("esc") // cancel
	h.do(func(a *App) {
		if a.quit {
			t.Error("quit despite cancel")
		}
	})
	h.press("ctrl+w")
	h.wantScreen("Save changes to a.txt")
	h.press("enter") // Save
	data, _ := os.ReadFile(p)
	if string(data) != "Xhello\n" {
		t.Fatalf("saved %q", data)
	}
	h.s.InjectKey(tcell.KeyRune, 'q', tcell.ModCtrl) // the loop exits: no sync
	select {
	case <-h.a.done:
	case <-time.After(2 * time.Second):
		t.Fatal("did not quit when nothing is dirty")
	}
}

func TestSplitSharesDocument(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a.txt")
	writeFile(t, p, "one\ntwo\n")
	h := newHarness(t, root, FileArg{Path: p})
	h.press("ctrl+k \\")
	h.do(func(a *App) {
		if n := len(a.allPanes()); n != 2 {
			t.Errorf("panes = %d", n)
		}
	})
	h.typeText("Z")
	h.press("ctrl+k o")
	h.do(func(a *App) {
		v := a.activeView()
		if v.Doc.Line(0) != "Zone" {
			t.Errorf("other pane sees %q", v.Doc.Line(0))
		}
		if v.Primary().Pos.Col != 0 {
			t.Errorf("independent cursor moved to %v", v.Primary().Pos)
		}
	})
	h.press("ctrl+k x")
	h.do(func(a *App) {
		if n := len(a.allPanes()); n != 1 {
			t.Errorf("panes after close = %d", n)
		}
	})
}

func TestMultiCursorKeys(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a.txt")
	writeFile(t, p, "ab ab ab\n")
	h := newHarness(t, root, FileArg{Path: p})
	h.press("alt+j")
	h.press("alt+j")
	h.press("alt+j")
	h.typeText("X")
	if got := h.docText(); got != "X X X\n" {
		t.Fatalf("multi-cursor edit: %q", got)
	}
}

func TestGotoLineAndToggleComment(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "x.py")
	writeFile(t, p, "a = 1\nb = 2\nc = 3\n")
	h := newHarness(t, root, FileArg{Path: p})
	h.press("ctrl+g")
	h.typeText("2")
	h.press("enter")
	h.press("ctrl+/")
	if got := h.docText(); got != "a = 1\n# b = 2\nc = 3\n" {
		t.Fatalf("comment toggle: %q", got)
	}
}

func TestClipboardRoundTrip(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a.txt")
	writeFile(t, p, "line1\nline2\n")
	h := newHarness(t, root, FileArg{Path: p})
	h.press("ctrl+c") // copies the whole line (no selection)
	h.press("down")
	h.press("ctrl+v")
	if got := h.docText(); got != "line1\nline1\nline2\n" {
		t.Fatalf("linewise paste: %q", got)
	}
}

func TestBracketedPaste(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a.go")
	writeFile(t, p, "")
	h := newHarness(t, root, FileArg{Path: p})
	h.do(func(a *App) {
		a.handleEvent(tcell.NewEventPaste(true))
	})
	h.typeText("func f() {\n\treturn\n}")
	h.do(func(a *App) { a.handleEvent(tcell.NewEventPaste(false)) })
	if got := h.docText(); got != "func f() {\n\treturn\n}" {
		t.Fatalf("paste should be inserted verbatim (no auto-indent/close): %q", got)
	}
}

func TestResizeAndUnicode(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "u.txt")
	writeFile(t, p, "日本語 👍🏽 é\n")
	h := newHarness(t, root, FileArg{Path: p})
	h.wantScreen("日本語")
	h.press("end")
	h.wantScreen("Col 12") // 6 + 1 + 2 + 1 + 1 = 11 visual columns, 1-based
	h.resize(40, 10)
	lines := h.screen()
	if len(lines) != 10 {
		t.Fatalf("height %d", len(lines))
	}
	h.resize(8, 3) // tiny terminals must not panic
	h.screen()
}

func TestTerminalRestoredOnPanic(t *testing.T) {
	h := newHarness(t, "")
	h.a.post(func() { panic("boom") })
	select {
	case err := <-h.errc:
		if err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("err = %v", err)
		}
		h.errc <- nil // let cleanup succeed
	case <-time.After(3 * time.Second):
		t.Fatal("panic not recovered")
	}
	select {
	case <-h.a.done:
	default:
		t.Fatal("shutdown not run after panic")
	}
}

func TestIntegratedTerminal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no pty on windows")
	}
	h := newHarness(t, "")
	h.do(func(a *App) { a.cfg.Terminal.Shell = "/bin/sh" })
	h.press("ctrl+k t")
	h.do(func(a *App) {
		if a.term.t == nil || a.focus != focusTerminal {
			t.Errorf("terminal not started/focused (status %q)", a.statusText)
		}
	})
	h.typeText("echo term-$((6*7))\n")
	h.wantScreen("term-42")
	h.press("alt+f12") // single-chord toggle works while the shell has focus; focused → hide
	h.do(func(a *App) {
		if a.term.visible || a.focus == focusTerminal {
			t.Errorf("terminal not hidden: visible=%v focus=%v exited=%v status=%q", a.term.visible, a.focus, a.term.t.Exited(), a.statusText)
		}
	})
}

func TestMouseClickAndWheel(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a.txt")
	var sb strings.Builder
	for i := 0; i < 200; i++ {
		sb.WriteString("line text\n")
	}
	writeFile(t, p, sb.String())
	h := newHarness(t, root, FileArg{Path: p})
	var tx, ty int
	h.do(func(a *App) {
		a.draw()
		x, y, ok := a.caretScreenPos(a.activePane, a.activeView(), editorPos(2, 5))
		if !ok {
			t.Error("line 3 not visible")
		}
		tx, ty = x, y
	})
	h.s.InjectMouse(tx, ty, tcell.Button1, 0)
	h.s.InjectMouse(tx, ty, tcell.ButtonNone, 0)
	h.sync()
	h.do(func(a *App) {
		if got := a.activeView().Primary().Pos; got != editorPos(2, 5) {
			t.Errorf("click put caret at %+v", got)
		}
	})
	h.s.InjectMouse(tx, ty, tcell.WheelDown, 0)
	h.sync()
	h.do(func(a *App) {
		if a.activeView().TopLine == 0 {
			t.Error("wheel did not scroll")
		}
	})
}

func TestExternalChangeReload(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a.txt")
	writeFile(t, p, "old\n")
	h := newHarness(t, root, FileArg{Path: p})
	time.Sleep(20 * time.Millisecond)
	writeFile(t, p, "new content\n")
	os.Chtimes(p, time.Now().Add(time.Second), time.Now().Add(time.Second))
	h.do(func(a *App) { a.handleEvent(tcell.NewEventFocus(true)) })
	if got := h.docText(); got != "new content\n" {
		t.Fatalf("clean buffer not reloaded: %q", got)
	}
	h.typeText("X")
	writeFile(t, p, "third\n")
	os.Chtimes(p, time.Now().Add(2*time.Second), time.Now().Add(2*time.Second))
	h.do(func(a *App) { a.handleEvent(tcell.NewEventFocus(true)) })
	h.wantScreen("File changed on disk")
	h.press("esc") // keep mine
	if got := h.docText(); got != "Xnew content\n" {
		t.Fatalf("modified buffer replaced: %q", got)
	}
}

func TestSessionRestore(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a.txt")
	writeFile(t, p, "one\ntwo\nthree\n")
	cfgDir, stateDir := t.TempDir(), t.TempDir()
	run := func(files ...FileArg) (*App, chan error, tcell.SimulationScreen) {
		s := tcell.NewSimulationScreen("UTF-8")
		a, err := New(Options{Root: root, Files: files, Screen: s, ConfigDir: cfgDir, StateDir: stateDir, GOOS: "linux"})
		if err != nil {
			t.Fatal(err)
		}
		s.SetSize(100, 30)
		errc := make(chan error, 1)
		go func() { errc <- a.Run() }()
		return a, errc, s
	}
	a, errc, s := run(FileArg{Path: p, Line: 3, Col: 2})
	s.InjectKey(tcell.KeyRune, 'q', tcell.ModCtrl)
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	a, errc, _ = run()
	done := make(chan struct{})
	a.post(func() {
		v := a.activeView()
		if v == nil || v.Doc.Path != p || v.Primary().Pos != editorPos(2, 1) {
			t.Errorf("session not restored: %+v", v)
		}
		a.quit = true
		close(done)
	})
	<-done
	<-errc
}

func TestShortcutsAndThemePicker(t *testing.T) {
	h := newHarness(t, "")
	h.press("ctrl+k h")
	h.wantScreen("Keyboard Shortcuts")
	h.typeText("duplicate")
	h.wantScreen("Ctrl+D")
	h.press("esc")
	h.press("f1")
	h.typeText("change theme")
	h.press("enter")
	h.wantScreen("Change Theme")
	h.typeText("daylight")
	h.press("enter")
	h.do(func(a *App) {
		if a.theme.Name != "daylight" {
			t.Errorf("theme %s", a.theme.Name)
		}
	})
}

func TestNoGoroutineLeak(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package a\n")
	cycle := func() {
		h := newHarness(t, root, FileArg{Path: filepath.Join(root, "a.go")})
		h.typeText("x")
		h.press("ctrl+shift+f")
		h.typeText("package")
		h.wantScreen("1 match")
		h.press("esc")
		h.close()
	}
	cycle() // warm up lazily started runtime/tcell goroutines
	time.Sleep(50 * time.Millisecond)
	before := runtime.NumGoroutine()
	for i := 0; i < 5; i++ {
		cycle()
	}
	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > before+2 {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			n := runtime.Stack(buf, true)
			t.Fatalf("goroutines: before %d, after %d\n%s", before, runtime.NumGoroutine(), buf[:n])
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestConfigApplied(t *testing.T) {
	cfgDir := t.TempDir()
	writeFile(t, filepath.Join(cfgDir, "config.toml"), "[search]\ncase_sensitive = true\n[appearance]\ntheme = \"contrast\"\nsidebar_visible = false\n[editor]\ntab_width = 2\nline_numbers = false\n")
	writeFile(t, filepath.Join(cfgDir, "keybindings.toml"), "\"file.save\" = [\"ctrl+k k\"]\n")
	root := t.TempDir()
	p := filepath.Join(root, "a.txt")
	writeFile(t, p, "x\n")
	s := tcell.NewSimulationScreen("UTF-8")
	a, err := New(Options{Root: root, Files: []FileArg{{Path: p}}, NoSession: true, Screen: s, ConfigDir: cfgDir, StateDir: t.TempDir(), GOOS: "linux"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.shutdown()
	if !a.find.caseSens || !a.psState.caseSens || a.theme.Name != "contrast" || a.explorer.visible || a.cfg.Editor.LineNumbers {
		t.Fatalf("config not applied: case=%v theme=%s sidebar=%v", a.find.caseSens, a.theme.Name, a.explorer.visible)
	}
	if v := a.activeView(); v.Doc.TabWidth != 2 {
		t.Fatalf("tab width %d", v.Doc.TabWidth)
	}
	if cmd, _ := a.keys.Lookup("", mustSeq(t, "ctrl+k k")); cmd != "file.save" {
		t.Fatalf("user binding: %q", cmd)
	}
	if cmd, _ := a.keys.Lookup("", mustSeq(t, "ctrl+s")); cmd == "file.save" {
		t.Fatal("user binding must replace the default keys")
	}
}

func mustSeq(t *testing.T, s string) keymap.Sequence {
	seq, err := keymap.ParseSequence(s)
	if err != nil {
		t.Fatal(err)
	}
	return seq
}

// In a terminal without extended key reporting, Ctrl+Shift+F arrives as
// Ctrl+F. The app must say so once, point at a key that works, and stop
// advertising keys the terminal cannot send. A real Ctrl+Shift chord proves
// the terminal supports them after all.
func TestLegacyTerminalKeys(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a.go"), []byte("package a // needle\n"), 0o644)
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "a.go")})
	h.do(func(a *App) {
		a.kbd = termcaps.Caps{Answered: true, Program: "Terminal.app"}
		a.extKeys = false
		if got := a.keyLabel("view.commandPalette"); got != "F1" {
			t.Errorf("palette key shown as %q, want F1", got)
		}
		if got := a.keyHint("find.inProject"); got != "Ctrl+K F" {
			t.Errorf("find-in-project hint %q", got)
		}
	})
	h.press("ctrl+f") // what Terminal.app sends for Ctrl+Shift+F
	h.wantScreen("For Find in Project use Ctrl+K F")
	h.press("esc")
	h.press("ctrl+k f")
	h.typeText("needle")
	h.wantScreen("1 match")
	h.press("esc")
	h.press("f1")
	h.wantScreen("Command Palette")
	h.press("esc")
	h.press("ctrl+a") // tipped once per key: Select All, then no repeat
	h.wantScreen("For Command Palette use F1")
	h.do(func(a *App) { a.setStatus(statusInfo, "") })
	h.press("ctrl+f")
	h.press("esc")
	if strings.Contains(h.screenText(), "For Find in Project") {
		t.Error("tip repeated")
	}
	h.press("ctrl+shift+u") // a terminal that sends this supports extended keys
	h.do(func(a *App) {
		if !a.extKeys {
			t.Error("extended key reporting not learned")
		}
	})
}

// A panic of the event loop restores the terminal, saves unsaved buffers and
// writes crash.log to the state folder.
func TestCrashRestoresTerminalAndWritesLog(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.txt")
	writeFile(t, path, "x\n")
	h := newHarness(t, root, FileArg{Path: path})
	h.typeText("unsaved")
	h.a.post(func() { panic("boom") })
	var err error
	select {
	case err = <-h.errc:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return")
	}
	h.once.Do(func() {}) // Run has returned: nothing to close
	var crash *CrashError
	if !errors.As(err, &crash) {
		t.Fatalf("Run returned %v, want a *CrashError", err)
	}
	if !strings.Contains(crash.Report, "panic: boom") {
		t.Errorf("report: %q", crash.Report)
	}
	logged, rerr := os.ReadFile(crash.Log)
	if rerr != nil || !strings.Contains(string(logged), "panic: boom") {
		t.Errorf("crash.log %q: %q %v", crash.Log, logged, rerr)
	}
	if filepath.Dir(crash.Log) != h.a.stateDir {
		t.Errorf("crash.log is in %s, want the state folder %s", filepath.Dir(crash.Log), h.a.stateDir)
	}
	rs := h.a.Recovered()
	if len(rs) != 1 || rs[0].Original != path {
		t.Fatalf("recovered: %+v", rs)
	}
	if saved, _ := os.ReadFile(rs[0].Copy); string(saved) != "unsavedx\n" {
		t.Errorf("recovery file: %q", saved)
	}
	select {
	case <-h.a.done:
	default:
		t.Error("background work was not stopped")
	}
}
