package app

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hintText returns the parameter info shown, its rows joined by "|", and the
// active parameter of the first row ("" when there is none).
func (h *harness) hintText() (string, string) {
	var text, active string
	h.do(func(a *App) {
		if !a.hintOpen() {
			return
		}
		var rows []string
		for _, s := range a.hint.sigs {
			rows = append(rows, strings.Join(s.Params, ", "))
		}
		text = strings.Join(rows, "|")
		if i := a.hint.sigs[0].Active(a.hint.arg); i >= 0 {
			active = a.hint.sigs[0].Params[i]
		}
	})
	return text, active
}

func (h *harness) waitHint(want string) {
	h.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		got, _ := h.hintText()
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("parameter info is %q, want %q\n%s", got, want, h.screenText())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (h *harness) wantActive(want string) {
	h.t.Helper()
	if _, got := h.hintText(); got != want {
		h.t.Fatalf("active parameter is %q, want %q", got, want)
	}
}

func (h *harness) enableHints() {
	h.do(func(a *App) { a.cfg.Editor.ParameterHints = true })
}

func TestParameterInfoGo(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/m\n\ngo 1.22\n")
	writeFile(t, filepath.Join(root, "main.go"), "package main\n\nimport \"log\"\n\nfunc add(a, b int) int { return a + b }\n\nfunc main() {\n\t\n}\n")
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "main.go"), Line: 8})
	h.enableHints()
	h.press("end")

	h.typeText("log.Fatalf(")
	h.waitHint("format string, v ...any")
	h.wantScreen("format string, v ...any")
	h.wantActive("format string")
	h.typeText(`"%d %d", 1, `)
	h.wantActive("v ...any") // variadic: every later argument

	// A nested call shows its own parameters, then the outer call's again.
	h.typeText("add(")
	h.waitHint("a int, b int")
	h.typeText("2, ")
	h.wantActive("b int")
	h.typeText("3)")
	h.waitHint("format string, v ...any")
	h.wantActive("v ...any")

	// Leaving the call closes it; Esc does too.
	h.press("end")
	if got, _ := h.hintText(); got != "" {
		t.Fatalf("still showing %q after the call", got)
	}
	h.press("left")
	h.press("ctrl+k i")
	h.waitHint("format string, v ...any")
	h.press("esc")
	if got, _ := h.hintText(); got != "" {
		t.Fatalf("Esc left %q", got)
	}
}

func TestParameterInfoText(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "lib.py"), "class Shop:\n    def greet(self, name, greeting=\"hi, there\"):\n        pass\n")
	writeFile(t, filepath.Join(root, "app.py"), "from lib import Shop\n\n\n")
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "app.py"), Line: 3})
	h.enableHints()

	h.typeText("Shop().greet(")
	h.waitHint(`name, greeting="hi, there"`) // found in the project; self dropped
	h.typeText(`"bob", `)
	h.wantActive(`greeting="hi, there"`)
	h.typeText(`"x", `)
	h.wantActive("") // too many arguments
	h.press("esc")

	// Not for keywords, declarations, strings or comments.
	h.press("enter")
	for _, s := range []string{"if (", "def run(", `x = "f(`, "# f("} {
		h.typeText(s)
		if got, _ := h.hintText(); got != "" {
			t.Fatalf("typing %q showed %q", s, got)
		}
		h.press("ctrl+shift+home")
		h.press("end")
		h.press("enter")
	}
}
