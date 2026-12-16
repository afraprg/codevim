package app

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"codevim/internal/editor"
)

// caretOn puts the caret on the n-th (0-based) occurrence of word in the
// active document, offset bytes into it.
func (h *harness) caretOn(word string, n, offset int) {
	h.t.Helper()
	h.do(func(a *App) {
		v := a.activeView()
		for i := 0; i < v.Doc.LineCount(); i++ {
			line := v.Doc.Line(i)
			for c := 0; ; {
				j := strings.Index(line[c:], word)
				if j < 0 {
					break
				}
				if n == 0 {
					v.SetCursor(editor.Pos{Line: i, Col: c + j + offset})
					return
				}
				n--
				c += j + len(word)
			}
		}
		h.t.Fatalf("%q not found", word)
	})
}

// where returns the active file (relative to root) and the caret.
func (h *harness) where() (string, editor.Pos) {
	var rel string
	var pos editor.Pos
	h.do(func(a *App) {
		if t := a.activeTab(); t != nil {
			rel, _ = filepath.Rel(a.root, t.ds.doc.Path)
			pos = t.view.Primary().Pos
		}
	})
	return filepath.ToSlash(rel), pos
}

// waitWhere waits until the caret is in file at line (0-based).
func (h *harness) waitWhere(file string, line int) editor.Pos {
	h.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		f, p := h.where()
		if f == file && p.Line == line {
			return p
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("caret is in %s at %d:%d, want %s line %d\n%s", f, p.Line, p.Col, file, line, h.screenText())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (h *harness) waitScreen(sub string) {
	h.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !strings.Contains(h.screenText(), sub) {
		if time.Now().After(deadline) {
			h.t.Fatalf("screen lacks %q\n%s", sub, h.screenText())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestNavigateGo(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/shop\n\ngo 1.22\n")
	writeFile(t, filepath.Join(root, "store", "store.go"), `package store

// Store keeps orders.
type Store struct {
	Path string
}

// Open opens a store.
func Open(path string) *Store { return &Store{Path: path} }

// Close releases the store.
func (s *Store) Close() error { return nil }
`)
	writeFile(t, filepath.Join(root, "main.go"), `package main

import "example.com/shop/store"

func main() {
	s := store.Open("x")
	println(s.Path)
	s.Close()
	println(len(s.Path))
}
`)
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "main.go")})

	// Ctrl+B on a method call opens its declaration in another package.
	h.caretOn("Close", 0, 2)
	h.press("ctrl+b")
	if p := h.waitWhere("store/store.go", 11); p.Col != len("func (s *Store) ") {
		t.Fatalf("caret at column %d, want it on the name", p.Col)
	}

	// Back and forward.
	h.press("ctrl+alt+left")
	if f, p := h.where(); f != "main.go" || p.Line != 7 || p.Col != 5 {
		t.Fatalf("back went to %s %v", f, p)
	}
	h.press("ctrl+alt+right")
	h.waitWhere("store/store.go", 11)

	// On the declaration, Ctrl+B lists the usages, even a single one, and
	// the user picks where to go.
	h.press("ctrl+b")
	h.waitScreen("Usages of Close")
	h.wantScreen("1 usage in 1 file")
	if f, _ := h.where(); f != "store/store.go" {
		t.Fatalf("Ctrl+B on the declaration jumped to %s instead of listing the usage", f)
	}
	h.press("enter")
	h.waitWhere("main.go", 7)

	// A local variable.
	h.caretOn("s.Path", 1, 0)
	h.press("ctrl+b")
	if p := h.waitWhere("main.go", 5); p.Col != 1 {
		t.Fatalf("local declared at column %d", p.Col)
	}

	// Find Usages of a field, across packages.
	h.caretOn("Path", 0, 1)
	h.press("alt+f7")
	h.waitScreen("Usages of Path")
	if strings.Contains(h.screenText(), "text matches") {
		t.Fatalf("usages came from a text search, not the type checker")
	}
	h.wantScreen("3 usages in 2 files")
	h.wantScreen("store/store.go:9")
	h.wantScreen("main.go:9")
	h.wantScreen("declaration")
	h.typeText("len")
	h.wantScreen("1 of 4 shown")
	h.press("enter")
	h.waitWhere("main.go", 8)

	// A predeclared name has no source in the project, but its doc does.
	h.caretOn("println", 0, 0)
	h.press("ctrl+b")
	h.waitScreen("builtin.go")
}

func TestNavigateText(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "util.py"), "import os\n\n\ndef helper(x):\n    return os.path.join(x, 'a')\n")
	writeFile(t, filepath.Join(root, "app.py"), "from util import helper\n\nprint(helper('b'))\nhelpers = 1\n")
	writeFile(t, filepath.Join(root, "notes.txt"), "helper is mentioned here\n")
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "app.py")})

	h.caretOn("helper(", 0, 0)
	h.press("f12")
	if p := h.waitWhere("util.py", 3); p.Col != 4 {
		t.Fatalf("caret at column %d", p.Col)
	}

	h.press("shift+f12")
	h.waitScreen("Usages of helper (text matches)")
	h.wantScreen("2 usages in 1 file") // in app.py: not helpers, not notes.txt
	h.wantScreen("app.py:3")
	h.press("esc")

	h.press("ctrl+k p")
	h.waitWhere("app.py", 2)

	// No name at the caret.
	h.caretOn("('b')", 0, 1)
	h.press("ctrl+b")
	h.wantScreen("No name at the caret")
}
