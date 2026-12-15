package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return string(b)
}

func TestUndoDelete(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package a\n")
	writeFile(t, filepath.Join(root, "dir", "x", "y.go"), "package y\n")
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "a.go")})

	h.selectInExplorer(filepath.Join(root, "a.go"))
	h.press("delete")
	if got := h.dialogText(); !strings.Contains(got, "You can undo this (Ctrl+Z)") {
		t.Errorf("confirm %q", got)
	}
	h.typeText("d")
	h.wantScreen("Deleted a.go · Ctrl+Z to undo")
	if fileExists(filepath.Join(root, "a.go")) {
		t.Fatal("not deleted")
	}
	h.press("ctrl+z")
	h.wantScreen("Undid: Delete a.go")
	if readFile(t, filepath.Join(root, "a.go")) != "package a\n" {
		t.Fatal("undo did not restore the content")
	}
	h.do(func(a *App) {
		if a.activeTab().ds.doc.Dirty() {
			t.Error("restored file's buffer still marked modified")
		}
		if n := a.selectedNode(); n == nil || n.Name != "a.go" {
			t.Error("restored file not selected")
		}
	})
	h.press("ctrl+shift+z")
	if fileExists(filepath.Join(root, "a.go")) {
		t.Fatal("redo did not delete again")
	}
	h.press("ctrl+z")

	// A folder with contents, plus a file, in one go.
	h.selectInExplorer(filepath.Join(root, "dir"))
	h.press("shift+down")
	h.press("delete")
	h.typeText("d")
	if fileExists(filepath.Join(root, "dir")) || fileExists(filepath.Join(root, "a.go")) {
		t.Fatal("multi delete")
	}
	h.press("ctrl+z")
	if readFile(t, filepath.Join(root, "dir", "x", "y.go")) != "package y\n" || !fileExists(filepath.Join(root, "a.go")) {
		t.Fatal("undo of a multi delete")
	}
	if got := h.selected(); got != "a.go dir" {
		t.Errorf("restored items selected: %q", got)
	}
}

func TestUndoRenameMoveCopyCreate(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package a\n")
	writeFile(t, filepath.Join(root, "sub", "s.go"), "package s\n")
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "a.go")})
	docPath := func() string {
		var p string
		h.do(func(a *App) { p = a.activeTab().ds.doc.Path })
		return p
	}

	// Rename.
	h.selectInExplorer(filepath.Join(root, "a.go"))
	h.press("r")
	h.press("ctrl+a")
	h.typeText("b.go")
	h.press("enter")
	h.press("ctrl+z")
	if !fileExists(filepath.Join(root, "a.go")) || fileExists(filepath.Join(root, "b.go")) {
		t.Fatal("undo rename")
	}
	if docPath() != filepath.Join(root, "a.go") {
		t.Errorf("open document not renamed back: %s", docPath())
	}

	// Move (cut and paste), undo, redo.
	h.selectInExplorer(filepath.Join(root, "a.go"))
	h.press("ctrl+x")
	h.selectInExplorer(filepath.Join(root, "sub"))
	h.press("ctrl+v")
	h.press("ctrl+z")
	if !fileExists(filepath.Join(root, "a.go")) || docPath() != filepath.Join(root, "a.go") {
		t.Fatal("undo move")
	}
	h.press("ctrl+shift+z")
	if !fileExists(filepath.Join(root, "sub", "a.go")) || docPath() != filepath.Join(root, "sub", "a.go") {
		t.Fatal("redo move")
	}
	h.press("ctrl+z")

	// Copy.
	h.selectInExplorer(filepath.Join(root, "a.go"))
	h.press("ctrl+c")
	h.press("ctrl+v")
	if !fileExists(filepath.Join(root, "a copy.go")) {
		t.Fatal("copy")
	}
	h.press("ctrl+z")
	if fileExists(filepath.Join(root, "a copy.go")) || !fileExists(filepath.Join(root, "a.go")) {
		t.Fatal("undo copy")
	}
	h.press("ctrl+shift+z")
	if !fileExists(filepath.Join(root, "a copy.go")) {
		t.Fatal("redo copy")
	}

	// Create with new sub-folders: undo removes the outermost new folder;
	// redo brings it back with what was typed into the file meanwhile.
	h.selectInExplorer(filepath.Join(root, "sub"))
	h.press("n")
	h.typeText("deep/er/new.go")
	h.press("enter")
	created := filepath.Join(root, "sub", "deep", "er", "new.go")
	h.typeText("package er")
	h.press("ctrl+s")
	h.do(func(a *App) { a.focus = focusExplorer })
	h.press("ctrl+z")
	if fileExists(filepath.Join(root, "sub", "deep")) {
		t.Fatal("undo create left the new folders")
	}
	h.do(func(a *App) {
		if !a.activeTab().ds.doc.Dirty() {
			t.Error("buffer of the removed file should be kept as modified")
		}
	})
	h.press("ctrl+shift+z")
	if readFile(t, created) != "package er" {
		t.Fatalf("redo create: %q", readFile(t, created))
	}
}

