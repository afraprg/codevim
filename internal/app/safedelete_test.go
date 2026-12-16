package app

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeDelete(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/m\n\ngo 1.22\n")
	src := `package main

import "fmt"

// unused does nothing.
func unused() {}

func used() int { return 1 }

func main() {
	fmt.Println(used())
}
`
	writeFile(t, filepath.Join(root, "main.go"), src)
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "main.go")})

	// Nothing uses it: confirm and delete, comment and all.
	h.caretOn("unused()", 0, 2)
	h.press("alt+delete")
	h.waitDialog("Nothing uses function unused. Delete it?")
	h.press("enter")
	h.waitStatusText("Deleted function unused · Ctrl+Z undoes it")
	if strings.Contains(h.docText(), "unused") || !strings.Contains(h.docText(), "import \"fmt\"\n\nfunc used()") {
		t.Fatalf("got:\n%s", h.docText())
	}
	if _, p := h.where(); p.Line != 4 || p.Col != 0 {
		t.Fatalf("caret at %v, want where it was", p)
	}
	h.press("ctrl+z")
	if h.docText() != src {
		t.Fatal("undo did not restore the file")
	}

	// Something uses it: view the usages.
	h.caretOn("used() int", 0, 1)
	h.press("ctrl+k")
	h.typeText("D")
	h.waitDialog("Function used is used in 1 place")
	h.press("enter") // View Usages
	h.waitDialog("Usages of used")
	h.press("esc")
	if h.docText() != src {
		t.Fatal("viewing usages changed the file")
	}

	// Or delete it anyway.
	h.press("alt+delete")
	h.waitDialog("Function used is used in 1 place")
	h.press("right")
	h.press("enter") // Delete Anyway
	h.waitStatusText("Deleted function used · Ctrl+Z undoes it")
	if strings.Contains(h.docText(), "func used") {
		t.Fatalf("got:\n%s", h.docText())
	}
	h.press("ctrl+z")

	// Refused, with the reason.
	h.caretOn("fmt.Println", 0, 1)
	h.press("alt+delete")
	h.waitStatusText("Cannot delete: fmt is an import; Optimize Imports removes unused ones")
}
