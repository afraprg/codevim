package workspace

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMove(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "a.go"), "A")
	write(t, filepath.Join(d, "dir", "x", "y.go"), "Y")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)

	p, err := Move(filepath.Join(d, "a.go"), filepath.Join(d, "dst"))
	if err != nil || p != filepath.Join(d, "dst", "a.go") || read(t, p) != "A" {
		t.Fatalf("move file: %q %v", p, err)
	}
	if _, err := os.Stat(filepath.Join(d, "a.go")); err == nil {
		t.Fatal("source still there")
	}
	if p, err = Move(filepath.Join(d, "dir"), filepath.Join(d, "dst")); err != nil || read(t, filepath.Join(p, "x", "y.go")) != "Y" {
		t.Fatalf("move folder: %v", err)
	}
	// Refusals.
	write(t, filepath.Join(d, "a.go"), "other")
	if _, err := Move(filepath.Join(d, "a.go"), filepath.Join(d, "dst")); err == nil {
		t.Error("overwrote an existing file")
	}
	if read(t, filepath.Join(d, "dst", "a.go")) != "A" {
		t.Error("existing file changed")
	}
	if _, err := Move(filepath.Join(d, "dst"), filepath.Join(d, "dst", "dir")); err == nil {
		t.Error("moved a folder into its own child")
	}
	if _, err := Move(filepath.Join(d, "dst"), filepath.Join(d, "dst")); err == nil {
		t.Error("moved a folder into itself")
	}
	if err := CanMove(filepath.Join(d, "a.go"), d); err == nil {
		t.Error("move into the same folder allowed")
	}
	// A sibling whose name shares a prefix is not "inside".
	os.Mkdir(filepath.Join(d, "dst2"), 0o755)
	if _, err := Move(filepath.Join(d, "dst2"), filepath.Join(d, "dst")); err != nil {
		t.Errorf("dst2 into dst: %v", err)
	}
}

func TestCopy(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "a.go"), "A")
	write(t, filepath.Join(d, ".env"), "E")
	write(t, filepath.Join(d, "tree", "sub", "f.txt"), "F")
	if runtime.GOOS != "windows" {
		os.Chmod(filepath.Join(d, "a.go"), 0o755)
		os.Symlink("sub/f.txt", filepath.Join(d, "tree", "link"))
	}
	cases := []struct{ src, want string }{
		{"a.go", "a copy.go"},
		{"a.go", "a copy 2.go"},
		{".env", ".env copy"},
		{"tree", "tree copy"},
	}
	for _, c := range cases {
		p, err := Copy(filepath.Join(d, c.src), d)
		if err != nil || filepath.Base(p) != c.want {
			t.Errorf("copy %s: %q %v, want %s", c.src, p, err, c.want)
		}
	}
	if read(t, filepath.Join(d, "tree copy", "sub", "f.txt")) != "F" {
		t.Error("folder contents not copied")
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(filepath.Join(d, "a copy.go")); fi.Mode().Perm() != 0o755 {
			t.Errorf("mode %v", fi.Mode())
		}
		if l, err := os.Readlink(filepath.Join(d, "tree copy", "link")); err != nil || l != "sub/f.txt" {
			t.Errorf("symlink copied as %q %v", l, err)
		}
	}
	os.Mkdir(filepath.Join(d, "other"), 0o755)
	if p, err := Copy(filepath.Join(d, "a.go"), filepath.Join(d, "other")); err != nil || filepath.Base(p) != "a.go" {
		t.Errorf("copy to another folder: %q %v", p, err)
	}
	if _, err := Copy(filepath.Join(d, "tree"), filepath.Join(d, "tree", "sub")); err == nil {
		t.Error("copied a folder into itself")
	}
}

func TestMovePathAndFirstMissing(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "a.go"), "A")
	if err := MovePath(filepath.Join(d, "a.go"), filepath.Join(d, "x", "y", "a.go")); err != nil || read(t, filepath.Join(d, "x", "y", "a.go")) != "A" {
		t.Fatalf("MovePath: %v", err)
	}
	write(t, filepath.Join(d, "b.go"), "B")
	if err := MovePath(filepath.Join(d, "b.go"), filepath.Join(d, "x", "y", "a.go")); err == nil {
		t.Error("MovePath overwrote")
	}
	if err := MovePath(filepath.Join(d, "gone"), filepath.Join(d, "z")); err == nil {
		t.Error("MovePath of a missing file")
	}
	if got := FirstMissing(d, "x/new/deep.txt"); got != filepath.Join(d, "x", "new") {
		t.Errorf("FirstMissing %q", got)
	}
	if got := FirstMissing(d, "fresh.txt"); got != filepath.Join(d, "fresh.txt") {
		t.Errorf("FirstMissing %q", got)
	}
	if !SameDevice(d, filepath.Join(d, "x")) {
		t.Error("SameDevice of a folder and its child")
	}
}
