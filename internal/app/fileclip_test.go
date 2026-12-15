package app

import (
	"path/filepath"
	"strings"
	"testing"
)

// selectInExplorer focuses the explorer with path selected.
func (h *harness) selectInExplorer(path string) {
	h.t.Helper()
	h.do(func(a *App) {
		a.explorer.visible = true
		a.focus = focusExplorer
		n := a.tree.Reveal(path)
		if n == nil {
			h.t.Errorf("%s not in the tree", path)
			return
		}
		a.selectNode(n)
	})
}

func TestExplorerCopyPaste(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package a\n")
	writeFile(t, filepath.Join(root, "sub", "s.go"), "package s\n")
	h := newHarness(t, root)

	h.selectInExplorer(filepath.Join(root, "a.go"))
	h.press("ctrl+c")
	h.wantScreen("Copied a.go")
	if got := h.clipboard(); got != filepath.Join(root, "a.go") {
		t.Errorf("text clipboard %q, want the path (not an editor line)", got)
	}
	h.selectInExplorer(filepath.Join(root, "sub"))
	h.press("ctrl+v")
	if !fileExists(filepath.Join(root, "sub", "a.go")) || !fileExists(filepath.Join(root, "a.go")) {
		t.Fatal("copy-paste did not copy")
	}
	// Copy stays on the clipboard: paste again, into the folder of a
	// selected file, gets a fresh name.
	h.selectInExplorer(filepath.Join(root, "sub", "s.go"))
	h.press("ctrl+v")
	if !fileExists(filepath.Join(root, "sub", "a copy.go")) {
		t.Fatal("second paste")
	}
	h.do(func(a *App) {
		if n := a.selectedNode(); n == nil || n.Name != "a copy.go" {
			t.Error("pasted file not selected")
		}
	})

	// The copied file is deleted before pasting.
	h.selectInExplorer(filepath.Join(root, "sub", "a copy.go"))
	h.press("ctrl+c")
	h.press("d")
	h.typeText("d")
	h.selectInExplorer(root + string(filepath.Separator) + "a.go")
	h.press("ctrl+v")
	h.wantScreen("no longer exists")
}

