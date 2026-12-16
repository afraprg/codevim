package complete

import (
	"context"
	"fmt"
	"go/build"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		pattern, label string
		ok             bool
		pos            []int
	}{
		{"new", "NewServeMux", true, []int{0, 1, 2}},
		{"nsm", "NewServeMux", true, []int{0, 3, 8}},
		{"NSM", "NewServeMux", true, []int{0, 3, 8}},
		{"serve", "NewServeMux", true, []int{3, 4, 5, 6, 7}}, // from a word start
		{"mux", "NewServeMux", true, []int{8, 9, 10}},
		{"erve", "NewServeMux", false, nil}, // not from a word start
		{"rs", "read_stream", true, []int{0, 5}},
		{"hs", "HTTPServer", true, []int{0, 4}},
		{"x", "NewServeMux", false, nil},
		{"", "anything", true, nil},
		{"toolong", "tool", false, nil},
	} {
		_, pos, ok := Match(c.pattern, c.label)
		if ok != c.ok || ok && c.pos != nil && !reflect.DeepEqual(pos, c.pos) {
			t.Errorf("Match(%q, %q) = %v %v, want %v %v", c.pattern, c.label, pos, ok, c.pos, c.ok)
		}
	}
}

func TestRankPrefersPrefixesAndBoosts(t *testing.T) {
	items := []Item{
		{Label: "NewServeMux"}, {Label: "newer"}, {Label: "net"}, {Label: "nested", Boost: 40},
		{Label: "new"}, // exactly what was typed: left out
	}
	got := labels(Rank("ne", items, 0))
	if got[0] != "nested" {
		t.Errorf("boost should win: %v", got)
	}
	got = labels(Rank("new", items, 0))
	if !reflect.DeepEqual(got, []string{"newer", "NewServeMux"}) {
		t.Errorf("Rank(new) = %v", got)
	}
	got = labels(Rank("ns", items, 0)) // word starts beat a scattered match, even a boosted one
	if !reflect.DeepEqual(got, []string{"NewServeMux", "nested"}) {
		t.Errorf("Rank(ns) = %v", got)
	}
}

func TestSetKeepsTheRichestItem(t *testing.T) {
	s := NewSet()
	s.Add(Item{Label: "Open", Boost: 20})
	s.Add(Item{Label: "Open", Kind: Function, Params: "(path string)", Boost: 30})
	s.Add(Item{Label: "Open", Boost: 5})
	it := s.Items()
	if len(it) != 1 || it[0].Kind != Function || it[0].Params != "(path string)" || it[0].Boost < 30 {
		t.Fatalf("Set = %+v", it)
	}
}

func TestScanAndWordSet(t *testing.T) {
	w := NewWordSet()
	w.AddLine(`user.name = obj.items[0].count + f().size // x 42 ab`, -1)
	w.AddLine(`user.email = user.name`, len("user.em"))
	if w.Count["user"] != 3 || w.Count["name"] != 2 || w.Count["x"] != 0 || w.Count["42"] != 0 {
		t.Errorf("counts = %v", w.Count)
	}
	if _, ok := w.Count["email"]; ok {
		t.Error("the word at the caret was counted")
	}
	if !reflect.DeepEqual(w.Members["user"], map[string]int{"name": 2}) {
		t.Errorf("members of user = %v", w.Members["user"])
	}
	if w.Members["items"]["count"] != 0 || w.Dotted["count"] != 1 || w.Dotted["size"] != 1 {
		t.Errorf("dotted = %v, members = %v", w.Dotted, w.Members)
	}
}

func TestKeywords(t *testing.T) {
	if k := Keywords("Go"); !contains(k, "func") || !contains(k, "return") {
		t.Errorf("Go keywords = %v", k)
	}
	if k := Keywords("TSX"); !contains(k, "interface") {
		t.Errorf("TSX keywords = %v", k)
	}
	if Keywords("plaintext") != nil {
		t.Error("plain text has keywords")
	}
}

