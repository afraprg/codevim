package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseArgs(t *testing.T) {
	cwd := t.TempDir()
	os.WriteFile(filepath.Join(cwd, "main.go"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(cwd, "odd:1"), []byte("x"), 0o644) // a real file whose name has a colon
	os.Mkdir(filepath.Join(cwd, "proj"), 0o755)
	outside := t.TempDir()

	c, err := parseArgs(nil, cwd, os.Stat)
	if err != nil || c.root != cwd || len(c.files) != 0 {
		t.Fatal(c, err)
	}
	c, _ = parseArgs([]string{"main.go:42:10"}, cwd, os.Stat)
	if f := c.files[0]; f.Path != filepath.Join(cwd, "main.go") || f.Line != 42 || f.Col != 10 || c.root != cwd {
		t.Fatalf("%+v root=%s", f, c.root)
	}
	c, _ = parseArgs([]string{"main.go:7"}, cwd, os.Stat)
	if f := c.files[0]; f.Line != 7 || f.Col != 0 {
		t.Fatalf("%+v", f)
	}
	c, _ = parseArgs([]string{"odd:1"}, cwd, os.Stat)
	if f := c.files[0]; f.Path != filepath.Join(cwd, "odd:1") || f.Line != 0 {
		t.Fatalf("existing file with colon: %+v", f)
	}
	c, _ = parseArgs([]string{"proj"}, cwd, os.Stat)
	if c.root != filepath.Join(cwd, "proj") || len(c.files) != 0 {
		t.Fatalf("dir root %s", c.root)
	}
	c, _ = parseArgs([]string{"."}, cwd, os.Stat)
	if c.root != cwd {
		t.Fatalf(". root %s", c.root)
	}
	c, _ = parseArgs([]string{"a.go", "b.go", "-n"}, cwd, os.Stat)
	if len(c.files) != 2 || !c.noSession {
		t.Fatalf("%+v", c)
	}
	c, _ = parseArgs([]string{filepath.Join(outside, "x.go")}, cwd, os.Stat)
	if c.root != outside {
		t.Fatalf("outside file root %s", c.root)
	}
	c, _ = parseArgs([]string{"--", "-weird"}, cwd, os.Stat)
	if len(c.files) != 1 || filepath.Base(c.files[0].Path) != "-weird" {
		t.Fatalf("%+v", c.files)
	}
	for _, bad := range [][]string{{"--nope"}, {"main.go:0"}, {":5"}} {
		if _, err := parseArgs(bad, cwd, os.Stat); err == nil {
			t.Errorf("%v: expected error", bad)
		}
	}
	c, _ = parseArgs([]string{"--version", "-h"}, cwd, os.Stat)
	if !c.version || !c.help {
		t.Fatal("flags")
	}
}
