package search

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"

	"codevim/internal/workspace"
)

func TestFuzzyScore(t *testing.T) {
	if _, _, ok := Score("xyz", "main.go"); ok {
		t.Fatal("unexpected match")
	}
	_, pos, ok := Score("mgo", "main.go")
	if !ok || len(pos) != 3 {
		t.Fatalf("positions %v", pos)
	}
	// Basename and boundary matches beat scattered ones.
	a, _, _ := Score("hand", "internal/server/handler.go")
	b, _, _ := Score("hand", "h/a/n/d/zzz.go")
	if a <= b {
		t.Fatalf("basename match %d should beat scattered %d", a, b)
	}
	// Smart case.
	if _, _, ok := Score("Main", "main.go"); ok {
		t.Fatal("upper-case pattern must be case-sensitive")
	}
	if _, _, ok := Score("main", "MAIN.go"); !ok {
		t.Fatal("lower-case pattern must be case-insensitive")
	}
}

func TestRankOrderAndBoost(t *testing.T) {
	c := []string{"docs/readme.md", "cmd/app/main.go", "internal/main_test.go", "main.go"}
	ms := Rank("main", c, 0, nil)
	if len(ms) != 3 || c[ms[0].Index] != "main.go" {
		t.Fatalf("rank: %+v", ms)
	}
	ms = Rank("main", c, 0, func(i int) int {
		if i == 2 {
			return 1000
		}
		return 0
	})
	if c[ms[0].Index] != "internal/main_test.go" {
		t.Fatal("boost ignored")
	}
	ms = Rank("", c, 2, nil)
	if len(ms) != 2 {
		t.Fatal("limit ignored")
	}
}

func TestRankLarge(t *testing.T) {
	var c []string
	for i := 0; i < 50000; i++ {
		c = append(c, fmt.Sprintf("pkg%d/file%d.go", i%100, i))
	}
	ms := Rank("file4999", c, 10, nil)
	if len(ms) == 0 || c[ms[0].Index] != "pkg99/file4999.go" {
		t.Fatalf("got %v", ms)
	}
}

func project(t testing.TB) string {
	root := t.TempDir()
	w := func(p, s string) {
		p = filepath.Join(root, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o644)
	}
	w("a.go", "package a\n// TODO fix\nvar todo = 1\n")
	w("sub/b.go", "package b\nfunc TODO() {}\n")
	w("vendor/c.go", "TODO vendored\n")
	w("bin.dat", "TODO\x00binary")
	w(".gitignore", "vendor/\n")
	return root
}

func collect(t *testing.T, fn func(emit func([]Hit) bool) error) []Hit {
	t.Helper()
	var mu sync.Mutex
	var all []Hit
	if err := fn(func(h []Hit) bool {
		mu.Lock()
		all = append(all, h...)
		mu.Unlock()
		return true
	}); err != nil {
		t.Fatal(err)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Rel != all[j].Rel {
			return all[i].Rel < all[j].Rel
		}
		return all[i].Line < all[j].Line
	})
	return all
}

func TestListFilesAndNativeSearch(t *testing.T) {
	root := project(t)
	files, err := ListFiles(context.Background(), root, workspace.NewIgnorer(root, true), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f == "vendor/c.go" {
			t.Fatal("ignored file listed")
		}
	}
	hits := collect(t, func(emit func([]Hit) bool) error {
		return SearchNative(context.Background(), root, files, Query{Pattern: "TODO", CaseSensitive: true}, emit)
	})
	if len(hits) != 2 || hits[0].Rel != "a.go" || hits[0].Line != 1 || hits[0].Col != 3 || hits[1].Rel != "sub/b.go" {
		t.Fatalf("hits = %+v", hits)
	}
	hits = collect(t, func(emit func([]Hit) bool) error {
		return SearchNative(context.Background(), root, files, Query{Pattern: "todo"}, emit)
	})
	if len(hits) != 3 {
		t.Fatalf("case-insensitive hits = %d", len(hits))
	}
	hits = collect(t, func(emit func([]Hit) bool) error {
		return SearchNative(context.Background(), root, files, Query{Pattern: "todo", WholeWord: true, CaseSensitive: true}, emit)
	})
	if len(hits) != 1 || hits[0].Line != 2 {
		t.Fatalf("whole word hits = %+v", hits)
	}
	hits = collect(t, func(emit func([]Hit) bool) error {
		return SearchNative(context.Background(), root, files, Query{Pattern: `func \w+\(`, Regex: true}, emit)
	})
	if len(hits) != 1 || hits[0].MatchEnd-hits[0].MatchStart != len("func TODO(") {
		t.Fatalf("regex hits = %+v", hits)
	}
	hits = collect(t, func(emit func([]Hit) bool) error {
		return SearchNative(context.Background(), root, files, Query{Pattern: "todo", MaxResults: 1}, emit)
	})
	if len(hits) != 1 {
		t.Fatalf("max results: %d", len(hits))
	}
	if _, err := (Query{Pattern: "(", Regex: true}).Compile(); err == nil {
		t.Fatal("invalid regex accepted")
	}
}

