package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"codevim/internal/workspace"

	"github.com/gdamore/tcell/v2"
)

// waitFor polls cond on the event loop until it holds; the disk watch looks
// once a second.
func (h *harness) waitFor(what string, cond func(a *App) bool) {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		ok := false
		h.do(func(a *App) { ok = cond(a) })
		if ok {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %s\n%s", what, h.screenText())
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func explorerNames(a *App) []string {
	var names []string
	for _, n := range a.explorerRows() {
		names = append(names, n.Name)
	}
	return names
}

func TestExplorerFollowsFilesCreatedAndDeletedOutside(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), "package main\n")
	writeFile(t, filepath.Join(root, "pkg", "a.go"), "package pkg\n")
	h := newHarness(t, root)
	h.do(func(a *App) { a.explorer.visible = true })

	writeFile(t, filepath.Join(root, "notes.md"), "# notes\n")
	h.waitFor("notes.md in the explorer", func(a *App) bool { return slices.Contains(explorerNames(a), "notes.md") })

	if err := os.Remove(filepath.Join(root, "notes.md")); err != nil {
		t.Fatal(err)
	}
	h.waitFor("notes.md gone from the explorer", func(a *App) bool { return !slices.Contains(explorerNames(a), "notes.md") })

	// A folder that was opened and closed again keeps what it read: it is
	// watched too, so opening it shows the new file.
	h.do(func(a *App) {
		n := a.tree.Reveal(filepath.Join(root, "pkg", "a.go"))
		a.tree.Collapse(n.Parent)
	})
	writeFile(t, filepath.Join(root, "pkg", "b.go"), "package pkg\n")
	h.waitFor("pkg/b.go read", func(a *App) bool {
		pkg := a.tree.Reveal(filepath.Join(root, "pkg", "a.go")).Parent
		return slices.ContainsFunc(pkg.Children, func(c *workspace.Node) bool { return c.Name == "b.go" })
	})
}

func TestFileSearchFindsFilesCreatedOutside(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), "package main\n")
	h := newHarness(t, root)
	h.waitFor("the first listing", func(a *App) bool { return a.filesLoaded })

	// In a folder the explorer never read, so only a new listing finds it.
	writeFile(t, filepath.Join(root, "deep", "er", "invoice_report.go"), "package er\n")
	h.do(func(a *App) { a.fileSearch() })
	h.typeText("invoicerep")
	h.waitScreen("deep/er/invoice_report.go")
}

func TestOpenFileDeletedOutside(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "main.go")
	writeFile(t, path, "package main\n")
	h := newHarness(t, root, FileArg{Path: path})

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	h.waitStatus("main.go was deleted on disk")
	h.wantScreen("main.go (deleted)")
	if h.docText() != "package main\n" {
		t.Fatalf("the buffer changed: %q", h.docText())
	}

	// Saving writes it again and clears the mark.
	h.press("ctrl+s")
	if data, err := os.ReadFile(path); err != nil || string(data) != "package main\n" {
		t.Fatalf("after save: %q %v", data, err)
	}
	h.do(func(a *App) {
		if a.activeTab().ds.deleted {
			t.Error("still marked deleted after saving")
		}
	})
	if strings.Contains(h.screenText(), "(deleted)") {
		t.Errorf("the tab still says deleted\n%s", h.screenText())
	}

	// Deleted and restored by another program (git checkout): the mark goes,
	// and the file, unchanged here, is reloaded.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	h.waitFor("the deleted mark", func(a *App) bool { return a.activeTab().ds.deleted })
	writeFile(t, path, "package main\n\nfunc main() {}\n")
	h.waitFor("the file back", func(a *App) bool { return !a.activeTab().ds.deleted })
	h.waitFor("the reload", func(a *App) bool { return a.activeTab().ds.doc.Text() == "package main\n\nfunc main() {}\n" })
}

func TestOpenFileChangedOutsideReloads(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.txt")
	writeFile(t, path, "one\n")
	h := newHarness(t, root, FileArg{Path: path})
	time.Sleep(20 * time.Millisecond) // a different modification time
	writeFile(t, path, "two\n")
	h.waitFor("the reload", func(a *App) bool { return a.activeTab().ds.doc.Text() == "two\n" })

	// Unsaved changes are never replaced from the watch.
	h.typeText("mine ")
	time.Sleep(20 * time.Millisecond)
	writeFile(t, path, "three\n")
	time.Sleep(2500 * time.Millisecond) // two checks
	if got := h.docText(); got != "mine two\n" {
		t.Fatalf("unsaved text replaced: %q", got)
	}
}

// Coming back to CodeVim does not list the whole project again at once: the
// list is marked stale, and its next use lists again.
func TestFocusListsAgainOnNextUse(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), "package main\n")
	h := newHarness(t, root)
	h.do(func(a *App) { a.loadFiles(nil) })
	h.waitFor("the first listing", func(a *App) bool { return a.filesLoaded && !a.filesLoading })

	writeFile(t, filepath.Join(root, "deep", "er", "new.go"), "package er\n")
	h.do(func(a *App) {
		a.handleEvent(tcell.NewEventFocus(true))
		if a.filesLoading || !a.filesStale {
			t.Errorf("after focus: loading %v, stale %v; want a stale list and no listing", a.filesLoading, a.filesStale)
		}
	})
	var got []string
	h.do(func(a *App) { a.loadFiles(func() { got = a.files }) })
	h.waitFor("the listing after focus", func(a *App) bool { return got != nil })
	if !slices.Contains(got, "deep/er/new.go") {
		t.Fatalf("files after focus = %v", got)
	}
}
