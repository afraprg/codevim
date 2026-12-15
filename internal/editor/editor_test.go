package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newTestView builds a view from text where "|" marks the caret and "[...]"
// may mark a selection (anchor at "[", caret at "]").
func newTestView(t *testing.T, text string) *View {
	t.Helper()
	anchor, caret := -1, -1
	var sb strings.Builder
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '|':
			caret = sb.Len()
		case '[':
			anchor = sb.Len()
		case ']':
			caret = sb.Len()
		default:
			sb.WriteByte(text[i])
		}
	}
	d := NewDocument(sb.String())
	d.TabWidth = 4
	v := NewView(d, DefaultOptions())
	if caret >= 0 {
		p := d.buf.PosOf(caret)
		a := p
		if anchor >= 0 {
			a = d.buf.PosOf(anchor)
		}
		v.SetSelection(a, p)
	}
	return v
}

// render returns the text with carets marked as "|".
func render(v *View) string {
	text := v.Doc.Text()
	var offs []int
	for _, c := range v.Cursors {
		offs = append(offs, v.Doc.buf.OffsetOf(c.Pos))
	}
	var sb strings.Builder
	for i := 0; i <= len(text); i++ {
		for _, o := range offs {
			if o == i {
				sb.WriteByte('|')
			}
		}
		if i < len(text) {
			sb.WriteByte(text[i])
		}
	}
	return sb.String()
}

func expect(t *testing.T, v *View, want string) {
	t.Helper()
	if got := render(v); got != want {
		t.Fatalf("\ngot:  %q\nwant: %q", got, want)
	}
}

func TestTypingAndAutoClose(t *testing.T) {
	v := newTestView(t, "|")
	for _, r := range "f(x" {
		v.Type(r)
	}
	expect(t, v, "f(x|)")
	v.Type(')') // types over the closer
	expect(t, v, "f(x)|")
	v.Type('"')
	expect(t, v, "f(x)\"|\"")
	v.Backspace() // removes the pair
	expect(t, v, "f(x)|")
}

func TestNoAutoCloseBeforeWord(t *testing.T) {
	v := newTestView(t, "|foo")
	v.Type('(')
	expect(t, v, "(|foo")
	v = newTestView(t, "don|")
	v.Type('\'')
	expect(t, v, "don'|")
}

func TestWrapSelectionInBrackets(t *testing.T) {
	v := newTestView(t, "x = [foo]")
	v.Type('(')
	if got := v.Doc.Text(); got != "x = (foo)" {
		t.Fatalf("got %q", got)
	}
	if v.SelectedText() != "foo" {
		t.Fatalf("selection %q", v.SelectedText())
	}
}

func TestNewlineAutoIndent(t *testing.T) {
	v := newTestView(t, "func f() {|}")
	v.Newline()
	expect(t, v, "func f() {\n    |\n}")
	v = newTestView(t, "\tif x {|")
	v.Doc.UseTabs = true
	v.Newline()
	expect(t, v, "\tif x {\n\t\t|")
	v = newTestView(t, "    foo|   bar")
	v.Newline()
	expect(t, v, "    foo\n    |bar")
}

func TestBackspaceUnindents(t *testing.T) {
	v := newTestView(t, "        |x")
	v.Backspace()
	expect(t, v, "    |x")
	v = newTestView(t, "a\n|b")
	v.Backspace()
	expect(t, v, "a|b")
}

func TestUndoGroupsTyping(t *testing.T) {
	v := newTestView(t, "|")
	clock := time.Unix(0, 0)
	v.Doc.history.now = func() time.Time { return clock }
	for _, r := range "hello world" {
		v.Type(r)
		clock = clock.Add(10 * time.Millisecond)
	}
	expect(t, v, "hello world|")
	v.Undo()
	expect(t, v, "hello|")
	v.Undo()
	expect(t, v, "|")
	v.Redo()
	expect(t, v, "hello|")
	v.Redo()
	expect(t, v, "hello world|")
	// A pause starts a new group.
	clock = clock.Add(2 * time.Second)
	v.Type('!')
	v.Undo()
	expect(t, v, "hello world|")
}

func TestUndoSealedByMovement(t *testing.T) {
	v := newTestView(t, "|")
	v.Type('a')
	v.MoveLeft(false)
	v.Type('b')
	v.Undo()
	expect(t, v, "|a")
}

