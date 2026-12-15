package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func mk(t *testing.T, root string, files ...string) {
	t.Helper()
	for _, f := range files {
		p := filepath.Join(root, filepath.FromSlash(f))
		if f[len(f)-1] == '/' {
			os.MkdirAll(p, 0o755)
			continue
		}
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGitignore(t *testing.T) {
	root := t.TempDir()
	mk(t, root, "build/out.bin", "src/main.go", "src/gen/x.pb.go", "logs/a.log", "logs/keep.log", "docs/a.md", "deep/x/y/z.tmp")
	os.WriteFile(filepath.Join(root, ".gitignore"), []byte("# comment\nbuild/\n*.log\n!keep.log\n/docs\n**/y/*.tmp\n"), 0o644)
	os.WriteFile(filepath.Join(root, "src", ".gitignore"), []byte("gen/\n"), 0o644)
	ig := NewIgnorer(root, true)
	cases := []struct {
		path string
		dir  bool
		want bool
	}{
		{"build", true, true},
		{"build/out.bin", false, true},
		{"src/main.go", false, false},
		{"src/gen", true, true},
		{"logs/a.log", false, true},
		{"logs/keep.log", false, false},
		{"docs", true, true},
		{"deep/x/y/z.tmp", false, true},
		{".git", true, true},
	}
	for _, c := range cases {
		if got := ig.Ignored(filepath.Join(root, filepath.FromSlash(c.path)), c.dir); got != c.want {
			t.Errorf("Ignored(%s) = %v, want %v", c.path, got, c.want)
		}
	}
	if NewIgnorer(root, false).Ignored(filepath.Join(root, "logs", "a.log"), false) {
		t.Error("disabled ignorer still ignores")
	}
}

func TestTreeAndFileOps(t *testing.T) {
	root := t.TempDir()
	mk(t, root, "b.txt", "a/", "a/inner.go", ".hidden", "Z.md")
	tr := NewTree(root, NewIgnorer(root, true), false)
	rows := tr.Rows()
	var names []string
	for _, n := range rows {
		names = append(names, n.Name)
	}
	// Directories first, then files, case-insensitively sorted; no dotfiles.
	if got := names; len(got) != 3 || got[0] != "a" || got[1] != "b.txt" || got[2] != "Z.md" {
		t.Fatalf("rows = %v", got)
	}
	tr.Expand(rows[0])
	if len(tr.Rows()) != 4 {
		t.Fatalf("expanded rows = %d", len(tr.Rows()))
	}
	tr.ShowHidden = true
	tr.Refresh()
	if len(tr.Rows()) != 5 {
		t.Fatalf("rows with hidden = %d", len(tr.Rows()))
	}
	if n := tr.Reveal(filepath.Join(root, "a", "inner.go")); n == nil || n.Name != "inner.go" {
		t.Fatal("Reveal failed")
	}

	p, err := CreateFile(filepath.Join(root, "a"), "new/deep.txt")
	if err != nil || filepath.Base(p) != "deep.txt" {
		t.Fatal(p, err)
	}
	if _, err := CreateFile(root, "b.txt"); err == nil {
		t.Fatal("creating an existing file must fail")
	}
	if err := ValidateName("../x"); err == nil {
		t.Fatal("parent traversal must be rejected")
	}
	np, err := Rename(filepath.Join(root, "b.txt"), "c.txt")
	if err != nil || filepath.Base(np) != "c.txt" {
		t.Fatal(np, err)
	}
	if _, err := Rename(np, "Z.md"); err == nil {
		t.Fatal("rename over an existing file must fail")
	}
	if err := Delete(filepath.Join(root, "a")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "a")); !os.IsNotExist(err) {
		t.Fatal("directory not deleted")
	}
}

func TestParseGitStatus(t *testing.T) {
	out := []byte("## main...origin/main\x00 M src/a.go\x00?? new.txt\x00A  src/sub/b.go\x00R  to.go\x00from.go\x00UU c.go\x00")
	st := parseGitStatus(out, "/repo", "/repo", "/repo")
	if st.Branch != "main" {
		t.Errorf("branch = %q", st.Branch)
	}
	cases := map[string]GitState{
		"/repo/src/a.go":     GitModified,
		"/repo/new.txt":      GitUntracked,
		"/repo/src/sub/b.go": GitAdded,
		"/repo/to.go":        GitModified, // renames show as modified
		"/repo/c.go":         GitConflict,
		"/repo/other.go":     GitClean,
	}
	for p, want := range cases {
		if got := st.State(p, false); got != want {
			t.Errorf("%s: %q want %q", p, got, want)
		}
	}
	if st.State("/repo/src", true) == GitClean {
		t.Error("directory state should roll up")
	}
}

func TestLoadGitStatus(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "trunk")
	mk(t, root, "a.txt")
	run("add", ".")
	run("commit", "-q", "-m", "init")
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("changed\n"), 0o644)
	mk(t, root, "b.txt")
	st, err := LoadGitStatus(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if st.Branch != "trunk" {
		t.Errorf("branch %q", st.Branch)
	}
	if st.State(filepath.Join(root, "a.txt"), false) != GitModified || st.State(filepath.Join(root, "b.txt"), false) != GitUntracked {
		t.Errorf("states: %+v", st.Files)
	}
}
