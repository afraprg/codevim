package app

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (h *harness) enableSuggestions() {
	h.do(func(a *App) { a.cfg.Editor.Suggestions = true })
}

// suggestions returns the labels in the popup, in order, and the selected one.
func (h *harness) suggestions() (labels []string, sel string) {
	h.do(func(a *App) {
		a.draw()
		if !a.suggestOpen() {
			return
		}
		for _, r := range a.suggest.shown {
			labels = append(labels, r.Label)
		}
		sel = a.suggest.shown[a.suggest.sel].Label
	})
	return labels, sel
}

func (h *harness) cursorLine() string {
	var s string
	h.do(func(a *App) {
		v := a.activeView()
		s = v.Doc.Line(v.Primary().Pos.Line)
	})
	return s
}

func openSuggestFile(t *testing.T, name, content string) *harness {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, name), content)
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, name)})
	h.enableSuggestions()
	h.press("ctrl+end")
	return h
}

func TestSuggestWordsWhileTyping(t *testing.T) {
	h := openSuggestFile(t, "app.js", "const fooBar = 1;\nfunction fooBaz() { return fooBar }\n\n")
	h.typeText("fo")
	labels, _ := h.suggestions()
	if len(labels) < 2 || !contains(labels, "fooBar") || !contains(labels, "fooBaz") {
		t.Fatalf("suggestions = %v", labels)
	}
	h.wantScreen("fooBaz")
	h.typeText("oBaz")
	if labels, _ := h.suggestions(); len(labels) != 0 {
		t.Fatalf("exact word still suggested: %v", labels)
	}
	h.press("backspace")
	labels, sel := h.suggestions()
	if sel != "fooBaz" && sel != "fooBar" {
		t.Fatalf("selected %q of %v", sel, labels)
	}
	h.press("enter")
	if got := h.cursorLine(); got != sel {
		t.Fatalf("line after Enter = %q, want %q", got, sel)
	}
	if labels, _ := h.suggestions(); len(labels) != 0 {
		t.Fatal("popup stayed open after accepting")
	}
}

func TestSuggestKeysAndClosing(t *testing.T) {
	h := openSuggestFile(t, "app.js", "let alpha = 1, alpine = 2, almond = 3\n\n")
	h.typeText("al")
	labels, first := h.suggestions()
	if len(labels) != 3 {
		t.Fatalf("suggestions = %v", labels)
	}
	h.press("down")
	if _, sel := h.suggestions(); sel == first || sel != labels[1] {
		t.Fatalf("Down selected %q, want %q", sel, labels[1])
	}
	h.press("up")
	h.press("up") // wraps to the last
	if _, sel := h.suggestions(); sel != labels[2] {
		t.Fatalf("Up from the first selected %q, want %q", sel, labels[2])
	}
	h.press("esc")
	if l, _ := h.suggestions(); l != nil {
		t.Fatal("Esc did not close the popup")
	}
	h.press("enter") // a plain newline now
	if got := h.docText(); !strings.HasSuffix(got, "al\n") {
		t.Fatalf("Enter after Esc: %q", got)
	}
	h.typeText("alp")
	h.typeText(" ") // a non-word character closes it
	if l, _ := h.suggestions(); l != nil {
		t.Fatal("space did not close the popup")
	}
	h.typeText("// al")
	if l, _ := h.suggestions(); l != nil {
		t.Fatal("popup opened inside a comment")
	}
	h.press("ctrl+space") // but asking always works
	if l, _ := h.suggestions(); !contains(l, "alpha") || !contains(l, "almond") {
		t.Fatalf("Ctrl+Space in a comment: %v", l)
	}
}

func TestSuggestTabReplacesTheWord(t *testing.T) {
	h := openSuggestFile(t, "app.js", "let counter = 0\ncou\n")
	h.do(func(a *App) {
		v := a.activeView()
		v.SetCursor(v.Doc.Buffer().PosOf(len("let counter = 0\nco")))
	})
	h.press("ctrl+space")
	h.wantScreen("counter")
	h.press("tab")
	if got := h.cursorLine(); got != "counter" {
		t.Fatalf("Tab gave %q", got)
	}
}

