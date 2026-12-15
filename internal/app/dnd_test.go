package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

// drag presses the left button at from, moves through to, and releases.
func (h *harness) drag(fromX, fromY, toX, toY int, mods tcell.ModMask) {
	h.s.InjectMouse(fromX, fromY, tcell.Button1, mods)
	h.sync()
	h.s.InjectMouse(fromX, fromY+1, tcell.Button1, mods)
	h.sync()
	h.s.InjectMouse(toX, toY, tcell.Button1, mods)
	h.sync()
	h.s.InjectMouse(toX, toY, tcell.ButtonNone, mods)
	h.sync()
}

func (h *harness) dialogText() string {
	var s string
	h.do(func(a *App) {
		if c, ok := a.dialog.(*confirmDialog); ok {
			s = c.msg
		}
	})
	return s
}

func TestExplorerDragMove(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package a\n")
	writeFile(t, filepath.Join(root, "sub", "keep.go"), "package sub\n")
	writeFile(t, filepath.Join(root, "zz", "inner", "x.go"), "package x\n")
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "a.go")})
	h.typeText("// edited ") // unsaved change must follow the file

	ax, ay := h.explorerRow("a.go")
	sx, sy := h.explorerRow("sub")
	// While dragging: hint in the status bar, label at the pointer.
	h.s.InjectMouse(ax, ay, tcell.Button1, 0)
	h.s.InjectMouse(sx, sy, tcell.Button1, 0)
	h.sync()
	h.wantScreen("Move a.go to sub/")
	h.do(func(a *App) {
		if !a.dnd.active || a.dnd.target != filepath.Join(root, "sub") {
			t.Errorf("drag state %+v", a.dnd)
		}
	})
	h.s.InjectMouse(sx, sy, tcell.ButtonNone, 0)
	h.sync()
	if got := h.dialogText(); got != `Move file "a.go" to sub/?` {
		t.Fatalf("confirm %q", got)
	}
	h.press("enter")
	moved := filepath.Join(root, "sub", "a.go")
	if !fileExists(moved) || fileExists(filepath.Join(root, "a.go")) {
		t.Fatal("file not moved")
	}
	h.do(func(a *App) {
		ds := a.activeTab().ds
		if ds.doc.Path != moved {
			t.Errorf("open document still at %s", ds.doc.Path)
		}
		if !ds.doc.Dirty() || !strings.HasPrefix(ds.doc.Text(), "// edited ") {
			t.Error("unsaved edits lost")
		}
		if n := a.selectedNode(); n == nil || n.Path != moved {
			t.Error("moved file not selected")
		}
	})
	h.press("ctrl+s")
	if b, _ := os.ReadFile(moved); !strings.HasPrefix(string(b), "// edited ") {
		t.Errorf("saved to the wrong place: %q", b)
	}

	// Below the last row is the project root.
	ax, ay = h.explorerRow("a.go")
	var bottom int
	h.do(func(a *App) { bottom = a.geo.sidebar.y + a.geo.sidebar.h - 3 })
	h.drag(ax, ay, 3, bottom, 0)
	h.press("enter")
	if !fileExists(filepath.Join(root, "a.go")) {
		t.Fatal("move to the project root failed")
	}

	// Cancel keeps everything.
	ax, ay = h.explorerRow("a.go")
	sx, sy = h.explorerRow("sub")
	h.drag(ax, ay, sx, sy, 0)
	h.press("esc")
	if !fileExists(filepath.Join(root, "a.go")) {
		t.Fatal("cancelled move still moved")
	}

	// A folder cannot go into its own child; dropping it on its own parent
	// does nothing.
	h.do(func(a *App) { a.tree.Expand(a.tree.Reveal(filepath.Join(root, "zz", "inner"))) })
	zx, zy := h.explorerRow("zz")
	ix, iy := h.explorerRow("inner")
	h.drag(zx, zy, ix, iy, 0)
	h.do(func(a *App) {
		if a.dialog != nil {
			t.Error("offered to move a folder into itself")
		}
	})
	h.wantScreen("Cannot drop here: cannot move a folder into itself")
}