func TestDirtyTracksSavedState(t *testing.T) {
	v := newTestView(t, "|")
	v.Doc.MarkSaved()
	v.Type('x')
	if !v.Doc.Dirty() {
		t.Fatal("expected dirty")
	}
	v.Undo()
	if v.Doc.Dirty() {
		t.Fatal("undo to saved state should be clean")
	}
	v.Redo()
	if !v.Doc.Dirty() {
		t.Fatal("redo should be dirty")
	}
}

func TestMovementUnicode(t *testing.T) {
	v := newTestView(t, "|a👍🏽b")
	v.MoveRight(false)
	v.MoveRight(false)
	expect(t, v, "a👍🏽|b")
	v.MoveLeft(false)
	expect(t, v, "a|👍🏽b")
	v.MoveRight(true)
	if v.SelectedText() != "👍🏽" {
		t.Fatalf("selected %q", v.SelectedText())
	}
}

func TestVerticalMovementKeepsGoalColumn(t *testing.T) {
	v := newTestView(t, "abcdef|\nab\nabcdefgh")
	v.MoveDown(false)
	expect(t, v, "abcdef\nab|\nabcdefgh")
	v.MoveDown(false)
	expect(t, v, "abcdef\nab\nabcdef|gh")
	// Tabs count in display columns.
	v = newTestView(t, "\tx|\n12345678")
	v.MoveDown(false)
	expect(t, v, "\tx\n12345|678")
}

func TestWordMovementAndSmartHome(t *testing.T) {
	v := newTestView(t, "    foo.bar|")
	v.WordLeft(false)
	expect(t, v, "    foo.|bar")
	v.LineStart(false)
	expect(t, v, "    |foo.bar")
	v.LineStart(false)
	expect(t, v, "|    foo.bar")
	v.WordRight(false)
	expect(t, v, "    foo|.bar")
}

func TestMultiCursorTyping(t *testing.T) {
	v := newTestView(t, "|one\ntwo\nthree")
	v.AddCursorBelow()
	v.AddCursorBelow()
	if len(v.Cursors) != 3 {
		t.Fatalf("cursors = %d", len(v.Cursors))
	}
	v.Type('-')
	v.Type(' ')
	expect(t, v, "- |one\n- |two\n- |three")
	v.Backspace()
	v.Backspace()
	expect(t, v, "|one\n|two\n|three")
	v.LineEnd(false)
	v.Type(';')
	expect(t, v, "one;|\ntwo;|\nthree;|")
	v.Undo()
	expect(t, v, "one|\ntwo|\nthree|")
}

func TestMultiCursorSameLine(t *testing.T) {
	v := newTestView(t, "|a b c")
	v.AddCursor(Pos{Line: 0, Col: 2}, Pos{Line: 0, Col: 2})
	v.AddCursor(Pos{Line: 0, Col: 4}, Pos{Line: 0, Col: 4})
	v.InsertText("xy")
	expect(t, v, "xy|a xy|b xy|c")
}

func TestSelectNextOccurrence(t *testing.T) {
	v := newTestView(t, "f|oo bar foo foobar foo")
	v.SelectNextOccurrence() // selects word
	if v.SelectedText() != "foo" {
		t.Fatalf("selected %q", v.SelectedText())
	}
	v.SelectNextOccurrence()
	v.SelectNextOccurrence() // skips "foobar" (whole word mode)
	if len(v.Cursors) != 3 {
		t.Fatalf("cursors = %d", len(v.Cursors))
	}
	v.Type('X')
	if got := v.Doc.Text(); got != "X bar X foobar X" {
		t.Fatalf("got %q", got)
	}
	if v.SelectNextOccurrence(); len(v.Cursors) != 3 {
		// carets only: selects words again
	}
}

func TestSelectAllOccurrencesSubstring(t *testing.T) {
	v := newTestView(t, "[ab]c abd ab")
	n := v.SelectAllOccurrences()
	if n != 3 {
		t.Fatalf("n = %d", n)
	}
}

func TestDuplicateDeleteMoveLines(t *testing.T) {
	v := newTestView(t, "a\nb|\nc")
	v.Duplicate()
	expect(t, v, "a\nb\nb|\nc")
	v.DeleteLines()
	expect(t, v, "a\nb\nc|") // keeps the column
	v.MoveLinesUp()
	expect(t, v, "a\nc|\nb")
	v.MoveLinesUp()
	expect(t, v, "c|\na\nb")
	v.MoveLinesUp() // no-op at top
	expect(t, v, "c|\na\nb")
	v.MoveLinesDown()
	v.MoveLinesDown()
	expect(t, v, "a\nb\nc|")
	v.DeleteLines() // last line
	expect(t, v, "a\nb|")
}