func TestGoEngine(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/m\n\ngo 1.22\n")
	write("types.go", `package m

type base struct{ ID int }

// Store is embedded-aware.
type Store struct {
	base
	Path   string
	hidden bool
}

func (s *Store) Close() error { return nil }
func (Store) Name() string   { return "" }

const Limit = 10
const Mark = '▎'
`)
	main := `package m

import "strings"

func run(limit int) {
	s := &Store{}
	n := 0
	_ = strings.Fields("")
	CURSOR
	later := 1
	_ = later
}
`
	e := NewGoEngine()
	ask := func(text string) GoResult {
		src := strings.Replace(main, "CURSOR", text, 1)
		off := strings.Index(main, "CURSOR") + len(text)
		return e.Complete(context.Background(), GoRequest{Filename: filepath.Join(dir, "main.go"), Src: src, Offset: off})
	}
	byLabel := func(r GoResult) map[string]Item {
		m := map[string]Item{}
		for _, it := range r.Items {
			m[it.Label] = it
		}
		return m
	}

	r := ask("s.")
	if !r.OK || !r.Member {
		t.Fatalf("s. = %+v", r)
	}
	m := byLabel(r)
	for _, want := range []string{"Path", "hidden", "ID", "base", "Close", "Name"} {
		if _, ok := m[want]; !ok {
			t.Errorf("s. lacks %s: %v", want, labels(Rank("", r.Items, 0)))
		}
	}
	if it := m["Close"]; it.Kind != Method || it.Params != "()" || it.Detail != "error" || !it.Call || it.HasParams() {
		t.Errorf("Close = %+v", it)
	}
	if it := m["Path"]; it.Kind != Field || it.Detail != "string" {
		t.Errorf("Path = %+v", it)
	}

	r = ask("strings.Fi")
	m = byLabel(r)
	if it := m["Fields"]; !r.Member || it.Params != "(s string)" || it.Detail != "[]string" || !it.HasParams() {
		t.Errorf("strings.Fields = %+v", it)
	}
	if _, ok := m["explode"]; ok {
		t.Error("unexported names of another package are listed")
	}

	r = ask("li")
	m = byLabel(r)
	if r.Member || !r.OK {
		t.Fatalf("li = %+v", r)
	}
	for _, want := range []string{"limit", "s", "n", "run", "Store", "Limit", "strings", "len", "string"} {
		if _, ok := m[want]; !ok {
			t.Errorf("scope lacks %s", want)
		}
	}
	if _, ok := m["later"]; ok {
		t.Error("a local declared after the caret is listed")
	}
	if m["limit"].Boost <= m["Limit"].Boost || m["Limit"].Boost <= m["len"].Boost {
		t.Errorf("locals, then the package, then builtins: %d %d %d", m["limit"].Boost, m["Limit"].Boost, m["len"].Boost)
	}
	if it := m["Mark"]; it.Detail != "= '▎'" {
		t.Errorf("Mark = %+v", it)
	}
	if it := m["strings"]; it.Kind != Package || it.Detail != "strings" {
		t.Errorf("strings = %+v", it)
	}

	// A sibling file changed in an editor but not saved.
	r = e.Complete(context.Background(), GoRequest{
		Filename: filepath.Join(dir, "main.go"),
		Src:      strings.Replace(main, "CURSOR", "s.", 1),
		Offset:   strings.Index(main, "CURSOR") + 2,
		Overlay:  map[string]string{filepath.Join(dir, "types.go"): "package m\n\ntype Store struct{ Fresh int }\n"},
	})
	if m := byLabel(r); m["Fresh"].Kind != Field || m["Path"].Label != "" {
		t.Errorf("overlay not used: %v", labels(Rank("", r.Items, 0)))
	}
}

func labels(rs []Ranked) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Label)
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, s := range xs {
		if s == x {
			return true
		}
	}
	return false
}

