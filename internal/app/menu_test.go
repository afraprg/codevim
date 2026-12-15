package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

// menu returns the open context menu (drawing first so its box is laid out).
func (h *harness) menu() (labels []string, keys []string, open bool) {
	h.t.Helper()
	h.do(func(a *App) {
		m, ok := a.dialog.(*contextMenu)
		if !ok {
			return
		}
		a.draw()
		open = true
		for i, it := range m.items {
			if !it.sep {
				labels = append(labels, it.label)
				keys = append(keys, m.keys[i])
			}
		}
	})
	return
}

// menuItemPos is the screen position of the menu item with label.
func (h *harness) menuItemPos(label string) (x, y int) {
	h.t.Helper()
	found := false
	h.do(func(a *App) {
		m, ok := a.dialog.(*contextMenu)
		if !ok {
			return
		}
		a.draw()
		for i, it := range m.items {
			if it.label == label && !it.sep {
				x, y, found = m.box.x+2, m.box.y+1+i, true
			}
		}
	})
	if !found {
		labels, _, _ := h.menu()
		h.t.Fatalf("no menu item %q (menu: %q)", label, labels)
	}
	return x, y
}

func (h *harness) mouseAt(x, y int, b tcell.ButtonMask) {
	h.s.InjectMouse(x, y, b, 0)
	h.sync()
}

func (h *harness) rightClick(x, y int) {
	h.mouseAt(x, y, tcell.Button2)
	h.mouseAt(x, y, tcell.ButtonNone)
}

func (h *harness) leftClick(x, y int) {
	h.mouseAt(x, y, tcell.Button1)
	h.mouseAt(x, y, tcell.ButtonNone)
}

// chooseMenu clicks the menu item with label.
func (h *harness) chooseMenu(label string) {
	h.t.Helper()
	x, y := h.menuItemPos(label)
	h.leftClick(x, y)
}

// explorerRow is the screen position of the explorer row named name.
func (h *harness) explorerRow(name string) (x, y int) {
	h.t.Helper()
	found := false
	h.do(func(a *App) {
		a.explorer.visible = true
		a.draw()
		for i, n := range a.explorerRows() {
			if n.Name == name {
				x, y, found = a.geo.sidebar.x+3, a.explorer.listTop+i-a.explorer.scroll, true
			}
		}
	})
	if !found {
		h.t.Fatalf("no explorer row %q", name)
	}
	return x, y
}

func (h *harness) clipboard() string {
	var s string
	h.do(func(a *App) { s, _ = a.clip.Paste() })
	return s
}

func contains(list []string, s string) bool {
	for _, l := range list {
		if l == s {
			return true
		}
	}
	return false
}

func TestExplorerContextMenu(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "alpha.go"), "package a\n")
	writeFile(t, filepath.Join(root, "sub", "beta.go"), "package b\n// needle\n")
	writeFile(t, filepath.Join(root, "other.go"), "package o\n// needle\n")
	h := newHarness(t, root)

	// A file row: open, split, copy, rename, delete...
	h.rightClick(h.explorerRow("alpha.go"))
	labels, keys, open := h.menu()
	if !open {
		t.Fatal("right click on a file opened no menu")
	}
	for _, want := range []string{"New File…", "New Folder…", "Open", "Open in Split Right", "Open in Split Down",
		"Find in Folder…", "Copy Path", "Copy Relative Path", "Copy Name", revealInOSTitle(), "Rename…", "Delete…",
		"Collapse All", "Show Hidden Files", "Refresh"} {
		if !contains(labels, want) {
			t.Errorf("file menu lacks %q: %q", want, labels)
		}
	}
	if k := keys[indexOf(labels, "Delete…")]; k == "" {
		t.Error("Delete… shows no shortcut")
	}
	h.chooseMenu("Copy Relative Path")
	if got := h.clipboard(); got != "alpha.go" {
		t.Errorf("relative path %q", got)
	}
	if _, _, open := h.menu(); open {
		t.Error("menu stayed open after choosing an item")
	}

	h.rightClick(h.explorerRow("alpha.go"))
	h.chooseMenu("Copy Path")
	if got := h.clipboard(); got != filepath.Join(root, "alpha.go") {
		t.Errorf("path %q", got)
	}

	h.rightClick(h.explorerRow("alpha.go"))
	h.chooseMenu("Rename…")
	h.wantScreen("New name for alpha.go")
	h.press("ctrl+a")
	h.typeText("gamma.go")
	h.press("enter")
	if !fileExists(filepath.Join(root, "gamma.go")) || fileExists(filepath.Join(root, "alpha.go")) {
		t.Fatal("rename from the menu failed")
	}

	h.rightClick(h.explorerRow("gamma.go"))
	h.chooseMenu("Delete…")
	h.wantScreen(`Delete file "gamma.go"?`)
	h.typeText("d")
	if fileExists(filepath.Join(root, "gamma.go")) {
		t.Fatal("delete from the menu failed")
	}

	// A folder: new file goes inside it; no Open items.
	h.rightClick(h.explorerRow("sub"))
	labels, _, _ = h.menu()
	if contains(labels, "Open in Split Right") {
		t.Error("folder menu offers to open the folder in a split")
	}
	h.chooseMenu("New File…")
	h.wantScreen("in sub/")
	h.typeText("delta.go")
	h.press("enter")
	if !fileExists(filepath.Join(root, "sub", "delta.go")) {
		t.Fatal("New File… did not create the file in the clicked folder")
	}

	// Find in Folder searches only that folder.
	h.do(func(a *App) { a.cfg.Search.UseRipgrep = true }) // scoped search must not use rg
	h.rightClick(h.explorerRow("sub"))
	h.chooseMenu("Find in Folder…")
	h.wantScreen("Find in sub/")
	h.typeText("needle")
	h.wantScreen("1 match in 1 file")
	h.press("esc")

	// Below the last row: the project root, which cannot be renamed.
	h.do(func(a *App) { a.draw() })
	var bx, by int
	h.do(func(a *App) { bx, by = a.geo.sidebar.x+2, a.geo.sidebar.y+a.geo.sidebar.h-2 })
	h.rightClick(bx, by)
	h.do(func(a *App) {
		m := a.dialog.(*contextMenu)
		for _, it := range m.items {
			if (it.label == "Rename…" || it.label == "Delete…") && !it.disabled {
				t.Errorf("%s enabled for the project root", it.label)
			}
		}
	})
	h.press("esc")
}