func TestExplorerDragCopyAndOpen(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package a\n")
	writeFile(t, filepath.Join(root, "b.go"), "package b\n")
	writeFile(t, filepath.Join(root, "sub", "s.go"), "package s\n")
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "b.go")})

	// Alt while dragging copies, without asking.
	ax, ay := h.explorerRow("a.go")
	sx, sy := h.explorerRow("sub")
	h.drag(ax, ay, sx, sy, tcell.ModAlt)
	if !fileExists(filepath.Join(root, "sub", "a.go")) || !fileExists(filepath.Join(root, "a.go")) {
		t.Fatal("Alt-drag did not copy")
	}
	ax, ay = h.explorerRow("a.go")
	bx, by := h.explorerRow("b.go")
	h.drag(ax, ay, bx, by, tcell.ModAlt) // same folder: Finder-style name
	if !fileExists(filepath.Join(root, "a copy.go")) {
		t.Fatal("copy into the same folder")
	}

	// Dropping a file on an editor pane opens it there.
	h.press("ctrl+k \\")
	var px, py int
	h.do(func(a *App) {
		a.draw()
		p := a.allPanes()[0]
		px, py = p.text.x+3, p.text.y+2
	})
	ax, ay = h.explorerRow("a.go")
	h.drag(ax, ay, px, py, 0)
	h.do(func(a *App) {
		p := a.allPanes()[0]
		if a.activePane != p || filepath.Base(p.current().ds.doc.Path) != "a.go" {
			t.Error("drop on the left pane did not open the file there")
		}
		if filepath.Base(a.allPanes()[1].current().ds.doc.Path) != "b.go" {
			t.Error("right pane changed")
		}
		if a.focus != focusEditor {
			t.Error("focus not moved to the editor")
		}
	})

	// A plain click still opens files and toggles folders.
	h.do(func(a *App) { a.tree.Collapse(a.tree.Reveal(filepath.Join(root, "sub"))) })
	sx, sy = h.explorerRow("sub")
	h.leftClick(sx, sy)
	h.do(func(a *App) {
		if n := a.tree.Reveal(filepath.Join(root, "sub")); n == nil || !n.Expanded {
			t.Error("click did not expand the folder")
		}
	})
	bx, by = h.explorerRow("b.go")
	h.leftClick(bx, by)
	h.do(func(a *App) {
		if filepath.Base(a.activeTab().ds.doc.Path) != "b.go" {
			t.Error("click did not open the file")
		}
	})
}

func TestDropFilesFromOutside(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "sub", "s.go"), "package s\n")
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "My File.txt"), "hello\n")
	writeFile(t, filepath.Join(outside, "dir", "d.txt"), "d\n")
	h := newHarness(t, root)
	h.do(func(a *App) {
		a.explorer.visible = true
		a.focus = focusExplorer
		a.selectNode(a.tree.Reveal(filepath.Join(root, "sub")))
	})
	// What Terminal.app / iTerm2 paste when two items are dropped.
	esc := strings.ReplaceAll(filepath.Join(outside, "My File.txt"), " ", `\ `)
	h.do(func(a *App) { a.handlePaste(esc + " " + filepath.Join(outside, "dir") + " ") })
	if got := h.dialogText(); got != "Copy My File.txt, dir into sub/?" {
		t.Fatalf("confirm %q", got)
	}
	h.press("enter")
	if !fileExists(filepath.Join(root, "sub", "My File.txt")) || !fileExists(filepath.Join(root, "sub", "dir", "d.txt")) {
		t.Fatal("dropped files not copied")
	}
	if !fileExists(filepath.Join(outside, "My File.txt")) {
		t.Fatal("source removed")
	}
	h.wantScreen("Copied 2 items to sub/")

	// Ordinary text pasted in the explorer is not taken for files.
	h.do(func(a *App) {
		a.focus = focusExplorer
		a.handlePaste("hello world")
		if a.dialog != nil {
			t.Error("plain text opened a dialog")
		}
	})
}

func TestDroppedPaths(t *testing.T) {
	d := t.TempDir()
	a := filepath.Join(d, "a.go")
	sp := filepath.Join(d, "with space's.txt")
	writeFile(t, a, "")
	writeFile(t, sp, "")
	quoteSingle := "'" + strings.ReplaceAll(sp, "'", `'\''`) + "'"
	cases := []struct {
		in   string
		want []string
	}{
		{a, []string{a}},
		{a + " ", []string{a}},
		{a + "\n" + sp + "\n", []string{a, sp}},
		{`"` + sp + `"`, []string{sp}},
		{"file://" + filepath.ToSlash(strings.ReplaceAll(sp, " ", "%20")), []string{sp}},
		{"hello world", nil},
		{"a.go", nil},
		{filepath.Join(d, "missing.go"), nil},
		{a + " " + filepath.Join(d, "missing.go"), nil},
		{"", nil},
	}
	if runtime.GOOS != "windows" {
		cases = append(cases,
			struct {
				in   string
				want []string
			}{strings.NewReplacer(" ", `\ `, "'", `\'`).Replace(sp) + " " + a, []string{sp, a}},
			struct {
				in   string
				want []string
			}{quoteSingle + " " + a, []string{sp, a}},
		)
	}
	for _, c := range cases {
		got := droppedPaths(c.in)
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%q: %q, want %q", c.in, got, c.want)
		}
	}
}