// TestGoEngineAnyOffset asks at every byte of a file, including before the
// package clause and inside strings and comments: no position may panic.
func TestGoEngineAnyOffset(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	src := "// Package a.\npackage a\n\nimport \"fmt\"\n\nfunc f(x int) string {\n\ts := fmt.Sprint(x) // é\n\treturn s + \"ü\"\n}\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewGoEngine()
	e.Warm(context.Background(), path, src)
	for off := 0; off <= len(src); off++ {
		e.Complete(context.Background(), GoRequest{Filename: path, Src: src, Offset: off})
	}
	e.Complete(context.Background(), GoRequest{Filename: path, Src: "", Offset: 0})
	e.Complete(context.Background(), GoRequest{Filename: path, Src: src, Offset: len(src) + 1})
}

func TestGoSignature(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/m\n\ngo 1.22\n"), 0o644)
	path := filepath.Join(dir, "main.go")
	e := NewGoEngine()
	cases := []struct {
		src, call, caret string // call: text ending at the name; caret: text ending at the caret
		want             string
		variadic         bool
	}{
		{"package main\n\nimport \"log\"\n\nfunc main() {\n\tlog.Fatalf(\"bad\", \n}\n", "log.F", `"bad", `, "format string|v ...any", true},
		{"package main\n\nimport \"strings\"\n\nfunc main() {\n\t_ = strings.Repeat(\"a\", 3)\n}\n", "strings.R", `"a"`, "s string|count int", false},
		{"package main\n\nfunc main() {\n\tvar s []int\n\ts = append(s, \n}\n", "= a", "s, ", "slice []T|elems ...T", true},
		{"package main\n\nfunc add(a, b int) (int, error) { return a + b, nil }\n\nfunc main() {\n\tadd(1\n}\n", "\tadd", "add(1", "a int|b int", false},
	}
	for _, c := range cases {
		off := strings.Index(c.src, c.call) + len(c.call) - 1
		caret := strings.Index(c.src, c.caret) + len(c.caret)
		sig, ok := e.Signature(context.Background(), GoRequest{Filename: path, Src: c.src, Offset: off}, caret)
		if !ok || strings.Join(sig.Params, "|") != c.want || sig.Variadic != c.variadic {
			t.Errorf("%q: got %+v %v, want %s", c.call, sig, ok, c.want)
		}
	}
	sig, _ := e.Signature(context.Background(), GoRequest{Filename: path, Src: cases[3].src, Offset: strings.Index(cases[3].src, "\tadd") + 1}, -1)
	if sig.Results != "(int, error)" || sig.Active(5) != -1 || sig.Active(1) != 1 {
		t.Errorf("add: %+v", sig)
	}
}

func TestSplitParams(t *testing.T) {
	got := strings.Join(SplitParams(` a int, f func(x, y int) error, m map[string]int, s = "a,b", t: Dict[str, int] `), "|")
	want := `a int|f func(x, y int) error|m map[string]int|s = "a,b"|t: Dict[str, int]`
	if got != want {
		t.Errorf("got %s", got)
	}
}

