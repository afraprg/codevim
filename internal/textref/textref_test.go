package textref

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"codevim/internal/complete"
)

// apply makes edits on src.
func apply(src string, eds []complete.TextEdit) string {
	for i := len(eds) - 1; i >= 0; i-- {
		src = src[:eds[i].Start] + eds[i].New + src[eds[i].End:]
	}
	return src
}

// at is the offset of the n-th (from 0) occurrence of s in src.
func at(t *testing.T, src, s string, n int) int {
	t.Helper()
	i := -1
	for ; n >= 0; n-- {
		j := strings.Index(src[i+1:], s)
		if j < 0 {
			t.Fatalf("%q not found", s)
		}
		i += 1 + j
	}
	return i
}

func req(name, src string, off int) complete.GoRequest {
	return complete.GoRequest{Filename: filepath.Join("/p", name), Src: src, Offset: off}
}

func TestExtractVariable(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		file, src, sel string
		all            bool
		want, name     string
		occ            int
	}{
		{"a.js", "function total(items) {\n  if (items.length > 0) {\n    log(items.length * 2);\n  }\n  return items.length * 2;\n}\n", "items.length * 2", true,
			"function total(items) {\n  const value = items.length * 2;\n  if (items.length > 0) {\n    log(value);\n  }\n  return value;\n}\n", "value", 2},
		{"a.py", "def greet(user):\n    print(\"hi \" + user.get_name())\n    return user.get_name()\n", "user.get_name()", true,
			"def greet(user):\n    name = user.get_name()\n    print(\"hi \" + name)\n    return name\n", "name", 2},
		{"a.java", "class A {\n  int f(List<String> items) {\n    return items.size() + 1;\n  }\n}\n", "items.size()", false,
			"class A {\n  int f(List<String> items) {\n    var size = items.size();\n    return size + 1;\n  }\n}\n", "size", 1},
		{"a.rs", "fn f(v: Vec<i32>) -> i32 {\n    let x = v.len() * 2;\n    x\n}\n", "v.len() * 2", false,
			"fn f(v: Vec<i32>) -> i32 {\n    let value = v.len() * 2;\n    let x = value;\n    x\n}\n", "value", 1},
		{"a.rb", "def f(items)\n  items.each do |i|\n    puts i * 2\n  end\nend\n", "i * 2", false,
			"def f(items)\n  items.each do |i|\n    value = i * 2\n    puts value\n  end\nend\n", "value", 1},
		{"a.c", "int f(int n) {\n    return n * 3 + 1;\n}\n", "n * 3", false,
			"int f(int n) {\n    int value = n * 3;\n    return value + 1;\n}\n", "value", 1},
	} {
		e := New("", nil, nil)
		s := at(t, c.src, c.sel, 0)
		r := req(c.file, c.src, s)
		p, err := e.ExtractVariable(ctx, r, s, s+len(c.sel), "", false)
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		if p.Name != c.name || p.Occurrences != c.occ {
			t.Errorf("%s: suggested %q with %d occurrences, want %q, %d", c.file, p.Name, p.Occurrences, c.name, c.occ)
		}
		p, err = e.ExtractVariable(ctx, r, s, s+len(c.sel), p.Name, c.all)
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		if got := apply(c.src, p.Edits); got != c.want {
			t.Errorf("%s: got\n%s\nwant\n%s", c.file, got, c.want)
		}
		if got := apply(c.src, p.Edits); !strings.HasPrefix(got[p.DeclAt:], p.Name) {
			t.Errorf("%s: DeclAt %d is not on the name", c.file, p.DeclAt)
		}
	}

	// Choices around the caret.
	src := "function f(a) {\n  return g(a.b.c(1) + 2);\n}\n"
	e := New("", nil, nil)
	ch, err := e.Expressions(ctx, req("a.js", src, at(t, src, "c(1)", 0)), at(t, src, "c(1)", 0))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range ch {
		got = append(got, c.Text)
	}
	if strings.Join(got, " | ") != "a.b.c(1) | a.b.c(1) + 2 | g(a.b.c(1) + 2)" {
		t.Errorf("choices: %q", got)
	}

	// Refused.
	for _, c := range []struct{ file, src, sel, err string }{
		{"a.js", "function f(a) { return a + 1; }\n", "a +", "whole expression"},
		{"a.js", "function f(a) { const x = a; }\n", "x", "whole expression"},
		{"a.js", "const r = xs.map(x => x * 2);\n", "x * 2", "declared in the same statement"},
		{"a.java", "class A {\n  int n = 1 + 2;\n}\n", "1 + 2", "inside functions"},
	} {
		s := at(t, c.src, c.sel, 0)
		_, err := New("", nil, nil).ExtractVariable(ctx, req(c.file, c.src, s), s, s+len(c.sel), "v", false)
		if err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s %q: %v, want %q", c.file, c.sel, err, c.err)
		}
	}
}

