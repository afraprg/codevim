package app

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

// selected lists the selected explorer items by name, sorted.
func (h *harness) selected() string {
	var names []string
	h.do(func(a *App) {
		for _, n := range a.selectedNodes() {
			names = append(names, n.Name)
		}
	})
	sort.Strings(names)
	return strings.Join(names, " ")
}

func (h *harness) clickMods(x, y int, mods tcell.ModMask) {
	h.s.InjectMouse(x, y, tcell.Button1, mods)
	h.sync()
	h.s.InjectMouse(x, y, tcell.ButtonNone, mods)
	h.sync()
}

func multiProject(t *testing.T) string {
	root := t.TempDir()
	for _, n := range []string{"a.go", "b.go", "c.go", "d.go"} {
		writeFile(t, filepath.Join(root, n), "package x\n")
	}
	writeFile(t, filepath.Join(root, "sub", "s.go"), "package s\n")
	return root
}

func TestExplorerMultiSelectKeys(t *testing.T) {
	root := multiProject(t)
	h := newHarness(t, root)
	h.selectInExplorer(filepath.Join(root, "a.go"))
	h.press("shift+down")
	h.press("shift+down")
	if got := h.selected(); got != "a.go b.go c.go" {
		t.Fatalf("Shift+Down twice: %q", got)
	}
	h.wantScreen("3 items selected")
	h.press("shift+up")
	if got := h.selected(); got != "a.go b.go" {
		t.Fatalf("Shift+Up shrinks from the anchor: %q", got)
	}
	// All selected rows are drawn highlighted.
	h.do(func(a *App) {
		a.draw()
		count := 0
		for i, n := range a.explorerRows() {
			if a.rowSelected(i, n) {
				count++
			}
		}
		if count != 2 {
			t.Errorf("%d rows drawn selected", count)
		}
	})
	h.press("down") // plain movement drops the selection
	if got := h.selected(); got != "c.go" {
		t.Fatalf("after Down: %q", got)
	}
	// Insert toggles and moves on (Midnight Commander style).
	h.press("insert")
	h.press("insert")
	if got := h.selected(); got != "c.go d.go" {
		t.Fatalf("Insert twice: %q", got)
	}
	h.press("esc") // first Esc clears the selection, keeps focus
	h.do(func(a *App) {
		if a.multiActive() || a.focus != focusExplorer {
			t.Error("Esc did not just clear the selection")
		}
	})
	h.press("ctrl+a")
	if got := h.selected(); got != "a.go b.go c.go d.go sub" {
		t.Fatalf("Ctrl+A: %q", got)
	}
	h.press("r")
	h.wantScreen("Select a single item to rename")
}

func TestExplorerMultiSelectMouse(t *testing.T) {
	root := multiProject(t)
	h := newHarness(t, root)
	h.leftClick(h.explorerRow("a.go"))
	x, y := h.explorerRow("c.go")
	h.clickMods(x, y, tcell.ModShift)
	if got := h.selected(); got != "a.go b.go c.go" {
		t.Fatalf("Shift+click: %q", got)
	}
	x, y = h.explorerRow("b.go")
	h.clickMods(x, y, tcell.ModCtrl)
	if got := h.selected(); got != "a.go c.go" {
		t.Fatalf("Ctrl+click off: %q", got)
	}
	x, y = h.explorerRow("sub")
	h.clickMods(x, y, tcell.ModAlt)
	if got := h.selected(); got != "a.go c.go sub" {
		t.Fatalf("Alt+click on: %q", got)
	}
	// A plain click on a selected row (without dragging) selects only it.
	h.leftClick(h.explorerRow("c.go"))
	if got := h.selected(); got != "c.go" {
		t.Fatalf("plain click: %q", got)
	}
	// Collapsing a folder forgets selected items inside it.
	h.do(func(a *App) { a.tree.Expand(a.tree.Reveal(filepath.Join(root, "sub"))) })
	h.leftClick(h.explorerRow("c.go"))
	x, y = h.explorerRow("s.go")
	h.clickMods(x, y, tcell.ModCtrl)
	if got := h.selected(); got != "c.go s.go" {
		t.Fatalf("before collapsing: %q", got)
	}
	h.do(func(a *App) { a.tree.Collapse(a.tree.Reveal(filepath.Join(root, "sub"))) })
	if got := h.selected(); got != "c.go" {
		t.Fatalf("after collapsing: %q", got)
	}
}

