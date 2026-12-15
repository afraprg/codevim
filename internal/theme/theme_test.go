package theme

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBuiltins(t *testing.T) {
	for _, name := range []string{"midnight", "daylight", "contrast"} {
		th := Builtin(name)
		if th == nil {
			t.Fatalf("missing builtin %s", name)
		}
		for _, role := range []string{"editor", "editor.selection", "status", "syntax.keyword", "syntax.string", "tabs"} {
			if th.Get(role) == (Style{}) {
				t.Errorf("%s: role %s resolves to an empty style", name, role)
			}
		}
	}
}

func TestParentFallback(t *testing.T) {
	th := Builtin("midnight")
	if got, want := th.Get("syntax.keyword.nonexistent"), th.Get("syntax.keyword"); got != want {
		t.Fatalf("fallback to parent role: %+v vs %+v", got, want)
	}
}

func TestParseStyle(t *testing.T) {
	s, err := ParseStyle("fg=#ff0000 bg=blue bold italic")
	if err != nil {
		t.Fatal(err)
	}
	if s.Fg != "#ff0000" || s.Bg != "blue" || !s.Bold || !s.Italic {
		t.Fatalf("%+v", s)
	}
	if _, err := ParseStyle("fg=notacolor"); err == nil {
		t.Fatal("expected error")
	}
}

func TestLoadUserTheme(t *testing.T) {
	dir := t.TempDir()
	err := os.WriteFile(filepath.Join(dir, "mine.toml"), []byte(`
name = "mine"
extends = "daylight"
[colors]
"syntax.keyword" = "fg=#123456 bold"
`), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "broken.toml"), []byte("name = "), 0o644)
	list, errs := LoadAll(dir)
	if len(errs) != 1 {
		t.Fatalf("errors = %v", errs)
	}
	th := Find(list, "mine")
	if th == nil {
		t.Fatal("user theme not loaded")
	}
	if th.Get("syntax.keyword").Fg != "#123456" {
		t.Fatal("override not applied")
	}
	if th.Get("editor") != Builtin("daylight").Get("editor") {
		t.Fatal("extends did not inherit editor colors")
	}
	if Find(list, "midnight") == nil {
		t.Fatal("builtins missing from list")
	}
}
