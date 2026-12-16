package complete

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoChangeSignature(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/m\n\ngo 1.22\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "shop"), 0o755)
	shopPath := filepath.Join(dir, "shop", "shop.go")
	shop := `package shop

import "fmt"

// Price formats a price.
func Price(name string, cents int, tags ...string) string {
	return fmt.Sprint(name, cents, tags)
}

type Cart struct{ items []string }

func (c *Cart) Add(item string, n int) {
	for i := 0; i < n; i++ {
		c.items = append(c.items, item)
	}
}
`
	os.WriteFile(shopPath, []byte(shop), 0o644)
	path := filepath.Join(dir, "main.go")
	src := `package main

import (
	"fmt"

	"example.com/m/shop"
)

func load() int { return 3 }

func main() {
	fmt.Println(shop.Price("tea", 250), shop.Price("pot", load(), "big", "blue"))
	tags := []string{"x"}
	fmt.Println(shop.Price("cup", 100, tags...))
	c := &shop.Cart{}
	c.Add("tea", 2)
	(*shop.Cart).Add(c, "pot", 1)
	f := shop.Price
	_ = f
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
	apply := func(p EditPlan, file, text string) string {
		eds := p.Edits[file]
		for i := len(eds) - 1; i >= 0; i-- {
			text = text[:eds[i].Start] + eds[i].New + text[eds[i].End:]
		}
		return text
	}
	has := func(what, out string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: lacks %q:\n%s", what, w, out)
			}
		}
	}
	req := func(off int) GoRequest { return GoRequest{Filename: path, Src: src, Offset: off} }

	info, err := e.FuncSignature(context.Background(), req(at("Price", 0)))
	if err != nil {
		t.Fatal(err)
	}
	if info.Kind != "function" || info.Name != "Price" || info.Calls != 3 || info.Values != 1 || info.Results != "string" ||
		len(info.Params) != 3 || info.Params[2] != (SigParam{Name: "tags", Type: "...string", From: 2}) {
		t.Fatalf("info %+v", info)
	}

	// Rename, reorder, rename a parameter, add one, keep the variadic last.
	ch := SigChange{Name: "Format", Results: "string", Params: []SigParam{
		{Name: "amount", Type: "int", From: 1},
		{Name: "name", Type: "string", From: 0},
		{Name: "currency", Type: "string", From: -1, Default: `"EUR"`},
		{Name: "tags", Type: "...string", From: 2},
	}}
	p, err := e.ChangeSignature(context.Background(), req(at("Price", 0)), ch)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Problems) > 0 {
		t.Errorf("problems: %q", p.Problems)
	}
	out := apply(p, path, src)
	has("calls", out,
		`fmt.Println(shop.Format(250, "tea", "EUR"), shop.Format(load(), "pot", "EUR", "big", "blue"))`,
		`shop.Format(100, "cup", "EUR", tags...)`, "f := shop.Format")
	sout := apply(p, shopPath, shop)
	has("declaration", sout, "// Price formats a price.\nfunc Format(amount int, name, currency string, tags ...string) string {",
		"return fmt.Sprint(name, amount, tags)")

	// A method: remove a parameter, through a method expression too.
	p, err = e.ChangeSignature(context.Background(), req(at("Add", 0)), SigChange{Name: "Add", Params: []SigParam{
		{Name: "item", Type: "string", From: 0},
	}})
	if err != nil {
		t.Fatal(err)
	}
	has("method calls", apply(p, path, src), `c.Add("tea")`, `(*shop.Cart).Add(c, "pot")`)
	if !strings.Contains(strings.Join(p.Problems, "\n"), "the body still uses n, which is removed") {
		t.Errorf("method: %q", p.Problems)
	}

	// Dropping an argument with calls is a problem.
	p, err = e.ChangeSignature(context.Background(), req(at("Price", 0)), SigChange{Name: "Price", Results: "string", Params: []SigParam{
		{Name: "name", Type: "string", From: 0},
		{Name: "tags", Type: "...string", From: 2},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(p.Problems, "\n"), "the argument load() has calls") {
		t.Errorf("dropped call: %q", p.Problems)
	}

	// Refused.
	for _, c := range []struct {
		ch  SigChange
		err string
	}{
		{SigChange{Name: "1x"}, "not a valid Go name"},
		{SigChange{Name: "Price", Params: []SigParam{{Name: "x", Type: "int", From: -1}}}, "default value"},
		{SigChange{Name: "Price", Params: []SigParam{{Name: "tags", Type: "...string", From: 2}, {Name: "name", Type: "string", From: 0}}}, "only the last parameter can be variadic"},
		{SigChange{Name: "Price", Params: []SigParam{{Name: "a", Type: "int(", From: 0}}}, "not a Go type"},
		{SigChange{Name: "Price", Params: []SigParam{{Name: "a", Type: "int", From: 0}, {Type: "int", From: 1}}}, "every parameter has a name or none"},
	} {
		_, err := e.ChangeSignature(context.Background(), req(at("Price", 0)), c.ch)
		if err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%+v: %v, want %q", c.ch, err, c.err)
		}
	}
	if _, err := e.FuncSignature(context.Background(), req(at("Println", 0))); err == nil || !strings.Contains(err.Error(), "outside this module") {
		t.Errorf("Println: %v", err)
	}
}
