package app

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func (h *harness) waitStatus(sub string) {
	h.t.Helper()
	h.waitScreen(sub)
}

func TestRenameGo(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/shop\n\ngo 1.22\n")
	store := "package store\n\ntype Store struct{ Path string }\n\nfunc (s *Store) Close() error { return nil }\n"
	writeFile(t, filepath.Join(root, "store", "store.go"), store)
	writeFile(t, filepath.Join(root, "main.go"), `package main

import "example.com/shop/store"

func main() {
	s := &store.Store{}
	s.Close()
	x := 1
	{
		y := 2
		println(x, y)
	}
}
`)
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "main.go")})

	h.caretOn("Close", 0, 1)
	h.press("shift+f6")
	h.wantScreen("Rename Close to:")
	h.typeText("Shutdown")
	h.press("enter")
	h.waitStatus("Renamed Close to Shutdown: 2 occurrences in 2 files")
	if !strings.Contains(h.docText(), "s.Shutdown()") {
		t.Fatalf("main.go not renamed:\n%s", h.docText())
	}
	storePath := filepath.Join(root, "store", "store.go")
	if got := readFile(t, storePath); !strings.Contains(got, "func (s *Store) Shutdown() error") {
		t.Fatalf("store.go on disk:\n%s", got)
	}

	// Undo in the editor undoes it everywhere; redo redoes it.
	h.press("ctrl+z")
	h.waitStatus("Undid the rename of Close to Shutdown")
	if !strings.Contains(h.docText(), "s.Close()") || readFile(t, storePath) != store {
		t.Fatalf("undo left:\n%s\n%s", h.docText(), readFile(t, storePath))
	}
	h.press("ctrl+shift+z")
	h.waitStatus("Redid the rename")
	if !strings.Contains(readFile(t, storePath), "Shutdown()") || !strings.Contains(h.docText(), "s.Shutdown()") {
		t.Fatal("redo did not rename again")
	}

	// A rename that would change what a name means asks first.
	before := h.docText()
	h.caretOn("x := 1", 0, 0)
	h.press("shift+f6")
	h.typeText("y")
	h.press("enter")
	h.waitScreen("Rename Conflicts")
	h.wantScreen("would refer to another y")
	h.press("esc")
	if h.docText() != before {
		t.Fatal("cancelled rename changed the file")
	}

	// Names from outside the project can't be renamed.
	h.caretOn("println", 0, 0)
	h.press("shift+f6")
	h.typeText("say")
	h.press("enter")
	h.waitStatus("Cannot rename")
}

func TestRenameText(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "util.py"), "def helper(x):\n    return x\n")
	writeFile(t, filepath.Join(root, "app.py"), "from util import helper\n\nhelper(1)\nhelper(2)  # helper\nhelpers = 3\n")
	writeFile(t, filepath.Join(root, "notes.md"), "helper\n")
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "app.py")})

	h.caretOn("helper(1)", 0, 2)
	h.press("f2")
	h.typeText("assist")
	h.press("enter")
	h.waitScreen("Rename helper to assist")
	h.wantScreen("5 of 5 in 2 files")
	// Exclude the comment (the 4th match, by file then position).
	for i := 0; i < 3; i++ {
		h.press("down")
	}
	h.press("space")
	h.wantScreen("4 of 5")
	h.press("enter")
	h.waitStatus("Renamed helper to assist: 4 occurrences in 2 files")
	want := "from util import assist\n\nassist(1)\nassist(2)  # helper\nhelpers = 3\n"
	if got := h.docText(); got != want {
		t.Fatalf("app.py:\n%s", got)
	}
	if got := readFile(t, filepath.Join(root, "util.py")); !strings.HasPrefix(got, "def assist(x):") {
		t.Fatalf("util.py:\n%s", got)
	}
	if got := readFile(t, filepath.Join(root, "notes.md")); got != "helper\n" {
		t.Fatal("another language's file was renamed")
	}

	// Without a name at the caret, Shift+F6 renames the file.
	h.caretOn("= 3", 0, 1)
	h.press("shift+f6")
	h.do(func(a *App) {
		if p, ok := a.dialog.(*promptDialog); !ok || p.label != "New name for app.py:" {
			t.Fatalf("Shift+F6 off a name opened %#v", a.dialog)
		}
	})
}
