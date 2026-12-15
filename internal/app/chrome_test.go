package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

// locate returns the cell of the first occurrence of text on screen.
func (h *harness) locate(text string) (x, y int) {
	h.t.Helper()
	for row, line := range h.screen() {
		if i := strings.Index(line, text); i >= 0 {
			return len([]rune(line[:i])), row
		}
	}
	h.t.Fatalf("%q is not on screen:\n%s", text, h.screenText())
	return 0, 0
}

func TestWelcomeIsOneAlignedClickableBlock(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package a\n")
	h := newHarness(t, root)
	h.wantScreen("Search files")
	x0, _ := h.locate("Search files")
	for _, label := range []string{"Recent files", "Find in project", "Command palette", "Keyboard shortcuts", "Quit"} {
		if x, _ := h.locate(label); x != x0 {
			t.Errorf("%q starts in column %d, want %d (one left edge)", label, x, x0)
		}
	}
	// The key column is aligned too.
	k0, _ := h.locate("Ctrl+Shift+N")
	if k, _ := h.locate("Ctrl+Q"); k != k0 {
		t.Errorf("keys start in columns %d and %d", k0, k)
	}
	// A row is a button.
	x, y := h.locate("Command palette")
	h.leftClick(x+2, y)
	h.wantScreen("Command Palette")
	h.press("esc")

	// It degrades instead of clipping when the pane is very short.
	h.resize(80, 12)
	h.wantScreen("Search files")
	h.wantScreen("Quit")
}

func TestStatusBarDropsLeastImportantFirst(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "main.go")
	writeFile(t, p, "package main\n")
	h := newHarness(t, root, FileArg{Path: p})
	status := func() string {
		s := h.screen()
		return s[len(s)-1]
	}
	h.resize(120, 20)
	h.do(func(a *App) { a.statusText = "" })
	wide := status()
	for _, want := range []string{"main.go", "Ln 1, Col 1", "UTF-8", "LF", "Go"} {
		if !strings.Contains(wide, want) {
			t.Errorf("wide status bar lacks %q: %q", want, wide)
		}
	}
	if strings.Contains(wide, "│") {
		t.Errorf("status fields are separated by space, not rules: %q", wide)
	}
	h.resize(60, 20)
	h.do(func(a *App) { a.statusText = "" })
	narrow := status()
	if !strings.Contains(narrow, "Ln 1, Col 1") || !strings.Contains(narrow, "main.go") {
		t.Errorf("narrow status bar must keep the file and the caret position: %q", narrow)
	}
	if strings.Contains(narrow, "UTF-8") {
		t.Errorf("narrow status bar should drop the encoding first: %q", narrow)
	}
	// Fields stay clickable where they are drawn.
	x, y := h.locate("Ln 1, Col 1")
	h.leftClick(x+1, y)
	h.wantScreen("Go to Line")
}

func TestSidebarYieldsOnNarrowTerminals(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "main.go")
	writeFile(t, p, "package main\n")
	h := newHarness(t, root, FileArg{Path: p})
	width := func() int {
		var w int
		h.do(func(a *App) { a.explorer.visible = true; a.draw(); w = a.geo.sidebar.w })
		return w
	}
	var configured int
	h.do(func(a *App) { configured = a.explorer.width })
	h.resize(160, 30)
	if got := width(); got != configured {
		t.Errorf("wide terminal: sidebar %d, want the configured %d", got, configured)
	}
	h.resize(72, 20)
	if got := width(); got >= configured || got > 72*3/10 {
		t.Errorf("72 columns: sidebar %d, want at most 30%%", got)
	}
	// Once the user sizes it, their choice wins.
	h.do(func(a *App) { a.explorer.width = 30; a.explorer.userSized = true })
	if got := width(); got != 30 {
		t.Errorf("user-sized sidebar: %d, want 30", got)
	}
}