func TestUndoConflictsAndStacks(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package a\n")
	writeFile(t, filepath.Join(root, "b.go"), "package b\n")
	h := newHarness(t, root)
	h.do(func(a *App) { a.focus = focusExplorer })
	h.press("ctrl+z")
	h.wantScreen("No file operation to undo")

	h.selectInExplorer(filepath.Join(root, "a.go"))
	h.press("delete")
	h.typeText("d")
	// Something else takes the name; undo must refuse and change nothing.
	writeFile(t, filepath.Join(root, "a.go"), "new content\n")
	h.do(func(a *App) { a.focus = focusExplorer })
	h.press("ctrl+z")
	h.wantScreen("a.go exists again")
	if readFile(t, filepath.Join(root, "a.go")) != "new content\n" {
		t.Fatal("undo overwrote a file")
	}
	// Resolve and retry: the operation is still there.
	os.Remove(filepath.Join(root, "a.go"))
	h.press("ctrl+z")
	if readFile(t, filepath.Join(root, "a.go")) != "package a\n" {
		t.Fatal("retry after resolving the conflict")
	}

	// A new operation clears redo.
	h.selectInExplorer(filepath.Join(root, "b.go"))
	h.press("delete")
	h.typeText("d")
	h.press("ctrl+z")
	h.selectInExplorer(filepath.Join(root, "a.go"))
	h.press("ctrl+c")
	h.press("ctrl+v")
	h.press("ctrl+shift+z")
	h.wantScreen("No file operation to redo")

	// Ctrl+Z in the editor still undoes text; the palette command works
	// from anywhere.
	h.do(func(a *App) {
		if err := a.openFile(filepath.Join(root, "b.go"), 0, 0); err != nil {
			t.Error(err)
		}
		a.focus = focusEditor
	})
	h.typeText("x")
	h.press("ctrl+z")
	if h.docText() != "package b\n" {
		t.Errorf("editor undo: %q", h.docText())
	}
	if !fileExists(filepath.Join(root, "a copy.go")) {
		t.Fatal("editor Ctrl+Z undid a file operation")
	}
	h.do(func(a *App) { a.runCommand("explorer.undo") })
	if fileExists(filepath.Join(root, "a copy.go")) {
		t.Fatal("palette undo")
	}
}

func TestTrashPurge(t *testing.T) {
	root := t.TempDir()
	h := newHarness(t, root)
	var trash string
	h.do(func(a *App) { trash = a.trashDir() })
	old := filepath.Join(trash, "1-1")
	fresh := filepath.Join(trash, "2-2")
	writeFile(t, filepath.Join(old, "x.go"), "x")
	writeFile(t, filepath.Join(fresh, "y.go"), "y")
	ago := time.Now().Add(-8 * 24 * time.Hour)
	os.Chtimes(old, ago, ago)
	h.do(func(a *App) { a.purgeTrash() })
	deadline := time.Now().Add(2 * time.Second)
	for fileExists(old) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if fileExists(old) || !fileExists(fresh) {
		t.Fatalf("purge: old kept %v, fresh kept %v", fileExists(old), fileExists(fresh))
	}
}

func TestCopyDescribesTheSource(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package a\n")
	writeFile(t, filepath.Join(root, "sub", "keep.txt"), "")
	h := newHarness(t, root)
	h.selectInExplorer(filepath.Join(root, "a.go"))
	h.press("ctrl+c")
	h.press("ctrl+v")
	h.wantScreen("Copied a.go as a copy.go")
	h.press("ctrl+z")
	h.wantScreen("Undid: Copy a.go as a copy.go")
	h.selectInExplorer(filepath.Join(root, "sub"))
	h.press("ctrl+v")
	h.wantScreen("Copied a.go to sub/")
}