func TestInline(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		file, src, caret string
		scope            complete.InlineScope
		want             string
		problems         string
	}{
		// Variables.
		{"a.js", "function f(a) {\n  const total = a + 1;\n  log(total * 2);\n  return total;\n}\n", "total =", complete.InlineAll,
			"function f(a) {\n  log((a + 1) * 2);\n  return a + 1;\n}\n", ""},
		{"a.py", "def f(user):\n    name = user.name()\n    print(name)\n    print(name)\n", "name)", complete.InlineThis,
			"def f(user):\n    name = user.name()\n    print(user.name())\n    print(name)\n", ""},
		{"a.py", "def f(user):\n    name = user.name()\n    print(name, name)\n", "name =", complete.InlineAll,
			"def f(user):\n    print(user.name(), user.name())\n", "run 2 times"},
		{"a.java", "class A {\n  int f(int a) {\n    int b = a * 2;\n    return b + b;\n  }\n}\n", "b =", complete.InlineAll,
			"class A {\n  int f(int a) {\n    return a * 2 + a * 2;\n  }\n}\n", ""},
		{"a.rs", "fn f(a: i32) -> i32 {\n    let b = a - 1;\n    b * 2\n}\n", "b * 2", complete.InlineAll,
			"fn f(a: i32) -> i32 {\n    (a - 1) * 2\n}\n", ""},
		{"a.js", "function f(a) {\n  const x = a;\n  return { x, y: 1 };\n}\n", "x =", complete.InlineAll,
			"function f(a) {\n  return { x: a, y: 1 };\n}\n", ""},
		// Functions.
		{"a.js", "function double(n) {\n  return n * 2;\n}\n\nfunction f(a) {\n  return double(a) + double(a + 1);\n}\n", "double(n)", complete.InlineAll,
			"function f(a) {\n  return a * 2 + (a + 1) * 2;\n}\n", ""},
		{"a.py", "def greet(name, loud=False):\n    msg = \"hi \" + name\n    print(msg)\n\n\ndef main():\n    greet(\"ann\")\n    greet(get(), True)\n", "greet(\"ann\")", complete.InlineAll,
			"def main():\n    msg = \"hi \" + \"ann\"\n    print(msg)\n    msg = \"hi \" + get()\n    print(msg)\n", ""},
		{"a.ts", "class Cart {\n  items: string[] = [];\n  count(): number {\n    return this.items.length;\n  }\n}\nfunction f(c: Cart) {\n  return c.count() > 0;\n}\n", "count() > 0", complete.InlineThis,
			"class Cart {\n  items: string[] = [];\n  count(): number {\n    return this.items.length;\n  }\n}\nfunction f(c: Cart) {\n  return c.items.length > 0;\n}\n", ""},
		{"a.rb", "def area(w, h)\n  w * h\nend\n\nputs area(2, 3)\n", "area(2", complete.InlineAll,
			"puts 2 * 3\n", ""},
		{"a.go.kt", "", "", 0, "", ""},
	} {
		if c.src == "" {
			continue
		}
		e := New("", nil, nil)
		off := at(t, c.src, c.caret, 0)
		p, err := e.Inline(ctx, req(c.file, c.src, off), c.scope)
		if err != nil {
			t.Errorf("%s %q: %v", c.file, c.caret, err)
			continue
		}
		got := apply(c.src, p.Edits[filepath.Join("/p", c.file)])
		if got != c.want {
			t.Errorf("%s %q: got\n%s\nwant\n%s", c.file, c.caret, got, c.want)
		}
		if ps := strings.Join(p.Problems, "\n"); c.problems == "" && ps != "" || !strings.Contains(ps, c.problems) {
			t.Errorf("%s %q: problems %q, want %q", c.file, c.caret, p.Problems, c.problems)
		}
	}
	for _, c := range []struct{ file, src, caret, err string }{
		{"a.js", "function f(a) {\n  let x = 1;\n  x = 2;\n  return x;\n}\n", "x = 1", "assigned again"},
		{"a.js", "function f(a) {\n  return a;\n}\n", "a;", "parameter"},
		{"a.js", "function g(n) {\n  if (n) { return 1; }\n  return 2;\n}\ng(1);\n", "g(n)", "returns before its end"},
	} {
		off := at(t, c.src, c.caret, 0)
		_, err := New("", nil, nil).Inline(ctx, req(c.file, c.src, off), complete.InlineAll)
		if err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s %q: %v, want %q", c.file, c.caret, err, c.err)
		}
	}
}