func indexOf(list []string, s string) int {
	for i, l := range list {
		if l == s {
			return i
		}
	}
	return -1
}

func TestExplorerOpenInSplit(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "one.go"), "package one\n")
	writeFile(t, filepath.Join(root, "two.go"), "package two\n")
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "one.go")})
	h.rightClick(h.explorerRow("two.go"))
	h.chooseMenu("Open in Split Right")
	h.do(func(a *App) {
		panes := a.allPanes()
		if len(panes) != 2 {
			t.Fatalf("%d panes", len(panes))
		}
		if p := a.activePane; len(p.tabs) != 1 || filepath.Base(p.current().ds.doc.Path) != "two.go" {
			t.Errorf("new pane does not hold just two.go: %d tabs", len(p.tabs))
		}
		if filepath.Base(panes[0].current().ds.doc.Path) != "one.go" {
			t.Error("left pane changed")
		}
		if a.focus != focusEditor {
			t.Error("focus not in the editor")
		}
	})
}

func TestTabContextMenu(t *testing.T) {
	root := t.TempDir()
	var files []FileArg
	for _, n := range []string{"a.go", "b.go", "c.go", "d.go"} {
		writeFile(t, filepath.Join(root, n), "package x\n")
		files = append(files, FileArg{Path: filepath.Join(root, n)})
	}
	h := newHarness(t, root, files...)
	tabPos := func(name string) (int, int) {
		var x, y int
		h.do(func(a *App) {
			a.draw()
			p := a.activePane
			for _, hit := range p.tabHits {
				if filepath.Base(p.tabs[hit.index].ds.doc.Path) == name {
					x, y = hit.x0+1, p.tabBar.y
				}
			}
		})
		return x, y
	}
	names := func() string {
		var s []string
		h.do(func(a *App) {
			for _, t := range a.activePane.tabs {
				s = append(s, filepath.Base(t.ds.doc.Path))
			}
		})
		return strings.Join(s, " ")
	}
	h.rightClick(tabPos("b.go"))
	labels, _, _ := h.menu()
	for _, want := range []string{"Close", "Close Other Tabs", "Close Tabs to the Left", "Close Tabs to the Right",
		"Close All Tabs", "Split Right", "Split Down", "Copy Path", "Reveal in Explorer", "Rename File…", "Reload from Disk"} {
		if !contains(labels, want) {
			t.Errorf("tab menu lacks %q", want)
		}
	}
	h.chooseMenu("Close Tabs to the Right")
	if got := names(); got != "a.go b.go" {
		t.Fatalf("after Close Tabs to the Right: %s", got)
	}
	h.rightClick(tabPos("b.go"))
	h.chooseMenu("Close Tabs to the Left")
	if got := names(); got != "b.go" {
		t.Fatalf("after Close Tabs to the Left: %s", got)
	}
	h.rightClick(tabPos("b.go"))
	h.do(func(a *App) {
		for _, it := range a.dialog.(*contextMenu).items {
			if (it.label == "Close Other Tabs" || strings.HasPrefix(it.label, "Close Tabs to")) && !it.disabled {
				t.Errorf("%s enabled with a single tab", it.label)
			}
		}
	})
	h.chooseMenu("Split Down")
	h.do(func(a *App) {
		if len(a.allPanes()) != 2 {
			t.Error("Split Down from the tab menu did not split")
		}
	})

	// Rename the file of the tab.
	h.rightClick(tabPos("b.go"))
	h.chooseMenu("Rename File…")
	h.wantScreen("New name for b.go")
	h.press("ctrl+a")
	h.typeText("bee.go")
	h.press("enter")
	if !fileExists(filepath.Join(root, "bee.go")) {
		t.Fatal("rename from the tab menu failed")
	}
	h.do(func(a *App) {
		if filepath.Base(a.activeTab().ds.doc.Path) != "bee.go" {
			t.Error("tab not retargeted after rename")
		}
	})
}

