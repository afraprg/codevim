package syntax

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDetect(t *testing.T) {
	cases := map[string]string{
		"main.go": "Go", "app.py": "Python", "x.rs": "Rust", "a.ts": "TypeScript", "c.tsx": "TSX",
		"b.js": "JavaScript", "Dockerfile": "Dockerfile", "Makefile": "Makefile", "q.sql": "SQL",
		"r.md": "Markdown", "c.yaml": "YAML", "t.toml": "TOML", "j.json": "JSON", "s.sh": "Bash",
		"h.html": "HTML", "s.css": "CSS", "go.mod": "Plain Text", "notes.unknownext": "Plain Text",
		"Main.java": "Java", "x.c": "C", "x.cpp": "C++", "x.rb": "Ruby", "x.php": "PHP",
	}
	for name, want := range cases {
		if got := Detect(name, "").Name; got != want {
			t.Errorf("Detect(%s) = %s, want %s", name, got, want)
		}
	}
	if got := Detect("script", "#!/usr/bin/env python3").Name; got != "Python" {
		t.Errorf("shebang: %s", got)
	}
	if got := Detect("run", "#!/bin/bash").Name; got != "Bash" {
		t.Errorf("shebang bash: %s", got)
	}
	if Detect("a.go", "").Comment.Line != "//" || Detect("a.py", "").Comment.Line != "#" || Detect("a.html", "").Comment.BlockStart != "<!--" {
		t.Error("comment syntax")
	}
}

func TestTokenizeLines(t *testing.T) {
	lang := Detect("a.go", "")
	src := "package main\n\n// hi\nfunc main() { s := \"x\" }\n"
	lines, err := Tokenize(context.Background(), lang.Lexer, src)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) < 4 {
		t.Fatalf("lines = %d", len(lines))
	}
	kindAt := func(line, col int) Kind {
		for _, s := range lines[line] {
			if int32(col) >= s.Start && int32(col) < s.End {
				return s.Kind
			}
		}
		return None
	}
	if kindAt(0, 0) != Keyword || kindAt(2, 1) != Comment || kindAt(3, 0) != Keyword {
		t.Fatalf("kinds: %v %v %v", kindAt(0, 0), kindAt(2, 1), kindAt(3, 0))
	}
	if k := kindAt(3, strings.Index("func main() { s := \"x\" }", "\"x\"")); k != String {
		t.Fatalf("string kind %v", k)
	}
}

func TestTokenizeCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Tokenize(ctx, Detect("a.go", "").Lexer, strings.Repeat("var x = 1\n", 10000)); err == nil {
		t.Fatal("expected cancellation error")
	}
}