func TestExplorerScrollThumbAndBadges(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 60; i++ {
		writeFile(t, filepath.Join(root, fmt.Sprintf("f%02d.go", i)), "package f\n")
	}
	writeFile(t, filepath.Join(root, "dir", "x.go"), "package x\n")
	h := newHarness(t, root)
	h.do(func(a *App) { a.explorer.visible = true; a.focus = focusExplorer })
	h.sync()
	var divider int
	h.do(func(a *App) { a.draw(); divider = a.geo.divider })
	thumb := 0
	cursorBar := false
	for _, line := range h.screen() {
		r := []rune(line)
		if divider < len(r) && r[divider] == '┃' {
			thumb++
		}
		if len(r) > 0 && r[0] == accentBar {
			cursorBar = true
		}
	}
	if thumb == 0 {
		t.Error("a long tree shows no scroll thumb on the sidebar edge")
	}
	if !cursorBar {
		t.Error("the focused explorer shows no accent bar on its cursor row")
	}
	// Folders are marked by their arrow, not a trailing slash.
	x, y := h.explorerRow("dir")
	row := []rune(h.screen()[y])
	if got := strings.TrimSpace(string(row[x-1 : x+6])); got != "▸ dir" && got != "▾ dir" {
		t.Errorf("folder row reads %q", got)
	}
}

func TestShortcutListIsAReadableReference(t *testing.T) {
	root := t.TempDir()
	h := newHarness(t, root)
	h.resize(120, 40)
	h.do(func(a *App) { a.runCommand("view.keyboardShortcuts") })
	h.wantScreen("Caret: Move Down")
	if strings.Contains(h.screenText(), "cursor.") || strings.Contains(h.screenText(), "pageUp") {
		t.Errorf("raw command ids leak into the list:\n%s", h.screenText())
	}
	// Alphabetical until something is typed.
	var labels []string
	h.do(func(a *App) {
		for _, it := range a.dialog.(*listDialog).items {
			labels = append(labels, it.label)
		}
	})
	for i := 1; i < len(labels); i++ {
		if labels[i-1] > labels[i] {
			t.Fatalf("list not sorted: %q before %q", labels[i-1], labels[i])
		}
	}
}

func TestConfirmButtons(t *testing.T) {
	for label, want := range map[string]bool{"Delete": true, "Discard": true, "Cancel": false, "Save All": false, "Move": false} {
		if dangerous(label) != want {
			t.Errorf("dangerous(%q) = %v", label, !want)
		}
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package a\n")
	h := newHarness(t, root)
	h.selectInExplorer(filepath.Join(root, "a.go"))
	h.press("delete")
	var box rect
	var hits []rect
	h.do(func(a *App) {
		a.draw()
		c := a.dialog.(*confirmDialog)
		box, hits = c.box, append([]rect(nil), c.hits...)
	})
	if len(hits) != 2 {
		t.Fatalf("buttons: %v", hits)
	}
	// Right-aligned, inside the box, not overlapping.
	last := hits[len(hits)-1]
	if last.x+last.w != box.x+box.w-2 {
		t.Errorf("buttons end at %d, box inner edge is %d", last.x+last.w, box.x+box.w-2)
	}
	if hits[0].x+hits[0].w >= hits[1].x+1 && hits[0].x+hits[0].w > hits[1].x {
		t.Errorf("buttons overlap: %v", hits)
	}
	// Cancel is the default, so Enter is safe.
	h.press("enter")
	if !fileExists(filepath.Join(root, "a.go")) {
		t.Fatal("Enter on the default button deleted the file")
	}
	// Clicking the Delete chip works.
	h.press("delete")
	h.do(func(a *App) { a.draw(); hits = append([]rect(nil), a.dialog.(*confirmDialog).hits...) })
	h.mouseAt(hits[0].x+2, hits[0].y, tcell.Button1)
	h.mouseAt(hits[0].x+2, hits[0].y, tcell.ButtonNone)
	h.sync()
	if fileExists(filepath.Join(root, "a.go")) {
		t.Fatal("clicking Delete did nothing")
	}
}

// Every built-in theme defines the roles the chrome relies on, so nothing
// silently falls back to plain editor colours.
func TestThemesDefineChromeRoles(t *testing.T) {
	root := t.TempDir()
	h := newHarness(t, root)
	h.do(func(a *App) {
		for _, th := range a.themes {
			for _, role := range []string{"accent", "scrollbar", "sidebar.guide", "sidebar.dropTarget", "dialog.button", "dialog.buttonFocus", "dialog.buttonDanger"} {
				if !th.Has(role) {
					t.Errorf("theme %s lacks %s", th.Name, role)
				}
			}
		}
	})
}