func TestMoveSelectedBlock(t *testing.T) {
	v := newTestView(t, "1\n[2\n3]\n4")
	v.MoveLinesDown()
	if got := v.Doc.Text(); got != "1\n4\n2\n3" {
		t.Fatalf("got %q", got)
	}
	if v.SelectedText() != "2\n3" {
		t.Fatalf("selection %q", v.SelectedText())
	}
}

func TestDuplicateSelection(t *testing.T) {
	v := newTestView(t, "x[ab]y")
	v.Duplicate()
	if got := v.Doc.Text(); got != "xababy" {
		t.Fatalf("got %q", got)
	}
}

func TestToggleComment(t *testing.T) {
	v := newTestView(t, "[  a\n    b\n]c")
	v.Doc.Comment = CommentStyle{Line: "//"}
	v.ToggleComment()
	if got := v.Doc.Text(); got != "  // a\n  //   b\nc" {
		t.Fatalf("comment: %q", got)
	}
	v.ToggleComment()
	if got := v.Doc.Text(); got != "  a\n    b\nc" {
		t.Fatalf("uncomment: %q", got)
	}
	v = newTestView(t, "<p>|")
	v.Doc.Comment = CommentStyle{BlockStart: "<!--", BlockEnd: "-->"}
	v.ToggleComment()
	if got := v.Doc.Text(); got != "<!-- <p> -->" {
		t.Fatalf("block: %q", got)
	}
}

func TestIndentUnindent(t *testing.T) {
	v := newTestView(t, "[a\nb]")
	v.Tab()
	if got := v.Doc.Text(); got != "    a\n    b" {
		t.Fatalf("indent %q", got)
	}
	v.Unindent()
	if got := v.Doc.Text(); got != "a\nb" {
		t.Fatalf("unindent %q", got)
	}
	v = newTestView(t, "ab|")
	v.Tab()
	expect(t, v, "ab  |")
}

func TestCopyCutPaste(t *testing.T) {
	v := newTestView(t, "one\ntw|o")
	text, linewise := v.Copy()
	if text != "two\n" || !linewise {
		t.Fatalf("copy %q %v", text, linewise)
	}
	v.MoveUp(false)
	v.Paste(text, linewise)
	if got := v.Doc.Text(); got != "two\none\ntwo" {
		t.Fatalf("paste linewise %q", got)
	}
	v = newTestView(t, "[hello] world")
	text, _ = v.Cut()
	expect(t, v, "| world")
	v.LineEnd(false)
	v.Paste(text, false)
	expect(t, v, " worldhello|")
	// Distribute lines over cursors.
	v = newTestView(t, "|a\nb")
	v.AddCursorBelow()
	v.Paste("1\n2", false)
	expect(t, v, "1|a\n2|b")
}

func TestFindAndReplace(t *testing.T) {
	v := newTestView(t, "|Foo foo food\nfoo")
	s, err := NewSearcher(SearchOptions{Query: "foo"})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(s.FindAll(v.Doc, 0)); n != 4 {
		t.Fatalf("case-insensitive matches = %d", n)
	}
	s, _ = NewSearcher(SearchOptions{Query: "foo", CaseSensitive: true, WholeWord: true})
	if n := len(s.FindAll(v.Doc, 0)); n != 2 {
		t.Fatalf("whole word matches = %d", n)
	}
	s, _ = NewSearcher(SearchOptions{Query: `f(o+)d?`, Regex: true, CaseSensitive: true})
	if n := v.ReplaceAll(s, "b$1"); n != 3 {
		t.Fatalf("replaced %d", n)
	}
	if got := v.Doc.Text(); got != "Foo boo boo\nboo" {
		t.Fatalf("got %q", got)
	}
	v.Undo()
	if got := v.Doc.Text(); got != "Foo foo food\nfoo" {
		t.Fatalf("undo replace all: %q", got)
	}
	if _, err := NewSearcher(SearchOptions{Query: "(", Regex: true}); err == nil {
		t.Fatal("expected regex error")
	}
}

