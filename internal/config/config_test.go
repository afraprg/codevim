package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultsWhenMissing(t *testing.T) {
	cfg, w, err := Load(filepath.Join(t.TempDir(), "nope.toml"))
	if err != nil || len(w) != 0 {
		t.Fatal(err, w)
	}
	if cfg.Editor.TabWidth != 4 || !cfg.Editor.AutoIndent || cfg.Appearance.Theme != "midnight" {
		t.Fatalf("unexpected defaults %+v", cfg)
	}
}

func TestParseOverridesAndWarnings(t *testing.T) {
	cfg, w, err := Parse(`
[editor]
tab_width = 2
word_wrap = true
bogus = 1

[appearance]
theme = "daylight"
`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Editor.TabWidth != 2 || !cfg.Editor.WordWrap || cfg.Appearance.Theme != "daylight" {
		t.Fatalf("overrides not applied: %+v", cfg.Editor)
	}
	if !cfg.Editor.AutoIndent {
		t.Fatal("unspecified keys must keep defaults")
	}
	if len(w) != 1 || !strings.Contains(w[0], "bogus") {
		t.Fatalf("warnings = %v", w)
	}
}

func TestValidateClamps(t *testing.T) {
	cfg, w, err := Parse("[editor]\ntab_width = 99\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(w) == 0 || cfg.Editor.TabWidth < 1 || cfg.Editor.TabWidth > 16 {
		t.Fatalf("tab width %d not validated (warnings %v)", cfg.Editor.TabWidth, w)
	}
}

func TestSyntaxError(t *testing.T) {
	if _, _, err := Parse("[editor\n"); err == nil {
		t.Fatal("expected a parse error")
	}
}

func TestTemplatesParse(t *testing.T) {
	if _, w, err := Parse(Template); err != nil || len(w) != 0 {
		t.Fatalf("config template: %v %v", err, w)
	}
}

func TestEnsureFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "config.toml")
	if err := EnsureFile(p, "x = 1\n"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EnsureFile(p, "x = 1\n"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(p)
	if string(data) != "mine\n" {
		t.Fatal("EnsureFile overwrote an existing file")
	}
}

func TestDirOverride(t *testing.T) {
	t.Setenv("CODEVIM_CONFIG_DIR", "/tmp/cv-test")
	if Dir() != "/tmp/cv-test" {
		t.Fatalf("Dir() = %s", Dir())
	}
}
