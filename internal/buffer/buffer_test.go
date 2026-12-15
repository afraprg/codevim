package buffer

import (
	"strings"
	"testing"
)

func TestInsertDeleteRoundTrip(t *testing.T) {
	b := New("hello\nworld")
	end := b.Insert(Pos{0, 5}, ", big\nwide")
	if got := b.Text(); got != "hello, big\nwide\nworld" {
		t.Fatalf("insert: %q", got)
	}
	if end != (Pos{1, 4}) {
		t.Fatalf("end = %v", end)
	}
	removed := b.Delete(Pos{0, 5}, end)
	if removed != ", big\nwide" {
		t.Fatalf("removed %q", removed)
	}
	if got := b.Text(); got != "hello\nworld" {
		t.Fatalf("after delete: %q", got)
	}
	if b.Size() != len(b.Text()) {
		t.Fatalf("size %d != %d", b.Size(), len(b.Text()))
	}
}

func TestDeleteAcrossManyLines(t *testing.T) {
	b := New("a\nb\nc\nd\ne")
	b.Delete(Pos{1, 0}, Pos{3, 1})
	if got := b.Text(); got != "a\n\ne" {
		t.Fatalf("got %q", got)
	}
	if b.LineCount() != 3 {
		t.Fatalf("lines = %d", b.LineCount())
	}
}

func TestSliceAndOffsets(t *testing.T) {
	b := New("ab\ncde\nf")
	if s := b.Slice(Pos{0, 1}, Pos{2, 1}); s != "b\ncde\nf" {
		t.Fatalf("slice %q", s)
	}
	for off := 0; off <= len(b.Text()); off++ {
		p := b.PosOf(off)
		if got := b.OffsetOf(p); got != off {
			t.Fatalf("offset %d -> %v -> %d", off, p, got)
		}
	}
}

func TestClampSnapsToRuneBoundary(t *testing.T) {
	b := New("héllo")
	p := b.Clamp(Pos{0, 2}) // inside é (bytes 1..3)
	if p.Col != 1 {
		t.Fatalf("clamp col = %d", p.Col)
	}
	if p := b.Clamp(Pos{5, 0}); p != b.End() {
		t.Fatalf("clamp past end = %v", p)
	}
}

func TestGraphemeBoundaries(t *testing.T) {
	cases := []struct {
		s    string
		cols []int // successive boundaries from 0
	}{
		{"abc", []int{1, 2, 3}},
		{"éx", []int{3, 4}},                        // e + combining acute
		{"👍🏽!", []int{8, 9}},                        // emoji + skin tone
		{"👨‍👩‍👧x", []int{18, 19}},                   // ZWJ family
		{"日本", []int{3, 6}},                         // wide CJK
		{"a\U0001F1EF\U0001F1F5b", []int{1, 9, 10}}, // flag
	}
	for _, c := range cases {
		col := 0
		for _, want := range c.cols {
			next := NextBoundary(c.s, col)
			if next != want {
				t.Fatalf("%q: next(%d) = %d, want %d", c.s, col, next, want)
			}
			if prev := PrevBoundary(c.s, next); prev != col {
				t.Fatalf("%q: prev(%d) = %d, want %d", c.s, next, prev, col)
			}
			col = next
		}
	}
}

func TestVisualColumns(t *testing.T) {
	if w := StringWidth("a\tb", 4); w != 5 {
		t.Fatalf("tab width = %d", w)
	}
	if w := StringWidth("日本", 4); w != 4 {
		t.Fatalf("cjk width = %d", w)
	}
	s := "x日y"
	if c := VisualCol(s, 4, 4); c != 3 {
		t.Fatalf("visual col = %d", c)
	}
	if c := ColForVisual(s, 2, 4); c != 1 { // middle of wide char snaps to its start
		t.Fatalf("col for visual = %d", c)
	}
	if c := ColForVisual(s, 99, 4); c != len(s) {
		t.Fatalf("col past end = %d", c)
	}
}

func TestWords(t *testing.T) {
	s := "  foo_bar.baz(qux)"
	if c := WordRight(s, 0); c != 9 {
		t.Fatalf("word right = %d", c)
	}
	if c := WordLeft(s, 9); c != 2 {
		t.Fatalf("word left = %d", c)
	}
	if st, en, ok := WordAt(s, 4); !ok || s[st:en] != "foo_bar" {
		t.Fatalf("word at = %d %d %v", st, en, ok)
	}
	if _, _, ok := WordAt("  ", 1); ok {
		t.Fatal("expected no word")
	}
}

func TestWrapLine(t *testing.T) {
	s := "the quick brown fox jumps"
	rows := WrapLine(s, 10, 4)
	for i, start := range rows {
		end := len(s)
		if i+1 < len(rows) {
			end = rows[i+1]
		}
		if w := StringWidth(strings.TrimRight(s[start:end], " "), 4); w > 10 {
			t.Fatalf("row %d too wide: %q", i, s[start:end])
		}
	}
	if rows[1] != 10 { // breaks after "the quick "
		t.Fatalf("rows = %v", rows)
	}
	long := strings.Repeat("x", 25)
	if r := WrapLine(long, 10, 4); len(r) != 3 || r[1] != 10 || r[2] != 20 {
		t.Fatalf("hard wrap rows = %v", r)
	}
}

func BenchmarkInsertMiddleLargeBuffer(b *testing.B) {
	buf := New(strings.Repeat("some line of source code\n", 100000))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Insert(Pos{Line: i % 100000, Col: 4}, "x")
	}
}

func BenchmarkInsertLineLargeBuffer(b *testing.B) {
	buf := New(strings.Repeat("some line of source code\n", 100000))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Insert(Pos{50000, 0}, "new\n")
	}
}