func TestExtractMethod(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		file, src, sel, sig, want string
	}{
		{"a.js", "function report(items) {\n  let total = 0;\n  for (const it of items) {\n    total += it.price;\n  }\n  console.log(total);\n}\n",
			"for (const it of items) {\n    total += it.price;\n  }", "function ‹name›(items, total)",
			"function report(items) {\n  let total = 0;\n  total = sum(items, total);\n  console.log(total);\n}\n\nfunction sum(items, total) {\n  for (const it of items) {\n    total += it.price;\n  }\n  return total;\n}\n"},
		{"a.py", "class Shop:\n    def total(self, items):\n        tax = 0.2\n        net = sum(i.price for i in items)\n        gross = net * (1 + tax)\n        return gross\n",
			"net = sum(i.price for i in items)\n        gross = net * (1 + tax)", "def ‹name›(self, items, tax):",
			"class Shop:\n    def total(self, items):\n        tax = 0.2\n        gross = self.gross(items, tax)\n        return gross\n\n    def gross(self, items, tax):\n        net = sum(i.price for i in items)\n        gross = net * (1 + tax)\n        return gross\n"},
		{"a.java", "class A {\n  int f(int a, String s) {\n    int n = s.length() + a;\n    return n * 2;\n  }\n}\n",
			"s.length() + a", "private Object ‹name›(String s, int a)",
			"class A {\n  int f(int a, String s) {\n    int n = len(s, a);\n    return n * 2;\n  }\n\n  private Object len(String s, int a) {\n    return s.length() + a;\n  }\n}\n"},
		{"a.rs", "fn main() {\n    let a = 2;\n    let b = a * 3;\n    let c = b + 1;\n    println!(\"{}\", c);\n}\n",
			"let b = a * 3;\n    let c = b + 1;", "fn ‹name›(a: _) -> _",
			"fn main() {\n    let a = 2;\n    let c = compute(a);\n    println!(\"{}\", c);\n}\n\nfn compute(a: _) -> _ {\n    let b = a * 3;\n    let c = b + 1;\n    c\n}\n"},
		{"a.rb", "def show(user)\n  name = user.first + \" \" + user.last\n  puts name\nend\n",
			"user.first + \" \" + user.last", "def ‹name›(user)",
			"def show(user)\n  name = full_name(user)\n  puts name\nend\n\ndef full_name(user)\n  user.first + \" \" + user.last\nend\n"},
		{"a.lua", "local function f(x)\n  local y = x * 2\n  print(y)\nend\n",
			"local y = x * 2\n  print(y)", "local function ‹name›(x)",
			"local function show(x)\n  local y = x * 2\n  print(y)\nend\n\nlocal function f(x)\n  show(x)\nend\n"},
		{"a.go.ts", "", "", "", ""},
	} {
		if c.src == "" {
			continue
		}
		e := New("", nil, nil)
		s := at(t, c.src, c.sel, 0)
		r := req(c.file, c.src, s)
		p, err := e.Extract(ctx, r, s, s+len(c.sel), "")
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		if p.Signature != c.sig {
			t.Errorf("%s: signature %q, want %q", c.file, p.Signature, c.sig)
		}
		name := map[string]string{"a.js": "sum", "a.py": "gross", "a.java": "len", "a.rs": "compute", "a.rb": "full_name", "a.lua": "show"}[c.file]
		p, err = e.Extract(ctx, r, s, s+len(c.sel), name)
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		got := apply(c.src, p.Edits)
		if got != c.want {
			t.Errorf("%s: got\n%s\nwant\n%s", c.file, got, c.want)
		}
		if !strings.HasPrefix(got[p.CallAt:], name+"(") {
			t.Errorf("%s: CallAt %d is on %q", c.file, p.CallAt, got[p.CallAt:min(len(got), p.CallAt+10)])
		}
	}
	for _, c := range []struct{ file, src, sel, err string }{
		{"a.js", "function f(a) {\n  if (a) {\n    return 1;\n  }\n  log(a);\n}\n", "if (a) {\n    return 1;\n  }", "returns before its end"},
		{"a.js", "function f(xs) {\n  for (const x of xs) {\n    if (x) break;\n  }\n}\n", "if (x) break;", "loop outside it"},
		{"a.java", "class A {\n  void f() {\n    int a = 1;\n    int b = 2;\n    use(a, b);\n  }\n}\n", "int a = 1;\n    int b = 2;", "return one value"},
	} {
		s := at(t, c.src, c.sel, 0)
		_, err := New("", nil, nil).Extract(ctx, req(c.file, c.src, s), s, s+len(c.sel), "g")
		if err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: %v, want %q", c.file, err, c.err)
		}
	}
}

