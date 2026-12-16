package app

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestChangeSignature(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/m\n\ngo 1.22\n")
	src := `package main

import "fmt"

func greet(name string, times int) {
	for i := 0; i < times; i++ {
		fmt.Println("hi", name)
	}
}

func main() {
	greet("ann", 2)
	greet("bob", 1)
}
`
	writeFile(t, filepath.Join(root, "main.go"), src)
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "main.go")})

	// Rename it, move a parameter, add one with a default value.
	h.caretOn("greet(\"ann", 0, 1)
	h.press("ctrl+f6")
	h.waitDialog("Change Signature: func greet(name string, times int)")
	h.press("ctrl+a")
	h.typeText("welcome")
	h.press("down")
	h.press("alt+down")
	h.press("ctrl+n")
	h.typeText("punct")
	h.press("tab")
	h.typeText("string")
	h.press("tab")
	h.typeText(`"!"`)
	h.waitDialog("Change Signature: func welcome(times int, name, punct string)")
	h.press("enter")
	h.waitStatusText("Changed the signature of greet in 1 file · Ctrl+Z undoes it")
	text := h.docText()
	for _, want := range []string{"func welcome(times int, name, punct string) {", "\twelcome(2, \"ann\", \"!\")\n", "\twelcome(1, \"bob\", \"!\")\n"} {
		if !strings.Contains(text, want) {
			t.Fatalf("lacks %q:\n%s", want, text)
		}
	}
	h.press("ctrl+z")
	if h.docText() != src {
		t.Fatal("one undo did not restore the file")
	}

	// Removing a parameter the body uses: a problem, and back to the dialog.
	h.caretOn("greet(\"ann", 0, 1)
	h.press("ctrl+k")
	h.typeText("S")
	h.waitDialog("Change Signature: func greet(name string, times int)")
	h.press("down")
	h.press("down")
	h.press("ctrl+d")
	h.waitDialog("Change Signature: func greet(name string)")
	h.press("enter")
	h.waitDialog("the body still uses times, which is removed")
	h.press("enter") // Back
	h.waitDialog("Change Signature: func greet(name string)")
	h.press("esc")
	if h.docText() != src {
		t.Fatal("the file changed")
	}

	// Refused, with the reason.
	h.caretOn("Println", 0, 2)
	h.press("ctrl+f6")
	h.waitStatusText("Cannot change the signature: Println is declared outside this module")
}
