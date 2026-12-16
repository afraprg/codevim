package app

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInline(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/m\n\ngo 1.22\n")
	calc := "package main\n\n// double doubles n.\nfunc double(n int) int {\n\treturn n * 2\n}\n"
	src := `package main

import "fmt"

func main() {
	total := 3 + 4
	fmt.Println(double(total), double(5))
	fmt.Println(total)
}
`
	writeFile(t, filepath.Join(root, "calc.go"), calc)
	writeFile(t, filepath.Join(root, "main.go"), src)
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "main.go")})

	// A function declared in a file that isn't open: every call.
	h.caretOn("double(total", 0, 2)
	h.press("ctrl+alt+n")
	h.waitDialog("Inline function double into its 2 calls and remove it?")
	h.press("enter")
	h.waitStatusText("Inlined double in 2 files · Ctrl+Z undoes it")
	if !strings.Contains(h.docText(), "\tfmt.Println(total*2, 5*2)\n") {
		t.Fatalf("got:\n%s", h.docText())
	}
	if got := readFile(t, filepath.Join(root, "calc.go")); got != "package main\n" {
		t.Fatalf("calc.go:\n%q", got)
	}
	if _, p := h.where(); p.Line != 6 || p.Col != 13 {
		t.Fatalf("caret at %v, want on the inlined call", p)
	}
	h.press("ctrl+z")
	if h.docText() != src || readFile(t, filepath.Join(root, "calc.go")) != calc {
		t.Fatal("one undo did not restore both files")
	}

	// A variable, at one of its uses: only that one.
	h.caretOn("Println(total)", 0, 9)
	h.press("ctrl+k")
	h.typeText("I")
	h.waitDialog("Inline variable total into its 2 usages and remove it?")
	h.press("right")
	h.press("enter") // This Usage Only
	h.waitStatusText("Inlined total · Ctrl+Z undoes it")
	text := h.docText()
	if !strings.Contains(text, "\ttotal := 3 + 4\n") || !strings.Contains(text, "\tfmt.Println(3 + 4)\n") {
		t.Fatalf("got:\n%s", text)
	}
	h.press("ctrl+z")

	// Refused, with the reason.
	h.caretOn("Println", 0, 2)
	h.press("ctrl+alt+n")
	h.waitStatusText("Cannot inline: Println is declared outside this module")
}