func TestHighlighterIncremental(t *testing.T) {
	lang := Detect("a.go", "")
	h := New(lang)
	text := []string{"package main", "// c", "var x = 1"}
	done := make(chan struct{})
	h.Start(strings.Join(text, "\n"), 1, true, func(lines [][]Span, v uint64, full bool) {
		h.Apply(lines, v, full)
		close(done)
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("highlight timed out")
	}
	if h.KindAt(1, 1) != Comment {
		t.Fatal("comment not highlighted")
	}
	// Insert a line before the comment: cached spans must shift.
	text = []string{"package main", "", "// c", "var x = 1"}
	h.Edit(0, 0, 1, func(i int) string { return text[i] })
	if h.KindAt(2, 1) != Comment {
		t.Fatalf("spans not shifted: %v", h.Spans(2))
	}
	h.Stop()
}

func TestEnabledLimit(t *testing.T) {
	h := New(Detect("a.go", ""))
	h.MaxBytes = 10
	if h.Enabled(11) || !h.Enabled(10) || New(Plain).Enabled(1) {
		t.Fatal("Enabled")
	}
}

func BenchmarkTokenizeGo(b *testing.B) {
	src := strings.Repeat("func f(a int) string {\n\t// comment\n\treturn fmt.Sprintf(\"%d\", a+1)\n}\n", 2500) // 10k lines
	lx := Detect("a.go", "").Lexer
	b.SetBytes(int64(len(src)))
	for i := 0; i < b.N; i++ {
		if _, err := Tokenize(context.Background(), lx, src); err != nil {
			b.Fatal(err)
		}
	}
}

// Typing that contains no string, comment or bracket delimiters
// (identifiers, numbers, operators, whitespace, line breaks) only changes
// how nearby lines lex, so the incremental result must equal a complete lex
// exactly.
func TestRetokenizeMatchesFullLex(t *testing.T) {
	checkRetokenize(t, true, []string{"x", "foo", " ", "\n", "\t", "1", "\n\n", "a + b", "(a, b)", "return ", "x.y", "\n\tz := 2\n"})
}

// Arbitrary edits (unbalanced quotes and comment delimiters) can change the
// lexing of lines above the edit; the incremental pass must still be
// structurally sound (the idle complete pass fixes the colors).
func TestRetokenizeGarbageIsSound(t *testing.T) {
	checkRetokenize(t, false, []string{"\"", "`", "/*", "*/", "'''", "\"\"\"", "#", "//", "x", "\n", "}\n", "func g() {\n", "\n\n", "{", " "})
}

func checkRetokenize(t *testing.T, exact bool, inserts []string) {
	sources := map[string]string{
		"a.go": "package main\n\nimport \"fmt\"\n\n/* block\n   comment */\nfunc main() {\n\ts := `raw\nstring`\n\tfmt.Println(s, \"x\") // c\n}\n\ntype T struct {\n\tA int\n}\n\nfunc (t T) M() int {\n\treturn t.A\n}\n",
		"a.py": "import os\n\n\ndef f(x):\n    \"\"\"doc\n    string\"\"\"\n    return x + 1\n\n\nclass C:\n    pass\n# comment\nprint(f(1))\n",
		"a.js": "const a = 1;\n/* c */\nfunction f() {\n  return `t ${a}\n  x`;\n}\nclass K {\n  m() { return 'q'; }\n}\n",
	}
	steps, seeds := 200, uint32(4)
	if testing.Short() || raceEnabled {
		steps, seeds = 60, 2 // the race detector makes lexing ~20x slower
	}
	if os.Getenv("CODEVIM_LONG_TESTS") != "" {
		steps, seeds = 1000, 16
	}
	for seed := uint32(1); seed <= seeds; seed++ {
		rng := seed
		next := func(n int) int {
			rng = rng*1664525 + 1013904223
			return int(rng>>8) % n
		}
		for _, name := range []string{"a.go", "a.py", "a.js"} {
			lang := Detect(name, "")
			h := New(lang)
			full, _ := Tokenize(context.Background(), lang.Lexer, sources[name])
			h.Apply(full, 0, true)
			lines := strings.Split(sources[name], "\n")
			for step := 0; step < steps; step++ {
				// Insert text at a random position, sometimes joining the
				// line with the next one (deleting the line break).
				l := next(len(lines))
				ins := inserts[next(len(inserts))]
				col := next(len(lines[l]) + 1)
				removed := 0
				if !exact && next(4) == 0 && l+1 < len(lines) {
					removed = 1
				}
				changed := lines[l][:col] + ins + lines[l][col:]
				if removed == 1 {
					changed = lines[l][:col] + ins + lines[l+1]
				}
				newLines := strings.Split(changed, "\n")
				var nl []string
				nl = append(nl, lines[:l]...)
				nl = append(nl, newLines...)
				nl = append(nl, lines[l+removed+1:]...)
				lines = nl
				h.Edit(l, removed, len(newLines)-1, func(i int) string { return lines[i] })
				if next(3) == 0 {
					continue // let edits accumulate before re-lexing
				}
				text := strings.Join(lines, "\n")
				got, err := Retokenize(context.Background(), lang.Lexer, text, h.lines, h.dirtyFrom, h.dirtyTo)
				if err != nil {
					t.Fatal(err)
				}
				want, _ := Tokenize(context.Background(), lang.Lexer, text)
				if len(got) != len(want) {
					t.Fatalf("seed %d %s step %d: %d lines, want %d", seed, name, step, len(got), len(want))
				}
				if !exact {
					h.Apply(want, uint64(step), true) // what the idle pass does
					continue
				}
				for i := range want {
					if !slices.Equal(got[i], want[i]) && testing.Verbose() {
						t.Logf("edit: line %d col %d insert %q", l, col, ins)
						for j := max(0, i-14); j < len(lines) && j < i+3; j++ {
							t.Logf("%3d %-24q old=%v got=%v want=%v", j, lines[j], h.lines[j], got[j], want[j])
						}
					}
					if !slices.Equal(got[i], want[i]) {
						t.Fatalf("seed %d %s step %d line %d (%q): got %v want %v (dirty %d-%d)",
							seed, name, step, i, lines[i], got[i], want[i], h.dirtyFrom, h.dirtyTo)
					}
				}
				h.Apply(got, uint64(step), false)
			}
		}
	}
}

func BenchmarkRetokenizeEdit(b *testing.B) {
	src := strings.Repeat("func f(a int) string {\n\t// comment\n\treturn fmt.Sprintf(\"%d\", a+1)\n}\n", 2500)
	lang := Detect("a.go", "")
	full, _ := Tokenize(context.Background(), lang.Lexer, src)
	mid := len(full) / 2
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Retokenize(context.Background(), lang.Lexer, src, full, mid, mid); err != nil {
			b.Fatal(err)
		}
	}
}

// Typing into a real source file: every keystroke's incremental result must
// equal a complete lex, and re-lexing must stay local.
func TestRetokenizeRealFile(t *testing.T) {
	data, err := os.ReadFile("../editor/edit.go")
	if err != nil {
		t.Skip(err)
	}
	lang := Detect("edit.go", "")
	lines := strings.Split(string(data), "\n")
	full, _ := Tokenize(context.Background(), lang.Lexer, string(data))
	h := New(lang)
	h.Apply(full, 0, true)
	typed := "x := foo(bar, 1) + baz"
	if testing.Short() || raceEnabled {
		typed = "x(1)"
	}
	for _, l := range []int{len(lines) / 4, len(lines) / 2, len(lines) - 5} {
		for i, r := range typed {
			col := len(lines[l])
			lines[l] += string(r)
			h.Edit(l, 0, 0, func(k int) string { return lines[k] })
			text := strings.Join(lines, "\n")
			got, err := Retokenize(context.Background(), lang.Lexer, text, h.lines, h.dirtyFrom, h.dirtyTo)
			if err != nil {
				t.Fatal(err)
			}
			want, _ := Tokenize(context.Background(), lang.Lexer, text)
			for k := range want {
				if !slices.Equal(got[k], want[k]) {
					t.Fatalf("line %d after typing %d chars at %d:%d: got %v want %v", k, i+1, l, col, got[k], want[k])
				}
			}
			h.Apply(got, uint64(i), false)
		}
	}
}