func TestNativeSearchCancel(t *testing.T) {
	root := project(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n := 0
	err := SearchNative(ctx, root, []string{"a.go", "sub/b.go"}, Query{Pattern: "TODO"}, func(h []Hit) bool { n += len(h); return true })
	if err != nil || n != 0 {
		t.Fatalf("cancelled search returned %d hits, err %v", n, err)
	}
}

func TestRipgrep(t *testing.T) {
	rg := RipgrepPath()
	if rg == "" {
		t.Skip("ripgrep not installed")
	}
	root := project(t)
	hits := collect(t, func(emit func([]Hit) bool) error {
		return SearchRipgrep(context.Background(), rg, root, Query{Pattern: "TODO", CaseSensitive: true, RespectGitignore: true}, emit)
	})
	if len(hits) != 2 || hits[0].Rel != "a.go" || hits[0].Col != 3 {
		t.Fatalf("rg hits = %+v", hits)
	}
}

func TestParseRipgrepLine(t *testing.T) {
	re, _ := Query{Pattern: "foo"}.Compile()
	h, ok := parseRipgrepLine("/r", []byte("dir/x.go\x0012:5:  a foo b"), re, false)
	if !ok || h.Rel != "dir/x.go" || h.Line != 11 || h.Col != 4 || h.Text[h.MatchStart:h.MatchEnd] != "foo" {
		t.Fatalf("%+v %v", h, ok)
	}
}

func BenchmarkProjectSearch(b *testing.B) {
	root := b.TempDir()
	line := "the quick brown fox jumps over the lazy dog 0123456789\n"
	content := ""
	for i := 0; i < 200; i++ {
		content += line
	}
	content += "needle here\n"
	var files []string
	for i := 0; i < 5000; i++ {
		rel := fmt.Sprintf("d%02d/f%04d.txt", i%50, i)
		p := filepath.Join(root, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o644)
		files = append(files, rel)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var mu sync.Mutex
		n := 0
		SearchNative(context.Background(), root, files, Query{Pattern: "needle"}, func(h []Hit) bool {
			mu.Lock()
			n += len(h)
			mu.Unlock()
			return true
		})
		if n != 5000 {
			b.Fatalf("hits %d", n)
		}
	}
}

func BenchmarkFuzzyRank(b *testing.B) {
	var c []string
	for i := 0; i < 50000; i++ {
		c = append(c, fmt.Sprintf("internal/pkg%d/sub%d/file_name_%d.go", i%100, i%7, i))
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Rank("pkgsubfile12", c, 200, nil)
	}
}

// The prefilter must never rule out a file the regexp matches.
func TestPrefilterAgreesWithRegexp(t *testing.T) {
	texts := []string{
		"", "plain text", "ListenAndServe(addr)", "LISTENANDSERVE", "listen and serve",
		"Kelvin", "kelvin", "KELVIN", "claſſ", "class", "CLASS",
		"café CAFÉ", "über", "ÜBER", "x\x00y",
	}
	patterns := []string{"listenandserve", "ListenAndServe", "kelvin", "Kelvin", "class", "CLASS",
		"café", "über", "e", "", "a.b"}
	for _, text := range texts {
		for _, p := range patterns {
			for _, cs := range []bool{false, true} {
				for _, rx := range []bool{false, true} {
					q := Query{Pattern: p, CaseSensitive: cs, Regex: rx}
					re, err := q.Compile()
					if err != nil {
						t.Fatal(err)
					}
					if newPrefilter(q).skip([]byte(text)) && re.MatchString(text) {
						t.Errorf("%+v skipped %q, which matches", q, text)
					}
				}
			}
		}
	}
	// It does rule out files without the text.
	if !newPrefilter(Query{Pattern: "Serve"}).skip([]byte("nothing here")) {
		t.Error("the prefilter kept a file without the text")
	}
}
