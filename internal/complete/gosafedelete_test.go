package complete

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoSafeDelete(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/m\n\ngo 1.22\n"), 0o644)
	path := filepath.Join(dir, "main.go")
	src := `package main

import (
	"fmt"
	"strings"
)

// Shop sells things.
type Shop struct {
	Name  string
	stock int // how many
	a, b  int
}

func (s *Shop) Total() int { return s.stock }

func (s Shop) Label() string { return strings.ToUpper(s.Name) }

// Unused is never used.
type Unused struct{}

func (Unused) Do() {}

const (
	Small = iota
	Medium
	Large
)

const (
	A = 1
	B
)

func helper() string { return strings.Repeat("x", 2) }

func greet(name string, loud bool) {
	fmt.Println(name)
}

func load() int { return 1 }

func main() {
	s := &Shop{Name: "x"}
	fmt.Println(s.Total(), s.a, Medium)
	n := load()
	v := 3
	greet("a", true)
	greet("b", false)
	_ = s.b
}
`
	os.WriteFile(path, []byte(src), 0o644)
	e := NewGoEngine()
	at := func(s string, n int) int {
		i := -1
		for ; n >= 0; n-- {
			i += 1 + strings.Index(src[i+1:], s)
		}
		return i
	}
	run := func(what string, off int) (DeletePlan, string) {
		t.Helper()
		p, err := e.SafeDelete(context.Background(), GoRequest{Filename: path, Src: src, Offset: off})
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		out := src
		eds := p.Edits[path]
		for i := len(eds) - 1; i >= 0; i-- {
			out = out[:eds[i].Start] + eds[i].New + out[eds[i].End:]
		}
		return p, out
	}
	check := func(what, out string, has, hasnt []string) {
		t.Helper()
		for _, w := range has {
			if !strings.Contains(out, w) {
				t.Errorf("%s: lacks %q:\n%s", what, w, out)
			}
		}
		for _, w := range hasnt {
			if strings.Contains(out, w) {
				t.Errorf("%s: still has %q:\n%s", what, w, out)
			}
		}
	}

	// Unused: nothing to report.
	p, out := run("helper", at("helper", 0))
	if p.Kind != "function" || len(p.Usages) != 0 || len(p.Problems) != 0 {
		t.Errorf("helper: %+v", p)
	}
	check("helper", out, []string{"\"strings\""}, []string{"helper", "func load() int { return 1 }\n\n\nfunc"})

	// Used: the usages and what would break.
	p, _ = run("Total", at("Total", 0))
	if p.Kind != "method" || len(p.Usages) != 1 || p.Usages[0].Line != 44 || !strings.Contains(strings.Join(p.Problems, "\n"), "Total") {
		t.Errorf("Total: %+v", p)
	}

	// A type goes with its methods and comment.
	p, out = run("Unused", at("Unused struct", 0))
	if len(p.Usages) != 0 || strings.Join(p.Also, ",") != "method Do" || len(p.Problems) != 0 {
		t.Errorf("Unused: %+v", p)
	}
	check("Unused", out, nil, []string{"Unused", "Do()"})

	// Fields: a use inside a method counts; one of two names.
	p, _ = run("stock", at("stock", 0))
	if p.Kind != "field" || len(p.Usages) != 1 {
		t.Errorf("stock: %+v", p)
	}
	p, out = run("a", at("a, b", 0))
	check("a", out, []string{"\tb     int\n"}, []string{"a, b"})
	if len(p.Usages) != 1 {
		t.Errorf("a: %+v", p)
	}

	// Constants counted with iota shift; repeated values block it.
	p, out = run("Small", at("Small", 0))
	check("Small", out, []string{"const (\n\tMedium = iota\n"}, nil)
	if !strings.Contains(strings.Join(p.Problems, "\n"), "go down by one") {
		t.Errorf("Small: %q", p.Problems)
	}
	p, out = run("A", at("A = 1", 0))
	check("A", out, []string{"const (\n\tB = 1\n)"}, []string{"A = 1"})
	if len(p.Problems) != 0 {
		t.Errorf("A: %q", p.Problems)
	}

	// Locals: a call in the value still runs.
	_, out = run("n", at("n :=", 0))
	check("n", out, []string{"\tload()\n\tv := 3\n"}, []string{"n :="})
	_, out = run("v", at("v :=", 0))
	check("v", out, []string{"\tn := load()\n\tgreet("}, []string{"v :="})

	// A parameter goes from every call.
	p, out = run("loud", at("loud", 0))
	if p.Kind != "parameter" || len(p.Usages) != 0 || strings.Join(p.Also, ",") != "its argument in 2 calls" {
		t.Errorf("loud: %+v", p)
	}
	check("loud", out, []string{"func greet(name string) {", "\tgreet(\"a\")\n\tgreet(\"b\")\n"}, nil)
	p, _ = run("name", at("name string", 0))
	if len(p.Usages) != 1 {
		t.Errorf("name: %+v", p)
	}

	// Refused.
	for _, c := range []struct{ what, err string }{
		{"main()", "called by Go itself"},
		{"fmt.Println", "Optimize Imports"},
		{"s *Shop) Total", "is the receiver"},
	} {
		_, err := e.SafeDelete(context.Background(), GoRequest{Filename: path, Src: src, Offset: at(c.what, 0)})
		if err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: %v, want %q", c.what, err, c.err)
		}
	}
}
