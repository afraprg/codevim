package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func goSource(lines int) string {
	var b strings.Builder
	b.WriteString("package main\n\nimport \"fmt\"\n\n")
	for b.Len() < lines*30 {
		b.WriteString("// compute returns a value.\nfunc compute(a, b int) (int, error) {\n\tif a > b {\n\t\treturn a - b, nil\n\t}\n\ts := fmt.Sprintf(\"%d-%d\", a, b)\n\t_ = s\n\treturn b - a, nil\n}\n\n")
	}
	return b.String()
}

// newBenchApp builds an App without running the event loop, so the
// benchmark drives it synchronously.
func newBenchApp(b *testing.B, w, h int, content string) *App {
	b.Helper()
	root := b.TempDir()
	p := filepath.Join(root, "main.go")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		b.Fatal(err)
	}
	s := tcell.NewSimulationScreen("UTF-8")
	a, err := New(Options{Root: root, Files: []FileArg{{Path: p}}, NoSession: true, Screen: s,
		ConfigDir: b.TempDir(), StateDir: b.TempDir(), GOOS: "linux"})
	if err != nil {
		b.Fatal(err)
	}
	s.SetSize(w, h)
	b.Cleanup(func() { a.shutdown() })
	return a
}

// BenchmarkStartup measures New + the first frame for a 10k-line file.
func BenchmarkStartup(b *testing.B) {
	content := goSource(10000)
	root := b.TempDir()
	p := filepath.Join(root, "main.go")
	os.WriteFile(p, []byte(content), 0o644)
	cfg, state := b.TempDir(), b.TempDir()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := tcell.NewSimulationScreen("UTF-8")
		a, err := New(Options{Root: root, Files: []FileArg{{Path: p}}, NoSession: true, Screen: s,
			ConfigDir: cfg, StateDir: state, GOOS: "linux"})
		if err != nil {
			b.Fatal(err)
		}
		s.SetSize(200, 60)
		a.draw()
		b.StopTimer()
		a.shutdown()
		b.StartTimer()
	}
}

// BenchmarkRenderFrame renders a full 200x60 frame of highlighted Go code.
func BenchmarkRenderFrame(b *testing.B) {
	a := newBenchApp(b, 200, 60, goSource(10000))
	ds := a.activeTab().ds
	lines, _ := tokenizeNow(ds)
	ds.hl.Apply(lines, ds.doc.Version(), true)
	a.draw()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.draw()
	}
}

// BenchmarkScroll scrolls one page per frame through a 100k-line file.
func BenchmarkScroll(b *testing.B) {
	a := newBenchApp(b, 200, 60, goSource(100000))
	v := a.activeView()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		v.PageDown(false)
		if v.Primary().Pos.Line >= v.Doc.LineCount()-1 {
			v.DocStart(false)
		}
		a.draw()
	}
}

// BenchmarkKeystroke is the full path of one typed character in a 100k-line
// document: key decoding, keymap, edit, highlighter update and a frame.
func BenchmarkKeystroke(b *testing.B) {
	a := newBenchApp(b, 200, 60, goSource(100000))
	v := a.activeView()
	v.GoTo(50000, 0)
	ev := tcell.NewEventKey(tcell.KeyRune, 'x', 0)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.handleKey(ev)
		a.draw()
	}
}

func tokenizeNow(ds *docState) ([][]syntaxSpan, error) {
	return syntaxTokenize(ds)
}