func TestChangeSignature(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		file, src, caret string
		ch               func(complete.SigInfo) complete.SigChange
		want, problems   string
	}{
		{"a.js", "function greet(name, loud) {\n  say(name, loud);\n}\ngreet(\"ann\", true);\ngreet(\"bob\", false);\n", "greet(\"ann\"",
			func(i complete.SigInfo) complete.SigChange {
				return complete.SigChange{Name: "hello", Params: []complete.SigParam{i.Params[1], {Name: "who", From: 0}, {Name: "times", From: -1, Default: "1"}}}
			},
			"function hello(loud, who, times) {\n  say(who, loud);\n}\nhello(true, \"ann\", 1);\nhello(false, \"bob\", 1);\n", ""},
		{"a.py", "def area(w, h=1):\n    return w * h\n\nprint(area(2), area(w=3, h=4))\n", "area(w",
			func(i complete.SigInfo) complete.SigChange {
				return complete.SigChange{Name: "area", Params: []complete.SigParam{{Name: "width", From: 0}, {Name: "height", From: 1}}}
			},
			"def area(width, height=1):\n    return width * height\n\nprint(area(2), area(width=3, height=4))\n", ""},
		{"a.java", "class A {\n  int add(int a, int b) {\n    return a + b;\n  }\n  void f() { add(1, 2); }\n}\n", "add(int",
			func(i complete.SigInfo) complete.SigChange {
				return complete.SigChange{Name: "add", Params: []complete.SigParam{i.Params[0]}, Results: "long"}
			},
			"class A {\n  long add(int a) {\n    return a + b;\n  }\n  void f() { add(1); }\n}\n", "still uses b"},
		{"a.rs", "fn scale(v: f64, by: f64) -> f64 {\n    v * by\n}\nfn main() { scale(1.0, 2.0); }\n", "scale(v",
			func(i complete.SigInfo) complete.SigChange {
				ps := []complete.SigParam{i.Params[0], i.Params[1], {Name: "round", Type: "bool", From: -1, Default: "false"}}
				return complete.SigChange{Name: "scale", Params: ps, Results: "f64"}
			},
			"fn scale(v: f64, by: f64, round: bool) -> f64 {\n    v * by\n}\nfn main() { scale(1.0, 2.0, false); }\n", ""},
		{"a.swift", "func greet(name: String, times: Int) {\n}\ngreet(name: \"a\", times: 2)\n", "greet(name: S",
			func(i complete.SigInfo) complete.SigChange {
				return complete.SigChange{Name: "greet", Params: []complete.SigParam{i.Params[1], {Name: "who", Type: "String", From: 0}}}
			},
			"func greet(times: Int, who: String) {\n}\ngreet(times: 2, who: \"a\")\n", ""},
	} {
		e := New("", nil, nil)
		off := at(t, c.src, c.caret, 0)
		r := req(c.file, c.src, off)
		info, err := e.FuncSignature(ctx, r)
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		p, err := e.ChangeSignature(ctx, r, c.ch(info))
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		if got := apply(c.src, p.Edits[r.Filename]); got != c.want {
			t.Errorf("%s: got\n%s\nwant\n%s", c.file, got, c.want)
		}
		if ps := strings.Join(p.Problems, "\n"); c.problems == "" && ps != "" || !strings.Contains(ps, c.problems) {
			t.Errorf("%s: problems %q, want %q", c.file, p.Problems, c.problems)
		}
	}
	src := "def total(items, tax: float = 0.2) -> float:\n    pass\n"
	info, err := New("", nil, nil).FuncSignature(ctx, req("a.py", src, 5))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Format("sum", info.Params, info.Results); got != "def sum(items, tax: float) -> float" {
		t.Errorf("format: %q", got)
	}
}