func TestExplorerCutPaste(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "b.go"), "package b\n")
	writeFile(t, filepath.Join(root, "c.go"), "package c\n")
	writeFile(t, filepath.Join(root, "sub", "s.go"), "package s\n")
	writeFile(t, filepath.Join(root, "dir", "inner", "i.go"), "package i\n")
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "b.go")})
	h.typeText("// mine ")

	h.selectInExplorer(filepath.Join(root, "b.go"))
	h.press("ctrl+x")
	h.wantScreen("Cut b.go")
	// The cut item is drawn dimmed until pasted.
	h.do(func(a *App) {
		a.draw()
		row := func(name string) int {
			for i, n := range a.explorerRows() {
				if n.Name == name {
					return a.explorer.listTop + i - a.explorer.scroll
				}
			}
			return -1
		}
		x := a.geo.sidebar.x + 4
		_, _, cut, _ := a.screen.GetContent(x, row("b.go"))
		_, _, plain, _ := a.screen.GetContent(x, row("c.go"))
		if cfg, _, _ := cut.Decompose(); func() bool { pfg, _, _ := plain.Decompose(); return cfg == pfg }() {
			t.Error("cut item not dimmed")
		}
	})
	// Pasting into the same folder does nothing.
	h.selectInExplorer(filepath.Join(root, "c.go"))
	h.press("ctrl+v")
	h.wantScreen("b.go is already in /")

	h.selectInExplorer(filepath.Join(root, "sub"))
	h.press("ctrl+v")
	moved := filepath.Join(root, "sub", "b.go")
	if !fileExists(moved) || fileExists(filepath.Join(root, "b.go")) {
		t.Fatal("cut-paste did not move")
	}
	h.do(func(a *App) {
		ds := a.activeTab().ds
		if ds.doc.Path != moved || !strings.HasPrefix(ds.doc.Text(), "// mine ") {
			t.Errorf("open document not moved with its edits: %s", ds.doc.Path)
		}
		if len(a.fileClip.paths) != 0 {
			t.Error("clipboard not emptied after moving")
		}
	})
	h.press("ctrl+v")
	h.wantScreen("Nothing to paste")

	// A refused move stays on the clipboard to retry elsewhere.
	h.selectInExplorer(filepath.Join(root, "dir"))
	h.press("ctrl+x")
	h.selectInExplorer(filepath.Join(root, "dir", "inner"))
	h.press("ctrl+v")
	h.wantScreen("cannot move a folder into itself")
	// Renaming the cut folder is followed.
	h.selectInExplorer(filepath.Join(root, "dir"))
	h.press("r")
	h.press("ctrl+a")
	h.typeText("dir2")
	h.press("enter")
	h.selectInExplorer(filepath.Join(root, "sub"))
	h.press("ctrl+v")
	if !fileExists(filepath.Join(root, "sub", "dir2", "inner", "i.go")) {
		t.Fatal("pasting the renamed cut folder failed")
	}

	// A terminal paste (Cmd+V) of the cut path moves too, without asking.
	h.selectInExplorer(filepath.Join(root, "c.go"))
	h.press("ctrl+x")
	h.selectInExplorer(filepath.Join(root, "sub"))
	h.do(func(a *App) { a.handlePaste(filepath.Join(root, "c.go")) })
	h.do(func(a *App) {
		if a.dialog != nil {
			t.Errorf("terminal paste of the cut file opened %T", a.dialog)
		}
	})
	if !fileExists(filepath.Join(root, "sub", "c.go")) {
		t.Fatal("terminal paste after cut did not move")
	}
}

func TestExplorerClipboardMenu(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package a\n")
	writeFile(t, filepath.Join(root, "sub", "s.go"), "package s\n")
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "o.txt"), "o\n")
	h := newHarness(t, root)

	item := func(label string) (menuItem, bool) {
		var it menuItem
		var ok bool
		h.do(func(a *App) {
			for _, i := range a.dialog.(*contextMenu).items {
				if i.label == label {
					it, ok = i, true
				}
			}
		})
		return it, ok
	}
	h.rightClick(h.explorerRow("a.go"))
	if it, ok := item("Paste"); !ok || !it.disabled {
		t.Error("Paste should be shown disabled with an empty clipboard")
	}
	h.chooseMenu("Cut")
	h.rightClick(h.explorerRow("sub"))
	if it, ok := item("Paste a.go"); !ok || it.disabled {
		t.Fatal("no enabled Paste a.go item")
	}
	h.chooseMenu("Paste a.go")
	if !fileExists(filepath.Join(root, "sub", "a.go")) {
		t.Fatal("menu cut/paste did not move")
	}

	// Nothing cut or copied: Ctrl+V takes file paths from the text clipboard.
	h.do(func(a *App) { a.clip.Copy(filepath.Join(outside, "o.txt"), false) })
	h.selectInExplorer(filepath.Join(root, "sub"))
	h.press("ctrl+v")
	if got := h.dialogText(); got != "Copy o.txt into sub/?" {
		t.Fatalf("fallback confirm %q", got)
	}
	h.press("enter")
	if !fileExists(filepath.Join(root, "sub", "o.txt")) {
		t.Fatal("paste of a copied path failed")
	}

	// Editor copy/paste is unchanged when the editor has focus.
	h.do(func(a *App) {
		if err := a.openFile(filepath.Join(root, "sub", "s.go"), 0, 0); err != nil {
			t.Error(err)
		}
		a.focus = focusEditor
	})
	h.press("ctrl+c")
	if got := h.clipboard(); !strings.Contains(got, "package s") {
		t.Errorf("Ctrl+C in the editor copied %q, want the current line", got)
	}
}