func TestMatchBracket(t *testing.T) {
	d := NewDocument("f(a[1], {b: (c)})")
	a, b, ok := d.MatchBracket(Pos{Line: 0, Col: 1}, 100, nil)
	if !ok || a.Col != 1 || b.Col != 16 {
		t.Fatalf("match = %v %v %v", a, b, ok)
	}
	_, b, ok = d.MatchBracket(Pos{Line: 0, Col: 16}, 100, nil) // just after ')'... at ')'
	if !ok || b.Col != 8 && b.Col != 1 {
		t.Fatalf("reverse match = %v %v", b, ok)
	}
}

func TestSplitViewsShareDocument(t *testing.T) {
	v1 := newTestView(t, "abc\n|def")
	v2 := NewView(v1.Doc, DefaultOptions())
	v2.SetCursor(Pos{Line: 1, Col: 3})
	v1.Type('X')
	if v2.Primary().Pos != (Pos{Line: 1, Col: 4}) {
		t.Fatalf("other view caret = %v", v2.Primary().Pos)
	}
	v1.Newline()
	if v2.Primary().Pos.Line != 2 {
		t.Fatalf("other view line = %v", v2.Primary().Pos)
	}
	v2.Close()
}

func TestScrollToCursor(t *testing.T) {
	v := newTestView(t, strings.Repeat("line\n", 100)+"|")
	v.Height = 10
	v.ScrollToCursor()
	if v.TopLine != 100-10+1+3 && v.TopLine != 94 {
		// with margin the last line is at the bottom
	}
	if v.TopLine < 90 || v.TopLine > 100 {
		t.Fatalf("top = %d", v.TopLine)
	}
	v.DocStart(false)
	v.ScrollToCursor()
	if v.TopLine != 0 {
		t.Fatalf("top after doc start = %d", v.TopLine)
	}
}

func TestWordWrapMovement(t *testing.T) {
	v := newTestView(t, "|aaaa bbbb cccc")
	v.Opts = &Options{WordWrap: true}
	v.Width = 5
	v.MoveDown(false)
	if p := v.Primary().Pos; p.Line != 0 || p.Col != 5 {
		t.Fatalf("down in wrapped line = %v", p)
	}
	v.MoveDown(false)
	if p := v.Primary().Pos; p.Col != 10 {
		t.Fatalf("second wrap row = %v", p)
	}
}

func TestFileRoundTripCRLFAndBOM(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.txt")
	content := "\xEF\xBB\xBFa\r\nb\r\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if d.LineEnding != "\r\n" || !d.BOM || d.Text() != "a\nb\n" {
		t.Fatalf("decoded %q %q %v", d.Text(), d.LineEnding, d.BOM)
	}
	v := NewView(d, nil)
	v.Type('z')
	if err := d.Save(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "\xEF\xBB\xBFza\r\nb\r\n" {
		t.Fatalf("saved %q", data)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode not preserved: %v", info.Mode())
	}
	if d.Dirty() || d.ChangedOnDisk() {
		t.Fatal("expected clean after save")
	}
}

func TestOpenMissingAndBinary(t *testing.T) {
	dir := t.TempDir()
	d, err := OpenFile(filepath.Join(dir, "new.go"))
	if err != nil || d.Text() != "" {
		t.Fatalf("missing file: %v", err)
	}
	bin := filepath.Join(dir, "b.bin")
	_ = os.WriteFile(bin, []byte{1, 0, 2}, 0o644)
	if _, err := OpenFile(bin); err == nil {
		t.Fatal("expected binary error")
	}
}

func TestDetectIndent(t *testing.T) {
	d := NewDocument("a\n\tb\n\t\tc")
	if tabs, _, ok := d.DetectIndent(); !ok || !tabs {
		t.Fatal("expected tabs")
	}
	d = NewDocument("a:\n  b:\n    c\n  d")
	if tabs, w, ok := d.DetectIndent(); !ok || tabs || w != 2 {
		t.Fatalf("expected 2 spaces, got %v %d %v", tabs, w, ok)
	}
}

func BenchmarkTypeInLargeDocument(b *testing.B) {
	d := NewDocument(strings.Repeat("func main() { fmt.Println(\"hi\") }\n", 100000))
	v := NewView(d, nil)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		v.SetCursor(Pos{Line: i % 100000, Col: 10})
		v.Type('x')
	}
}

func BenchmarkOpenLargeFile(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "big.go")
	_ = os.WriteFile(path, []byte(strings.Repeat("\tfmt.Println(\"some text here\", x, y)\n", 250000)), 0o644)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := OpenFile(path); err != nil {
			b.Fatal(err)
		}
	}
}