func TestSignatureOrder(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct{ file, src, caret, want string }{
		{"a.py", "def area(w, h=1):\n    return w * h\n", "area(w", "w has no default value, so it can't come after h, which has one"},
		{"a.py", "def f(a, **kw):\n    pass\n", "f(a", "kw takes the remaining keywords, so it must come after a"},
		{"a.rb", "def f(a, &blk)\n  a\nend\n", "f(a", "blk takes the block, so it must stay last"},
		{"a.js", "function f(a, ...rest) {}\n", "f(a", "rest takes the rest of the arguments, so it must stay last"},
	} {
		e := New("", nil, nil)
		r := req(c.file, c.src, at(t, c.src, c.caret, 0))
		info, err := e.FuncSignature(ctx, r)
		if err != nil {
			t.Fatalf("%s: %v", c.file, err)
		}
		ps := []complete.SigParam{info.Params[1], info.Params[0]}
		_, err = e.ChangeSignature(ctx, r, complete.SigChange{Name: info.Name, Params: ps})
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: error %v, want %q", c.file, err, c.want)
		}
	}
}

func TestSafeDelete(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		file, src, caret, kind string
		usages                 int
		also                   string
		want                   string
	}{
		{"a.js", "// helper does things.\nfunction helper(a) {\n  return helper(a - 1);\n}\n\nfunction main() {\n  run();\n}\n", "helper(a)", "function", 0, "",
			"function main() {\n  run();\n}\n"},
		{"a.js", "function used() {}\nused();\n", "used()", "function", 1, "", "used();\n"},
		{"a.py", "class Cart:\n    def add(self, x):\n        self.items.append(x)\n\n    def size(self):\n        return len(self.items)\n\n\ncart = Cart()\n", "size", "method", 0, "",
			"class Cart:\n    def add(self, x):\n        self.items.append(x)\n\n\ncart = Cart()\n"},
		{"a.py", "def f(a, b):\n    return a\n\nf(1, 2)\n", "b)", "parameter", 0, "its argument in 1 call",
			"def f(a):\n    return a\n\nf(1)\n"},
		{"a.ts", "function f() {\n  const n = load();\n  const m = 2;\n  return m;\n}\n", "n =", "variable", 0, "",
			"function f() {\n  load();\n  const m = 2;\n  return m;\n}\n"},
		{"a.rs", "struct Point { x: i32 }\n\nimpl Point {\n    fn new() -> Point { Point { x: 0 } }\n}\n\nfn main() {}\n", "Point {", "struct", 0, "impl Point",
			"fn main() {}\n"},
		{"a.java", "class A {\n  private int count = 0;\n  int get() { return this.count; }\n}\n", "count =", "field", 1, "",
			"class A {\n  int get() { return this.count; }\n}\n"},
	} {
		e := New("", nil, nil)
		off := at(t, c.src, c.caret, 0)
		r := req(c.file, c.src, off)
		p, err := e.SafeDelete(ctx, r)
		if err != nil {
			t.Errorf("%s %q: %v", c.file, c.caret, err)
			continue
		}
		if p.Kind != c.kind || len(p.Usages) != c.usages || strings.Join(p.Also, ",") != c.also || !p.Approx {
			t.Errorf("%s %q: kind %q, %d usages, also %q", c.file, c.caret, p.Kind, len(p.Usages), p.Also)
		}
		if got := apply(c.src, p.Edits[r.Filename]); got != c.want {
			t.Errorf("%s %q: got\n%s\nwant\n%s", c.file, c.caret, got, c.want)
		}
	}
	for _, c := range []struct{ file, src, caret, err string }{
		{"a.py", "class A:\n    def f(self):\n        pass\n", "self)", "receiver"},
		{"a.js", "let a = 1, b = 2;\n", "b =", "declared with others"},
	} {
		off := at(t, c.src, c.caret, 0)
		_, err := New("", nil, nil).SafeDelete(ctx, req(c.file, c.src, off))
		if err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s %q: %v, want %q", c.file, c.caret, err, c.err)
		}
	}
}

