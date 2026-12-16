package app

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"codevim/internal/editor"
)

// selectText selects the first occurrence of from through the end of the
// first to after it.
func (h *harness) selectText(from, to string) {
	h.t.Helper()
	h.do(func(a *App) {
		v := a.activeView()
		text := v.Doc.Text()
		s := strings.Index(text, from)
		e := strings.Index(text[s:], to) + s + len(to)
		buf := v.Doc.Buffer()
		v.SetSelection(buf.PosOf(s), buf.PosOf(e))
	})
}

func (h *harness) waitStatusText(want string) {
	h.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		var got string
		h.do(func(a *App) { got = a.statusText })
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("status is %q, want %q", got, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (h *harness) waitPrompt(prefix string) {
	h.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		var label string
		h.do(func(a *App) {
			if p, ok := a.dialog.(*promptDialog); ok {
				label = p.label
			}
		})
		if strings.HasPrefix(label, prefix) {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("no prompt %q (have %q)\n%s", prefix, label, h.screenText())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// extractKey presses Ctrl+K Shift+M as a terminal sends it. (Ctrl+Alt+M
// arrives as Alt+Enter in terminals without the kitty keyboard protocol.)
func (h *harness) extractKey() {
	h.press("ctrl+k")
	h.typeText("M")
}

func TestExtractMethod(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/m\n\ngo 1.22\n")
	writeFile(t, filepath.Join(root, "buf", "buf.go"), "package buf\n\nimport \"bytes\"\n\nfunc New() *bytes.Buffer { return new(bytes.Buffer) }\n")
	src := `package main

import "example.com/m/buf"

func total(prices []int, tax int) int {
	sum := 0
	for _, p := range prices {
		sum += p
	}
	sum += sum * tax / 100
	b := buf.New()
	_ = b
	return sum
}

func main() { println(total([]int{1, 2}, 10)) }
`
	writeFile(t, filepath.Join(root, "main.go"), src)
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "main.go")})

	h.selectText("for _, p", "sum += p\n\t}")
	h.extractKey()
	h.waitPrompt("func ‹name›(prices []int, sum int) int")
	h.typeText("addAll")
	h.press("enter")
	h.waitScreen("Extracted addAll")
	text := h.docText()
	for _, want := range []string{
		"\tsum := 0\n\tsum = addAll(prices, sum)\n\tsum += sum * tax / 100\n",
		"func addAll(prices []int, sum int) int {\n\tfor _, p := range prices {\n\t\tsum += p\n\t}\n\treturn sum\n}\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("after extracting, lacks %q:\n%s", want, text)
		}
	}
	if f, p := h.where(); f != "main.go" || p != (editor.Pos{Line: 6, Col: 1}) {
		t.Fatalf("caret at %s %v, want on the call", f, p)
	}
	h.press("ctrl+z")
	if h.docText() != src {
		t.Fatalf("one undo did not restore the file:\n%s", h.docText())
	}

	// No selection: the caret's line. A result whose type the file can't
	// name would not compile: ask first.
	h.caretOn("b := buf.New()", 0, 0)
	h.extractKey()
	h.waitPrompt("func ‹name›() *bytes.Buffer")
	h.typeText("newBuf")
	h.press("enter")
	h.waitScreen("would not compile")
	h.wantScreen("undefined: bytes")
	h.press("esc")
	if h.docText() != src {
		t.Fatal("cancelled extraction changed the file")
	}

	// What can't be extracted says why.
	h.selectText("sum := 0", "sum := 0\n\tfor")
	h.extractKey()
	h.waitStatusText("Cannot extract: select whole statements or one expression")
	h.selectText("return sum", "return sum")
	h.extractKey()
	h.waitStatusText("Cannot extract: the selection contains a return statement")
}
