package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

// killed edits the files (and an untitled one) and stops the app as a signal does.
func killed(t *testing.T, root string, prepare func(a *App), paths ...string) *App {
	t.Helper()
	var files []FileArg
	for _, p := range paths {
		writeFile(t, p, "x\n")
		files = append(files, FileArg{Path: p})
	}
	h := newHarness(t, root, files...)
	h.do(func(a *App) {
		if prepare != nil {
			prepare(a)
		}
		a.newUntitled()
	})
	h.typeText("note")
	for _, p := range paths {
		h.do(func(a *App) {
			if err := a.openFile(p, 0, 0); err != nil {
				t.Error(err)
			}
		})
		h.typeText("new ")
	}
	h.do(func(a *App) { a.forceQuit() })
	h.close()
	return h.a
}

func nextStart(t *testing.T, root, state string) *App {
	t.Helper()
	s := tcell.NewSimulationScreen("UTF-8")
	a, err := New(Options{Root: root, NoSession: true, Screen: s, ConfigDir: t.TempDir(), StateDir: state, GOOS: "linux"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.shutdown)
	return a
}

func projectFiles(t *testing.T, root string) (names []string) {
	t.Helper()
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, filepath.Base(p))
		}
		return nil
	})
	return names
}

// Copies used to be written next to the originals, where Helm rendered the
// one of templates/service.yaml as a second Service.
func TestRecoveryCopiesStayOutOfTheProject(t *testing.T) {
	root := t.TempDir()
	one, two := filepath.Join(root, "a", "templates", "service.yaml"), filepath.Join(root, "b", "templates", "service.yaml")
	a := killed(t, root, nil, one, two)

	if got := projectFiles(t, root); len(got) != 2 {
		t.Errorf("files in the project: %v", got)
	}
	rs := a.Recovered()
	if len(rs) != 3 {
		t.Fatalf("recovered: %+v", rs)
	}
	want := map[string]string{one: "new x\n", two: "new x\n", "untitled-1": "note"}
	seen := map[string]bool{}
	for _, r := range rs {
		data, err := os.ReadFile(r.Copy)
		if err != nil || strings.TrimSuffix(string(data), "\n") != strings.TrimSuffix(want[r.Original], "\n") {
			t.Errorf("%s: copy %q %v", r.Original, data, err)
		}
		if seen[r.Copy] || !strings.HasPrefix(r.Copy, a.recoveryDir()) {
			t.Errorf("%s: copy at %s", r.Original, r.Copy)
		}
		seen[r.Copy] = true
		if fi, err := os.Stat(r.Copy); err == nil && runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v", r.Copy, fi.Mode())
		}
	}
}

// Nobody reads what is printed when a terminal window is closed, so the next
// start says what was recovered: once, and the copies stay.
func TestRecoveredFilesAreOfferedAtTheNextStart(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "service.yaml")
	old := killed(t, root, nil, path)

	a := nextStart(t, root, old.stateDir)
	d, ok := a.dialog.(*confirmDialog)
	if !ok {
		t.Fatalf("dialog: %T", a.dialog)
	}
	msg := strings.ReplaceAll(d.msg, "\n", "")
	for _, r := range old.Recovered() {
		if !strings.Contains(msg, r.Original) || !strings.Contains(msg, r.Copy) {
			t.Errorf("%+v is not in the message:\n%s", r, d.msg)
		}
	}
	d.choose(a, 0)
	for _, r := range old.Recovered() {
		found := false
		for _, ds := range a.docs {
			found = found || ds.doc.Path == r.Copy
		}
		if !found {
			t.Errorf("%s was not opened", r.Copy)
		}
	}
	if b := nextStart(t, root, old.stateDir); b.dialog != nil {
		t.Error("offered again")
	}
	for _, r := range old.Recovered() {
		if _, err := os.Stat(r.Copy); err != nil {
			t.Error(err)
		}
	}
}

// Without a usable state folder the copy goes next to the original: in the
// way is better than lost.
func TestRecoveryFallsBackToTheOriginalsFolder(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.txt")
	a := killed(t, root, func(a *App) { writeFile(t, a.recoveryDir(), "a file is in the way") }, path)
	data, err := os.ReadFile(path + ".codevim-recovered")
	if err != nil || string(data) != "new x\n" {
		t.Errorf("copy: %q %v", data, err)
	}
	if rs := a.Recovered(); len(rs) != 1 || rs[0].Copy != path+".codevim-recovered" {
		t.Errorf("recovered: %+v", rs)
	}
}

func TestBreakPath(t *testing.T) {
	p := filepath.FromSlash("/home/me/projects/" + strings.Repeat("long", 20) + "/service.yaml")
	got := breakPath(p, 30)
	for _, l := range strings.Split(got, "\n") {
		if textWidth(l) > 30 {
			t.Errorf("line of %d cells: %q", textWidth(l), l)
		}
	}
	if strings.ReplaceAll(got, "\n", "") != p {
		t.Errorf("changed the path: %q", got)
	}
}