// Cases found by running every refactoring over real projects and parsing
// the result.
func TestRealCodeCases(t *testing.T) {
	ctx := context.Background()
	e := New("", nil, nil)

	// A getter is a property, not a function.
	src := "class A {\n  get name () {\n    return 1\n  }\n}\n"
	if _, err := e.FuncSignature(ctx, req("a.js", src, at(t, src, "name ()", 0))); err == nil || !strings.Contains(err.Error(), "getter") {
		t.Errorf("getter: %v", err)
	}

	// this.#run is not run.
	src = "class A {\n  run () {}\n  #run () {}\n  go () { this.#run() }\n}\n"
	if p, err := e.SafeDelete(ctx, req("a.js", src, at(t, src, "run ()", 0))); err != nil || len(p.Usages) != 0 {
		t.Errorf("private name: %v %v", err, p.Usages)
	}

	// A shorthand key inside a call keeps its name.
	src = "function f(r) {\n  const body = r.json()\n  show({ body, x: 1 })\n}\n"
	p, err := e.Inline(ctx, req("a.js", src, at(t, src, "body =", 0)), complete.InlineAll)
	if err != nil || !strings.Contains(apply(src, p.Edits["/p/a.js"]), "show({ body: r.json(), x: 1 })") {
		t.Errorf("shorthand: %v\n%s", err, apply(src, p.Edits["/p/a.js"]))
	}

	// Removing a declaration doesn't join a ( line to the one before.
	src = "function f(a) {\n  const x = a.b()\n  const y = 1\n  ;[1].map(g)\n  const unused = 2\n  ;(a || g)()\n}\n"
	src = strings.Replace(src, "  ;(a", "  (a", 1)
	p, err = e.Inline(ctx, req("a.js", src, at(t, src, "unused", 0)), complete.InlineAll)
	if err != nil || !strings.Contains(apply(src, p.Edits["/p/a.js"]), "  const y = 1\n  ;[1].map(g)\n  ;(a || g)()") {
		t.Errorf("asi: %v\n%s", err, apply(src, p.Edits["/p/a.js"]))
	}

	// A new list inlined twice would be two lists.
	src = "function f() {\n  const xs = []\n  xs.push(1)\n  return xs\n}\n"
	if _, err := e.Inline(ctx, req("a.js", src, at(t, src, "xs =", 0)), complete.InlineAll); err == nil || !strings.Contains(err.Error(), "new list") {
		t.Errorf("fresh value: %v", err)
	}

	// The x in of for (x in list) isn't an expression.
	src = "for item in items:\n    print(item)\n"
	if cs, _ := e.Expressions(ctx, req("a.py", src, 0), at(t, src, "item in", 0)); len(cs) != 0 {
		t.Errorf("for target offered: %v", cs)
	}

	// Python can't leave a block empty.
	src = "def f(a):\n    if a:\n        b = a\n    return 1\n"
	p, err = e.Inline(ctx, req("a.py", src, at(t, src, "b =", 0)), complete.InlineAll)
	if err != nil || apply(src, p.Edits["/p/a.py"]) != "def f(a):\n    if a:\n        pass\n    return 1\n" {
		t.Errorf("pass: %v\n%s", err, apply(src, p.Edits["/p/a.py"]))
	}

	// Ruby: return if is a modifier; heredocs are one string; keyword
	// parameters have names; a block parameter isn't returned.
	src = "class K\n  def a(deps, opt: 1)\n    return if deps.empty?\n\n    puts <<~EOS\n      Usage: #{deps}\n    EOS\n    keys = deps.sort_by do |key|\n      key.size\n    end\n    keys\n  end\nend\n"
	f, _ := Parse("/p/a.rb", src, "")
	var got []string
	for _, b := range f.all {
		if b.kind == bFunc {
			for _, s := range f.stmts(b) {
				got = append(got, strings.Fields(src[f.start(s):f.end(s)])[0])
			}
			for _, p := range f.params(b) {
				got = append(got, p.name+"="+p.def)
			}
		}
	}
	if strings.Join(got, " ") != "return puts keys keys deps= opt=1" {
		t.Errorf("ruby statements: %q", got)
	}
	ep, err := e.Extract(ctx, req("a.rb", src, 0), at(t, src, "keys = deps", 0), at(t, src, "    end\n    keys\n", 0)+7, "sorted")
	if err != nil || !strings.Contains(apply(src, ep.Edits), "    keys = sorted(deps)\n") {
		t.Errorf("block parameter returned: %v\n%s", err, apply(src, ep.Edits))
	}
}