func TestSuggestKeywordsAndMembers(t *testing.T) {
	h := openSuggestFile(t, "app.js", "user.name = 1\nuser.email = 2\nother.zzz = 3\n\n")
	h.typeText("ret")
	if l, _ := h.suggestions(); !contains(l, "return") {
		t.Fatalf("keywords: %v", l)
	}
	h.press("esc")
	h.press("ctrl+backspace")
	h.typeText("user.")
	labels, _ := h.suggestions()
	if len(labels) < 2 || labels[0] != "email" && labels[0] != "name" || contains(labels, "user") {
		t.Fatalf("members of user: %v", labels)
	}
	h.typeText("em")
	if l, sel := h.suggestions(); sel != "email" {
		t.Fatalf("after typing em: %v, selected %q", l, sel)
	}
}

func TestSuggestUndoIsOneStep(t *testing.T) {
	h := openSuggestFile(t, "app.js", "let counter = 0\n\n")
	h.typeText("cou")
	h.wantScreen("counter")
	h.press("enter")
	h.press("ctrl+z")
	if got := h.cursorLine(); got != "cou" {
		t.Fatalf("undo after accepting gave %q", got)
	}
}

func TestSuggestMultipleCarets(t *testing.T) {
	h := openSuggestFile(t, "app.js", "let counter = 0\n\n\n")
	h.do(func(a *App) {
		v := a.activeView()
		v.SetCursor(v.Doc.Buffer().PosOf(len("let counter = 0\n")))
		v.AddCursorBelow()
	})
	h.typeText("cou")
	h.wantScreen("counter")
	h.press("enter")
	if got := h.docText(); got != "let counter = 0\ncounter\ncounter\n" {
		t.Fatalf("doc = %q", got)
	}
}

func TestSuggestGoTypes(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/shop\n\ngo 1.22\n")
	writeFile(t, filepath.Join(root, "store.go"), `package shop

import "strings"

// Store keeps orders.
type Store struct {
	Path  string
	count int
}

// Open opens the store at path.
func Open(path string) (*Store, error) { return &Store{Path: path}, nil }

// Close releases the store.
func (s *Store) Close() error { return nil }

func use() {
	s, _ := Open("x")
	_ = strings.ToUpper(s.Path)

}
`)
	h := newHarness(t, root, FileArg{Path: filepath.Join(root, "store.go"), Line: 20})
	h.enableSuggestions()
	h.press("end")
	h.typeText("s.")
	waitSuggest := func(want ...string) []string {
		t.Helper()
		deadline := time.Now().Add(60 * time.Second)
		for {
			labels, _ := h.suggestions()
			ok := true
			for _, w := range want {
				ok = ok && contains(labels, w)
			}
			if ok {
				return labels
			}
			if time.Now().After(deadline) {
				t.Fatalf("suggestions %v lack %v\n%s", labels, want, h.screenText())
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	labels := waitSuggest("Path", "count", "Close")
	if labels[0] != "Path" && labels[0] != "count" {
		t.Fatalf("fields should come first: %v", labels)
	}
	h.wantScreen("Close()")
	h.typeText("Cl")
	h.press("enter")
	if got := h.cursorLine(); strings.TrimSpace(got) != "s.Close()" {
		t.Fatalf("accepting a method gave %q", got)
	}
	h.press("enter")
	h.typeText("strings.ToL")
	waitSuggest("ToLower")
	h.wantScreen("ToLower(s string)")
	h.press("enter")
	if got := strings.TrimSpace(h.cursorLine()); got != "strings.ToLower()" {
		t.Fatalf("accepting a function gave %q", got)
	}
	h.do(func(a *App) { // the caret is between the parentheses
		v := a.activeView()
		line := v.Doc.Line(v.Primary().Pos.Line)
		if line[v.Primary().Pos.Col-1:v.Primary().Pos.Col+1] != "()" {
			t.Errorf("caret not inside the parentheses: %q at %d", line, v.Primary().Pos.Col)
		}
	})
}