func TestGoRename(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	root := t.TempDir()
	write := func(rel, s string) {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o644)
	}
	write("go.mod", "module example.com/shop\n\ngo 1.22\n")
	write("store/store.go", `package store

type Store struct {
	Path  string
	count int
}

func Open(path string) *Store { return &Store{Path: path} }

func (s *Store) Close() error { s.count = 0; return nil }
`)
	write("store/store_test.go", "package store\n\nimport \"testing\"\n\nfunc TestOpen(t *testing.T) { Open(\"x\").Close() }\n")
	main := `package main

import (
	"fmt"

	"example.com/shop/store"
)

func main() {
	s := store.Open("x")
	defer s.Close()
	x := 1
	{
		y := 2
		fmt.Println(x, y, s.Path)
	}
}
`
	write("main.go", main)
	path := filepath.Join(root, "main.go")
	e := NewGoEngine()
	rename := func(at string, n int, to string) (RenamePlan, error) {
		t.Helper()
		off := strings.Index(main, at) + n
		return e.Rename(context.Background(), GoRequest{Filename: path, Src: main, Offset: off}, to)
	}
	where := func(p RenamePlan) []string {
		var out []string
		for _, l := range p.Edits {
			rel, _ := filepath.Rel(root, l.Path)
			out = append(out, fmt.Sprintf("%s:%d", filepath.ToSlash(rel), l.Line+1))
		}
		return out
	}

	p, err := rename("s.Close", 3, "Shutdown")
	if err != nil || len(p.Problems) > 0 {
		t.Fatalf("Close → Shutdown: %v %v", err, p.Problems)
	}
	if got := strings.Join(where(p), " "); got != "main.go:11 store/store.go:10 store/store_test.go:5" {
		t.Errorf("Close edits: %s", got)
	}

	for _, c := range []struct {
		at      string
		n       int
		to      string
		problem string
	}{
		{"s.Path", 3, "count", "count redeclared"},
		{"x := 1", 0, "y", "would refer to another y"},
		{"y := 2", 0, "x", "would refer to the renamed variable"},
		{"store.Open", 7, "open", "main.go:10"},
	} {
		p, err := rename(c.at, c.n, c.to)
		if err != nil || !strings.Contains(strings.Join(p.Problems, "\n"), c.problem) {
			t.Errorf("%s → %s: %v, problems %q, want %q", c.at, c.to, err, p.Problems, c.problem)
		}
	}
	for _, c := range []struct{ at, to, err string }{
		{"fmt.Println", "Print2", "outside this project"},
		{"x := 1", "1x", "not a valid Go name"},
		{"x := 1", "x", "already called x"},
		{"fmt.Println", "Println", ""},
	} {
		_, err := rename(c.at, strings.LastIndex(c.at, ".")+1, c.to)
		if c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s → %s: %v, want %q", c.at, c.to, err, c.err)
		}
	}
}