func TestEditorContextMenu(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "main.go")
	writeFile(t, p, "package main\n\nfunc main() {}\n")
	h := newHarness(t, root, FileArg{Path: p})
	at := func(line, col int) (x, y int) {
		h.do(func(a *App) {
			a.draw()
			x, y, _ = a.caretScreenPos(a.activePane, a.activeView(), editorPos(line, col))
		})
		return
	}
	// Right click moves the caret when there is no selection there.
	h.rightClick(at(2, 5))
	h.do(func(a *App) {
		if got := a.activeView().Primary().Pos; got != editorPos(2, 5) {
			t.Errorf("caret at %+v after right click", got)
		}
	})
	labels, keys, _ := h.menu()
	for _, want := range []string{"Cut", "Copy", "Paste", "Select All", "Toggle Line Comment", "Find in File…",
		"Find in Project…", "Go to Line…", "Split Right", "Split Down", "Copy Path", "Rename File…"} {
		if !contains(labels, want) {
			t.Errorf("editor menu lacks %q", want)
		}
	}
	if keys[indexOf(labels, "Copy")] != "Ctrl+C" {
		t.Errorf("Copy shows %q", keys[indexOf(labels, "Copy")])
	}
	h.press("esc")

	// Inside a selection the selection is kept and Copy copies it.
	h.do(func(a *App) { a.activeView().SelectWordAt(editorPos(0, 2)) })
	h.rightClick(at(0, 3))
	h.chooseMenu("Copy")
	if got := h.clipboard(); got != "package" {
		t.Errorf("Copy from the menu copied %q", got)
	}

	h.rightClick(at(2, 0))
	h.chooseMenu("Toggle Line Comment")
	if !strings.Contains(h.docText(), "// func main") {
		t.Errorf("comment from the menu: %q", h.docText())
	}

	h.rightClick(at(0, 0))
	h.chooseMenu("Split Right")
	h.do(func(a *App) {
		if len(a.allPanes()) != 2 {
			t.Error("Split Right from the editor menu did not split")
		}
	})
}

func TestContextMenuKeyboardAndDrag(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "main.go")
	writeFile(t, p, "package main\n")
	h := newHarness(t, root, FileArg{Path: p})

	// Shift+F10 opens it with the first item selected; letters pick items.
	h.press("shift+f10")
	if _, _, open := h.menu(); !open {
		t.Fatal("Shift+F10 opened no menu")
	}
	h.do(func(a *App) {
		if m := a.dialog.(*contextMenu); m.items[m.sel].label != "Cut" {
			t.Errorf("first selection %q", m.items[m.sel].label)
		}
	})
	h.press("esc")
	if _, _, open := h.menu(); open {
		t.Fatal("Esc did not close the menu")
	}
	h.press("ctrl+k c")
	h.typeText("g") // Go to Line… is the only item starting with G
	h.wantScreen("Go to Line")
	h.press("esc")

	// Press the right button, drag onto an item, release: runs it.
	var x, y int
	h.do(func(a *App) {
		a.draw()
		x, y, _ = a.caretScreenPos(a.activePane, a.activeView(), editorPos(0, 0))
	})
	h.mouseAt(x, y, tcell.Button2)
	h.mouseAt(x, y, tcell.ButtonNone) // release in place: the menu stays
	if _, _, open := h.menu(); !open {
		t.Fatal("menu closed on releasing the opening click")
	}
	ix, iy := h.menuItemPos("Select All")
	h.press("esc")
	h.mouseAt(x, y, tcell.Button2)
	h.mouseAt(ix, iy, tcell.Button2)
	h.mouseAt(ix, iy, tcell.ButtonNone)
	h.do(func(a *App) {
		if a.dialog != nil {
			t.Error("drag-release did not run the item")
		}
		if got := a.activeView().SelectedText(); got != "package main\n" {
			t.Errorf("Select All via drag selected %q", got)
		}
	})

	// A left click outside closes it without acting; a right click
	// elsewhere moves the menu there.
	h.rightClick(x, y)
	var box rect
	h.do(func(a *App) { box = a.dialog.(*contextMenu).box })
	h.leftClick(box.x+2, box.y+box.h+2)
	h.do(func(a *App) {
		if a.dialog != nil {
			t.Errorf("click outside left %T open", a.dialog)
		}
	})
	h.rightClick(x, y)
	h.rightClick(2, 3) // in the explorer
	labels, _, open := h.menu()
	if !open || !contains(labels, "New Folder…") {
		t.Errorf("right click elsewhere did not open the explorer menu: %q", labels)
	}
	h.press("esc")

	// Reveal in Finder / file manager starts the system tool.
	var started []string
	old := startProcess
	startProcess = func(name string, args ...string) error {
		started = append([]string{name}, args...)
		return nil
	}
	t.Cleanup(func() { startProcess = old })
	h.press("shift+f10")
	h.chooseMenu(revealInOSTitle())
	if len(started) == 0 || !strings.Contains(strings.Join(started, " "), root) {
		t.Errorf("reveal started %q", started)
	}
}
