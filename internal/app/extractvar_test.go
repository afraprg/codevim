package app

import (
	"codevim/internal/complete"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (h *harness) waitDialog(want string) {
	h.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		var title string
		h.do(func(a *App) {
			switch d := a.dialog.(type) {
			case *listDialog:
				title = d.title
			case *confirmDialog:
				title = d.title + ": " + d.msg
			case *promptDialog:
				title = d.title + ": " + d.label + " " + d.input.text
			case *sigDialog:
				ch := d.change()
				title = "Change Signature: " + complete.SigText(d.info.Recv, ch.Name, ch.Params, ch.Results) + " " + d.err
			}
		})
		if strings.Contains(title, want) {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("no dialog with %q (have %q)", want, title)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (h *harness) selectionText() string {
	var s string
	h.do(func(a *App) { s = a.activeView().SelectedText() })
	return s
}

func TestExtractVariable(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/m\n\ngo 1.22\n")
	src := `package main

import (
	"net/http"
	"strings"
)

func handle(r *http.Request, items []string) int {
	name := strings.ToUpper(r.URL.Path)
	total := len(items) * 2
	for i := 0; i < len(items); i++ {
		total += i
	}
	println(name)
	return total + len(items)*2
}
`
	writeFile(t, filepath.Join(root, "main.go"), src)
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "main.go")})

	// A selection that occurs twice: replace both.
	h.selectText("len(items) * 2", "* 2")
	h.press("ctrl+alt+v")
	h.waitDialog("occurs 2 times")
	h.press("enter") // All 2 Occurrences
	h.waitDialog("Name for len(items) * 2: n")
	h.typeText("double")
	h.press("enter")
	h.waitStatusText("Extracted double · Ctrl+Z undoes it")
	text := h.docText()
	for _, want := range []string{"\tdouble := len(items) * 2\n\ttotal := double\n", "return total + double\n"} {
		if !strings.Contains(text, want) {
			t.Fatalf("lacks %q:\n%s", want, text)
		}
	}
	if _, p := h.where(); p.Line != 9 || p.Col != 1 {
		t.Fatalf("caret at %v, want on the new variable", p)
	}
	h.press("ctrl+z")
	if h.docText() != src {
		t.Fatal("one undo did not restore the file")
	}

	// No selection: choose among the expressions around the caret.
	h.caretOn("Path)", 0, 1)
	h.press("ctrl+k")
	h.typeText("V")
	h.waitDialog("choose the expression")
	if got := h.selectionText(); got != "r.URL.Path" {
		t.Fatalf("first choice selects %q", got)
	}
	h.press("down")
	if got := h.selectionText(); got != "strings.ToUpper(r.URL.Path)" {
		t.Fatalf("second choice selects %q", got)
	}
	h.press("enter")
	h.waitDialog("Name for strings.ToUpper(r.URL.Path): upper")
	h.press("enter")
	h.waitStatusText("Extracted upper · Ctrl+Z undoes it")
	if !strings.Contains(h.docText(), "\tupper := strings.ToUpper(r.URL.Path)\n\tname := upper\n") {
		t.Fatalf("got:\n%s", h.docText())
	}
	h.press("ctrl+z")

	// Refused, with the reason.
	h.selectText("len(items);", "len(items)")
	h.press("ctrl+alt+v")
	h.waitStatusText("Cannot extract a variable: the selection is evaluated on every iteration of the loop")
}