func TestGoExtract(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/m\n\ngo 1.22\n"), 0o644)
	path := filepath.Join(dir, "shop.go")
	src := `package main

import (
	"fmt"
	str "strings"
)

type Shop struct {
	name  string
	count int
}

func (s *Shop) Report(items []string) (string, error) {
	total := 0
	prefix := "item"
	for _, it := range items {
		total += len(it)
	}
	label := fmt.Sprintf("%s: %d", prefix, total)
	upper := str.ToUpper(label)
	r := str.NewReader(upper)
	s.count++
	if total > 100 {
		return "", fmt.Errorf("too long")
	}
	_ = r
	return upper + s.name, nil
}

func main() {}

func g() int {
	n := 1
	n++
	m := n * 2
	for i := 0; i < 3; i++ {
		if i == n {
			break
		}
	}
	return n + m
}
`
	os.WriteFile(path, []byte(src), 0o644)
	e := NewGoEngine()
	span := func(from, to string) (int, int) {
		s := strings.Index(src, from)
		end := strings.Index(src[s:], to) + s + len(to)
		return s, end
	}
	apply := func(p ExtractPlan) string {
		out := src
		for i := len(p.Edits) - 1; i >= 0; i-- {
			ed := p.Edits[i]
			out = out[:ed.Start] + ed.New + out[ed.End:]
		}
		return out
	}
	cases := []struct {
		from, to, name string
		sig            string
		want           []string // in the edited file
	}{
		{"for _, it", "len(it)\n\t}", "sumLen", "func sumLen(items []string, total int) int",
			[]string{"\ttotal = sumLen(items, total)\n", "func sumLen(items []string, total int) int {\n\tfor _, it := range items {\n\t\ttotal += len(it)\n\t}\n\treturn total\n}"}},
		{"label :=", "ToUpper(label)", "build", "func build(prefix string, total int) string",
			[]string{"\tupper := build(prefix, total)\n\tr :="}},
		{"s.count++", "s.count++", "bump", "func (s *Shop) bump()", []string{"\ts.bump()\n", "func (s *Shop) bump() {\n\ts.count++\n}"}},
		{`fmt.Sprintf("%s`, "total)", "describe", "func describe(prefix string, total int) string",
			[]string{`label := describe(prefix, total)`, "return fmt.Sprintf(\"%s: %d\", prefix, total)"}},
		{"r := str.NewReader", "(upper)", "reader", "func reader(upper string) *str.Reader", []string{"r := reader(upper)"}},
		{"n++", "n * 2", "step", "func step(n int) (int, int)", []string{"\tvar m int\n\tm, n = step(n)\n", "\treturn m, n\n"}},
	}
	for _, c := range cases {
		s, end := span(c.from, c.to)
		req := GoRequest{Filename: path, Src: src}
		p, err := e.Extract(context.Background(), req, s, end, "")
		if err != nil || p.Signature != strings.Replace(c.sig, c.name, "‹name›", 1) {
			t.Errorf("%s: preview %q, %v", c.name, p.Signature, err)
			continue
		}
		p, err = e.Extract(context.Background(), req, s, end, c.name)
		if err != nil || len(p.Problems) > 0 {
			t.Errorf("%s: %v %v", c.name, err, p.Problems)
			continue
		}
		out := apply(p)
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: result lacks %q:\n%s", c.name, w, out)
			}
		}
		if !strings.HasPrefix(out[p.CallAt:], strings.TrimLeft(p.Call[strings.LastIndex(p.Call, "\n")+1:], "\t ")) {
			t.Errorf("%s: CallAt points at %q", c.name, out[p.CallAt:p.CallAt+10])
		}
	}
	for _, c := range []struct{ from, to, name, err string }{
		{"if total > 100", "too long\")\n\t}", "check", "return statement"},
		{"total := 0", "pre", "x", "whole statements"},
		{"for _, it", "len(it)\n\t}", "Shop", "already declares Shop"},
		{"s.count++", "s.count++", "Report", "already has a field or method Report"},
		{"s.count++", "s.count++", "1x", "not a valid Go name"},
		{"break", "break", "stop", "break for a loop outside it"},
	} {
		s, end := span(c.from, c.to)
		_, err := e.Extract(context.Background(), GoRequest{Filename: path, Src: src}, s, end, c.name)
		if err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: %v, want %q", c.from, err, c.err)
		}
	}
}