func TestExplorerMultiOperations(t *testing.T) {
	root := multiProject(t)
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "a.go")})

	// Cut two files, paste into sub.
	h.selectInExplorer(filepath.Join(root, "a.go"))
	h.press("shift+down")
	h.press("ctrl+x")
	h.wantScreen("Cut 2 items")
	h.selectInExplorer(filepath.Join(root, "sub"))
	h.press("ctrl+v")
	for _, n := range []string{"a.go", "b.go"} {
		if !fileExists(filepath.Join(root, "sub", n)) || fileExists(filepath.Join(root, n)) {
			t.Fatalf("%s not moved", n)
		}
	}
	h.wantScreen("Moved 2 items to sub/")
	if got := h.selected(); got != "a.go b.go" {
		t.Errorf("moved items not selected: %q", got)
	}
	h.do(func(a *App) {
		if a.activeTab().ds.doc.Path != filepath.Join(root, "sub", "a.go") {
			t.Error("open file not retargeted")
		}
	})

	// Copy them back to the root.
	h.press("ctrl+c")
	h.selectInExplorer(filepath.Join(root, "c.go"))
	h.press("ctrl+v")
	if !fileExists(filepath.Join(root, "a.go")) || !fileExists(filepath.Join(root, "sub", "a.go")) {
		t.Fatal("multi copy failed")
	}

	// Enter opens every selected file; folders are skipped.
	h.selectInExplorer(filepath.Join(root, "c.go"))
	h.press("shift+down")
	h.press("enter")
	h.do(func(a *App) {
		var open []string
		for _, tb := range a.activePane.tabs {
			open = append(open, filepath.Base(tb.ds.doc.Path))
		}
		if !strings.Contains(strings.Join(open, " "), "c.go d.go") {
			t.Errorf("Enter opened %q", open)
		}
	})

	// Delete a folder and a file inside it: the folder covers the file.
	h.do(func(a *App) { a.tree.Expand(a.tree.Reveal(filepath.Join(root, "sub"))) })
	h.selectInExplorer(filepath.Join(root, "sub"))
	h.press("shift+down")
	h.do(func(a *App) {
		if len(a.selectedNodes()) != 2 || len(a.selectedTopNodes()) != 1 {
			t.Errorf("selection %d, top %d", len(a.selectedNodes()), len(a.selectedTopNodes()))
		}
	})
	h.press("esc")
	// Delete three files at once.
	h.selectInExplorer(filepath.Join(root, "a.go"))
	h.press("shift+down")
	h.press("shift+down")
	h.press("delete")
	if got := h.dialogText(); !strings.HasPrefix(got, "Delete 3 items (a.go, ") {
		t.Fatalf("delete confirm %q", got)
	}
	h.typeText("d")
	h.wantScreen("Deleted 3 items")
	if fileExists(filepath.Join(root, "a.go")) || fileExists(filepath.Join(root, "c.go")) {
		t.Fatal("multi delete failed")
	}
	h.do(func(a *App) {
		for _, ds := range a.docs {
			if filepath.Base(ds.doc.Path) == "c.go" && !ds.doc.Dirty() {
				t.Error("open buffer of a deleted file not kept as modified")
			}
		}
	})
}

func TestExplorerMultiDragAndMenu(t *testing.T) {
	root := multiProject(t)
	h := newHarness(t, root)
	h.selectInExplorer(filepath.Join(root, "a.go"))
	h.press("shift+down")

	// Drag the selection by one of its rows onto a folder.
	bx, by := h.explorerRow("b.go")
	sx, sy := h.explorerRow("sub")
	h.drag(bx, by, sx, sy, 0)
	if got := h.dialogText(); got != "Move 2 items (a.go, b.go) to sub/?" {
		t.Fatalf("move confirm %q", got)
	}
	h.press("enter")
	if !fileExists(filepath.Join(root, "sub", "a.go")) || !fileExists(filepath.Join(root, "sub", "b.go")) {
		t.Fatal("multi drag did not move both")
	}

	// Alt-drag the selection copies it.
	h.selectInExplorer(filepath.Join(root, "c.go"))
	h.press("shift+down")
	cx, cy := h.explorerRow("c.go")
	sx, sy = h.explorerRow("sub")
	h.drag(cx, cy, sx, sy, tcell.ModAlt)
	if !fileExists(filepath.Join(root, "sub", "c.go")) || !fileExists(filepath.Join(root, "sub", "d.go")) || !fileExists(filepath.Join(root, "c.go")) {
		t.Fatal("multi Alt-drag did not copy both")
	}

	// Right-click inside the selection: a menu for all of it.
	h.selectInExplorer(filepath.Join(root, "c.go"))
	h.press("shift+down")
	h.rightClick(h.explorerRow("d.go"))
	labels, _, _ := h.menu()
	for _, want := range []string{"Open Files", "Cut", "Copy", "Copy Paths", "Copy Relative Paths", "Delete 2 Items…", "Select All"} {
		if !contains(labels, want) {
			t.Errorf("multi menu lacks %q: %q", want, labels)
		}
	}
	h.chooseMenu("Copy Relative Paths")
	if got := h.clipboard(); got != "c.go\nd.go" {
		t.Errorf("relative paths %q", got)
	}
	// Right-click outside the selection replaces it.
	h.rightClick(h.explorerRow("sub"))
	labels, _, _ = h.menu()
	if !contains(labels, "New Folder…") || contains(labels, "Copy Paths") {
		t.Errorf("menu outside the selection: %q", labels)
	}
	h.press("esc")
	if got := h.selected(); got != "sub" {
		t.Errorf("selection after right-click elsewhere: %q", got)
	}

	// Dropping the selection on the editor opens its files.
	h.selectInExplorer(filepath.Join(root, "c.go"))
	h.press("shift+down")
	var px, py int
	h.do(func(a *App) { a.draw(); px, py = a.activePane.text.x+3, a.activePane.text.y+1 })
	cx, cy = h.explorerRow("c.go")
	h.drag(cx, cy, px, py, 0)
	h.do(func(a *App) {
		if len(a.activePane.tabs) != 2 {
			t.Errorf("drop on the editor opened %d tabs", len(a.activePane.tabs))
		}
	})
}

// A file created above the cursor (e.g. saving a new file) must not move
// the cursor, or the selection would be lost.
func TestExplorerSelectionSurvivesRefresh(t *testing.T) {
	root := multiProject(t)
	h := newHarness(t, root)
	h.selectInExplorer(filepath.Join(root, "c.go"))
	h.press("shift+down")
	writeFile(t, filepath.Join(root, "0.go"), "package x\n")
	h.do(func(a *App) { a.afterFileSystemChange(true) })
	if got := h.selected(); got != "c.go d.go" {
		t.Fatalf("selection after refresh: %q", got)
	}
}
