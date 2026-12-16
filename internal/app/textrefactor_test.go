package app

import (
	"path/filepath"
	"strings"
	"testing"
)

// The refactorings in languages other than Go, read from their text.

func TestTextExtractVariableAndMethod(t *testing.T) {
	root := t.TempDir()
	src := "function report(items) {\n  const total = items.length * 2;\n  console.log(total);\n}\n"
	writeFile(t, filepath.Join(root, "main.js"), src)
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "main.js")})

	h.selectText("items.length * 2", "2")
	h.press("ctrl+alt+v")
	h.waitDialog("Name for items.length * 2:")
	h.typeText("count")
	h.press("enter")
	h.waitStatusText("Extracted count · Ctrl+Z undoes it")
	if !strings.Contains(h.docText(), "  const count = items.length * 2;\n  const total = count;\n") {
		t.Fatalf("got:\n%s", h.docText())
	}
	h.press("ctrl+z")

	h.selectText("const total", "(total);")
	h.press("ctrl+k")
	h.typeText("M")
	h.waitDialog("function ‹name›(items)")
	h.typeText("logTotal")
	h.press("enter")
	h.waitStatusText("Extracted logTotal · Ctrl+Z undoes it")
	want := "function report(items) {\n  logTotal(items);\n}\n\nfunction logTotal(items) {\n  const total = items.length * 2;\n  console.log(total);\n}\n"
	if h.docText() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", h.docText(), want)
	}
}

func TestTextInlineAcrossFiles(t *testing.T) {
	root := t.TempDir()
	util := "export function double(n) {\n  return n * 2;\n}\n"
	writeFile(t, filepath.Join(root, "util.js"), util)
	main := "import { double } from './util';\nconsole.log(double(3) + 1);\n"
	writeFile(t, filepath.Join(root, "main.js"), main)
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "main.js")})

	h.caretOn("double(3)", 0, 1)
	h.press("ctrl+alt+n")
	h.waitDialog("Inline function double into 1 call? It stays declared: it is also used without being called (1 place).")
	h.press("enter")
	h.waitStatusText("Inlined double · Ctrl+Z undoes it")
	if !strings.Contains(h.docText(), "console.log(3 * 2 + 1);") {
		t.Fatalf("got:\n%s", h.docText())
	}
	if got := readFile(t, filepath.Join(root, "util.js")); got != util {
		t.Fatalf("util.js changed though double is still imported:\n%s", got)
	}
}

func TestTextChangeSignatureAndSafeDelete(t *testing.T) {
	root := t.TempDir()
	src := "def greet(name, loud):\n    print(name)\n\n\ndef unused():\n    pass\n\n\ngreet(\"ann\", True)\n"
	writeFile(t, filepath.Join(root, "app.py"), src)
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "app.py")})
	h.resize(110, 30)

	h.caretOn("greet(name", 0, 1)
	h.press("ctrl+f6")
	h.waitDialog("Change Signature")
	h.waitScreen("def greet(name, loud)")
	h.press("down")
	h.press("down")
	h.press("ctrl+d") // remove loud
	h.press("enter")
	h.waitStatusText("Changed the signature of greet in 1 file · Ctrl+Z undoes it")
	if !strings.Contains(h.docText(), "def greet(name):") || !strings.Contains(h.docText(), "greet(\"ann\")\n") {
		t.Fatalf("got:\n%s", h.docText())
	}

	// Safe Delete: unused, then used.
	h.caretOn("unused", 0, 1)
	h.press("alt+delete")
	h.waitDialog("Nothing uses function unused. Delete it?")
	h.press("enter")
	h.waitStatusText("Deleted function unused · Ctrl+Z undoes it")
	if strings.Contains(h.docText(), "unused") {
		t.Fatalf("got:\n%s", h.docText())
	}
	h.caretOn("greet(name", 0, 1)
	h.press("alt+delete")
	h.waitDialog("Function greet is used in 1 place (found by name")
	h.press("enter")
	h.waitDialog("Usages of greet (text matches)")
	h.press("esc")
}

func TestTextSignatureWithoutTypes(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.js"), "function greet(name) {}\ngreet(1);\n")
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "a.js")})
	h.resize(110, 30)
	h.caretOn("greet(name", 0, 1)
	h.press("ctrl+f6")
	h.waitDialog("Change Signature")
	h.waitScreen("function greet(name)")
	if scr := h.screenText(); strings.Contains(scr, " Type ") || strings.Contains(scr, "Results") {
		t.Fatalf("a JavaScript signature has no types:\n%s", scr)
	}
}

func TestTextRefactorUnsupported(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "notes.md"), "# Notes\n\nsome text\n")
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "notes.md")})
	h.caretOn("some", 0, 1)
	h.press("ctrl+alt+n")
	h.waitStatusText("Inline doesn't support Markdown files")
}