func TestGoExtractVariable(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/m\n\ngo 1.22\n"), 0o644)
	path := filepath.Join(dir, "h.go")
	src := `package main

import (
	"net/http"
	"strings"
)

func handle(r *http.Request, items []string) int {
	name := strings.ToUpper(r.URL.Path)
	if len(items) > 0 && items[0] == name {
		return len(items) * 2
	}
	total := len(items) * 2
	for i := 0; i < len(items); i++ {
		total += i
	}
	if v := total + 1; v > 3 {
		total = v * 2
	}
	if total > 0 {
		println(total * 3)
		println(name)
	}
	return total + len(items)*2
}
`
	os.WriteFile(path, []byte(src), 0o644)
	e := NewGoEngine()
	req := GoRequest{Filename: path, Src: src}
	at := func(s string, n int) (int, int) {
		i := -1
		for ; n >= 0; n-- {
			i += 1 + strings.Index(src[i+1:], s)
		}
		return i, i + len(s)
	}
	apply := func(p VariablePlan) string {
		out := src
		for i := len(p.Edits) - 1; i >= 0; i-- {
			ed := p.Edits[i]
			out = out[:ed.Start] + ed.New + out[ed.End:]
		}
		return out
	}

	for _, c := range []struct {
		expr string
		n    int
		name string
		occ  int
	}{
		{"strings.ToUpper(r.URL.Path)", 0, "upper", 1},
		{"r.URL.Path", 0, "path", 1},
		{"r.URL", 0, "url", 1},
		{"len(items) * 2", 1, "n", 2},
		{"len(items) * 2", 0, "n", 1}, // in the if's block only
	} {
		s, end := at(c.expr, c.n)
		p, err := e.ExtractVariable(context.Background(), req, s, end, "", false)
		if err != nil || p.Name != c.name || p.Occurrences != c.occ {
			t.Errorf("%s #%d: name %q, %d occurrences, %v; want %q, %d", c.expr, c.n, p.Name, p.Occurrences, err, c.name, c.occ)
		}
	}

	// All occurrences.
	s, end := at("len(items) * 2", 1)
	p, err := e.ExtractVariable(context.Background(), req, s, end, "double", true)
	if err != nil || len(p.Problems) > 0 {
		t.Fatalf("double: %v %v", err, p.Problems)
	}
	out := apply(p)
	for _, w := range []string{"\tdouble := len(items) * 2\n\ttotal := double\n", "return total + double\n"} {
		if !strings.Contains(out, w) {
			t.Errorf("all occurrences: lacks %q:\n%s", w, out)
		}
	}
	if !strings.HasPrefix(out[p.DeclAt:], "double :=") {
		t.Errorf("DeclAt points at %q", out[p.DeclAt:p.DeclAt+10])
	}
	// This one only.
	p, _ = e.ExtractVariable(context.Background(), req, s, end, "double", false)
	if out := apply(p); !strings.Contains(out, "return total + len(items)*2") {
		t.Errorf("one occurrence replaced more:\n%s", out)
	}

	// Refused, with the reason.
	for _, c := range []struct {
		expr string
		n    int
		name string
		err  string
	}{
		{"len(items)", 3, "x", "every iteration"},
		{"items[0] == name", 0, "x", "left side of &&"},
		{"v > 3", 0, "x", "uses v, declared in the same statement"},
		{"r.URL.Path", 0, "name", "already declared in this block"},
		{"Path", 0, "x", "whole selector"},
		{"strings.ToUpper", 0, "x", "whole call"},
		{"total += i", 0, "x", "select a whole expression"},
	} {
		s, end := at(c.expr, c.n)
		_, err := e.ExtractVariable(context.Background(), req, s, end, c.name, false)
		if err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: %v, want %q", c.expr, err, c.err)
		}
	}
	// A name that captures a later use.
	s, end = at("total * 3", 0)
	p, err = e.ExtractVariable(context.Background(), req, s, end, "name", false)
	if err != nil || !strings.Contains(strings.Join(p.Problems, "\n"), "this name would refer to the new variable") {
		t.Errorf("capture: %v %q", err, p.Problems)
	}

	// The choices around the caret.
	off := strings.Index(src, "Path)") + 1
	cs, err := e.Expressions(context.Background(), req, off)
	var texts []string
	for _, c := range cs {
		texts = append(texts, c.Text)
	}
	if err != nil || strings.Join(texts, " | ") != "r.URL.Path | strings.ToUpper(r.URL.Path)" {
		t.Errorf("choices %q %v", texts, err)
	}
}

func TestGoInline(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/m\n\ngo 1.22\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "util"), 0o755)
	utilPath := filepath.Join(dir, "util", "util.go")
	util := `package util

import "strings"

const Prefix = "item-"

const limit = 3

// Label names an item.
func Label(s string) string {
	return Prefix + strings.ToUpper(s)
}

// Clamp keeps n under the limit.
func Clamp(n int) int {
	if n > limit {
		n = limit
	}
	return n
}
`
	os.WriteFile(utilPath, []byte(util), 0o644)
	path := filepath.Join(dir, "main.go")
	src := `package main

import (
	"fmt"

	"example.com/m/util"
)

type Shop struct{ items []string }

func (s *Shop) count() int {
	return len(s.items)
}

func double(n int) int {
	return n * 2
}

func greet(name string) {
	msg := "hi " + name
	fmt.Println(msg)
}

func area(w, h float64) float64 {
	return w * h
}

func sum(xs []int) int {
	t := 0
	for _, x := range xs {
		t += x
	}
	return t
}

func load() []int { return []int{1, 2} }

func early(n int) int {
	if n > 0 {
		return 1
	}
	return 0
}

func main() {
	s := &Shop{}
	total := s.count() + 1
	fmt.Println(total, total*3)
	fmt.Println(double(total + 1))
	msg := "x"
	greet(msg)
	fmt.Println(area(2, 3), util.Label(msg), util.Clamp(total))
	n := 5
	fmt.Println(n / 2 * 1.0)
	fmt.Println(sum(load()), early(n))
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
	apply := func(p InlinePlan, file, text string) string {
		eds := p.Edits[file]
		for i := len(eds) - 1; i >= 0; i-- {
			text = text[:eds[i].Start] + eds[i].New + text[eds[i].End:]
		}
		return text
	}
	run := func(what string, off int, scope InlineScope) (InlinePlan, string) {
		t.Helper()
		p, err := e.Inline(context.Background(), GoRequest{Filename: path, Src: src, Offset: off}, scope)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return p, apply(p, path, src)
	}
	has := func(what, out string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: lacks %q:\n%s", what, w, out)
			}
		}
	}
	hasnt := func(what, out string, bad ...string) {
		t.Helper()
		for _, w := range bad {
			if strings.Contains(out, w) {
				t.Errorf("%s: still has %q:\n%s", what, w, out)
			}
		}
	}

	// A variable: every use, with parentheses where needed.
	p, _ := run("total preview", at("total :=", 0), InlinePreview)
	if p.Kind != "variable" || p.Uses != 4 || p.AtUse || p.Keeps != "" {
		t.Errorf("total preview: %+v", p)
	}
	p, out := run("total", at("total :=", 0), InlineAll)
	has("total", out, "fmt.Println(s.count()+1, (s.count()+1)*3)", "double(s.count() + 1 + 1)", "util.Clamp(s.count()+1))")
	hasnt("total", out, "total")
	if !strings.Contains(strings.Join(p.Problems, "\n"), "would run 4 times") {
		t.Errorf("total: no warning about the call: %q", p.Problems)
	}
	// Only this use.
	p, out = run("total this", at("total*3", 0), InlineThis)
	has("total this", out, "fmt.Println(total, (s.count()+1)*3)", "total := s.count() + 1")
	if len(p.Problems) != 1 || !strings.Contains(p.Problems[0], "2 times") {
		t.Errorf("total this: %q", p.Problems)
	}
	// A constant's type is kept.
	p, out = run("n", at("n / 2", 0), InlineAll)
	has("n", out, "fmt.Println(int(5) / 2 * 1.0)")
	hasnt("n", out, "n := 5")
	if len(p.Problems) > 0 {
		t.Errorf("n: %q", p.Problems)
	}

	// A function with a single return: arguments substituted.
	p, out = run("double", at("double(total", 0), InlineAll)
	has("double", out, "fmt.Println((total + 1) * 2)")
	hasnt("double", out, "func double")
	if len(p.Problems) > 0 || !p.AtUse {
		t.Errorf("double: %+v", p)
	}
	// A method: the receiver is the argument.
	_, out = run("count", at("count()", 1), InlineAll)
	has("count", out, "total := len(s.items) + 1")
	hasnt("count", out, "func (s *Shop) count")
	// Statements: a call statement becomes them, names kept apart.
	p, out = run("greet", at("greet(msg)", 0), InlineAll)
	has("greet", out, "\tmsg := \"x\"\n\tmsg2 := \"hi \" + msg\n\tfmt.Println(msg2)\n")
	if len(p.Problems) > 0 {
		t.Errorf("greet: %q", p.Problems)
	}
	// Untyped constants keep their parameter type.
	p, out = run("area", at("area(2", 0), InlineThis)
	has("area", out, "fmt.Println(float64(2)*float64(3)")
	if len(p.Problems) > 0 {
		t.Errorf("area: %q", p.Problems)
	}

	// Statements before the call's statement; an argument used in a loop
	// is evaluated once, into a variable.
	p, out = run("sum", at("sum(load", 0), InlineAll)
	has("sum", out, "\txs := load()\n\tt := 0\n\tfor _, x := range xs {\n\t\tt += x\n\t}\n\tfmt.Println(t, early(n))\n")
	if len(p.Problems) > 0 {
		t.Errorf("sum: %q", p.Problems)
	}

	// Across packages: names qualified, imports added, the declaration and
	// its now unused import removed.
	p, out = run("Label", at("Label", 0), InlineAll)
	has("Label", out, `util.Prefix+strings.ToUpper(msg)`, "\t\"strings\"\n")
	uout := apply(p, utilPath, util)
	hasnt("Label util", uout, "func Label", "Label names", `"strings"`)
	if len(p.Problems) > 0 {
		t.Errorf("Label: %q", p.Problems)
	}
	// An unexported name cannot be used from another package.
	_, err := e.Inline(context.Background(), GoRequest{Filename: path, Src: src, Offset: at("Clamp", 0)}, InlineAll)
	if err == nil || !strings.Contains(err.Error(), "doesn't export") {
		t.Errorf("Clamp: %v", err)
	}

	// Refused.
	for _, c := range []struct{ what, err string }{
		{"Shop{", "only variables, constants, functions and methods"},
		{"Println", "outside this module"},
		{"items []", "is a field"},
		{"early(n)", "returns from more than one place"},
	} {
		_, err := e.Inline(context.Background(), GoRequest{Filename: path, Src: src, Offset: at(c.what, 0)}, InlinePreview)
		if err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: %v, want %q", c.what, err, c.err)
		}
	}
}

// The other files of the package are kept between requests, without their
// bodies: a change on disk or unsaved text must still be seen.
func TestGoEngineSeesSiblingChanges(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/m\n\ngo 1.22\n")
	write("a.go", "package m\n\nfunc Alpha() int {\n\treturn 1\n}\n")
	main := "package m\n\nfunc run() {\n\tx := \n}\n"
	e := NewGoEngine()
	ask := func(overlay map[string]string) map[string]bool {
		got := map[string]bool{}
		r := e.Complete(context.Background(), GoRequest{Filename: filepath.Join(dir, "main.go"), Src: main,
			Offset: strings.Index(main, "x := ") + len("x := "), Overlay: overlay})
		for _, it := range r.Items {
			got[it.Label] = true
		}
		return got
	}
	if got := ask(nil); !got["Alpha"] {
		t.Fatalf("Alpha missing: %v", got)
	}
	write("a.go", "package m\n\nfunc Alpha() int {\n\treturn 1\n}\n\nfunc Beta(s string) {}\n")
	if got := ask(nil); !got["Alpha"] || !got["Beta"] {
		t.Fatalf("after a.go changed on disk: %v", got)
	}
	if got := ask(map[string]string{filepath.Join(dir, "a.go"): "package m\n\nfunc Gamma() {}\n"}); !got["Gamma"] || got["Beta"] {
		t.Fatalf("with unsaved a.go: %v", got)
	}
	write("b.go", "//go:build never\n\npackage m\n\nfunc Hidden() {}\n")
	if got := ask(nil); got["Hidden"] || !got["Beta"] {
		t.Fatalf("a file out of the build was used: %v", got)
	}
}

// Files past the limit on a package's size are neither parsed nor kept.
func TestGoEngineSiblingLimit(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.go", "package m\n\nfunc Alpha() {}\n")
	write("b.go", "package m\n\nfunc Beta() {}\n"+strings.Repeat("// padding\n", maxPackageBytes/11+1))
	var s siblings
	s.fileSet()
	files := s.files(build.Default, dir, "m", filepath.Join(dir, "main.go"), nil, false)
	if len(files) != 1 {
		t.Fatalf("got %d files, want only a.go", len(files))
	}
	if c := s.parsed[filepath.Join(dir, "b.go")]; c != nil && c.read {
		t.Fatal("b.go, past the limit, was parsed")
	}
}
