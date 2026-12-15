package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"codevim/internal/keymap"
	"codevim/internal/workspace"
)

// Undo for explorer file operations.
//
// Every operation is recorded as renames: a move or rename goes from → to; a
// delete goes from the item to a slot in codevim's trash; a created or
// copied item comes from a (not yet existing) trash slot. Undo performs the
// renames backwards, redo forwards, so undoing a create keeps the file in
// the trash and redo brings it back unchanged.

type fileStep struct {
	from, to string
	isDir    bool
}

type fileOp struct {
	desc  string
	steps []fileStep
}

const (
	fileUndoLimit = 100
	trashKeep     = 7 * 24 * time.Hour
)

func (a *App) trashDir() string { return filepath.Join(a.stateDir, "trash") }

func (a *App) inTrash(p string) bool {
	return strings.HasPrefix(p, a.trashDir()+string(filepath.Separator))
}

// trashSlot returns an unused trash path for an item called name, or "" when
// the trash is not on the project's disk (moving there would mean copying).
func (a *App) trashSlot(name string) string {
	dir := a.trashDir()
	if err := os.MkdirAll(dir, 0o700); err != nil || !workspace.SameDevice(dir, a.root) {
		return ""
	}
	a.trashSeq++
	return filepath.Join(dir, fmt.Sprintf("%d-%d", time.Now().UnixNano(), a.trashSeq), name)
}

// purgeTrash removes trash slots older than trashKeep, in the background.
func (a *App) purgeTrash() {
	dir := a.trashDir()
	a.goSafe(func(ctx context.Context) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				return
			}
			if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > trashKeep {
				os.RemoveAll(filepath.Join(dir, e.Name()))
			}
		}
	})
}

func (a *App) recordFileOp(desc string, steps []fileStep) {
	if len(steps) == 0 {
		return
	}
	a.fileUndo = append(a.fileUndo, fileOp{desc: desc, steps: steps})
	if len(a.fileUndo) > fileUndoLimit {
		a.fileUndo = slices.Delete(a.fileUndo, 0, len(a.fileUndo)-fileUndoLimit)
	}
	a.fileRedo = nil
}

// undoHint is appended to messages about recorded operations.
func (a *App) undoHint() string {
	return " · " + a.explorerKeyHint("explorer.undo") + " to undo"
}

// markDocsGone keeps buffers of files that went away open, as modified, so
// their content is not lost silently.
func (a *App) markDocsGone(path string, isDir bool) {
	for _, ds := range a.docs {
		p := ds.doc.Path
		if p == path || (isDir && strings.HasPrefix(p, path+string(filepath.Separator))) {
			ds.doc.MarkDirty()
			a.recent.Remove(p)
		}
	}
}

// markDocsBack clears the modified mark of buffers whose file came back with
// exactly their content.
func (a *App) markDocsBack(path string, isDir bool) {
	for _, ds := range a.docs {
		p := ds.doc.Path
		if p == path || (isDir && strings.HasPrefix(p, path+string(filepath.Separator))) {
			if b, err := os.ReadFile(p); err == nil && bytes.Equal(b, ds.doc.Encode()) {
				ds.doc.MarkSaved()
			}
		}
	}
}

// applyMove performs one rename of an undo or redo and keeps open
// documents and the file clipboard in step.
func (a *App) applyMove(src, dst string, isDir bool) error {
	if err := workspace.MovePath(src, dst); err != nil {
		return err
	}
	switch {
	case a.inTrash(dst):
		a.markDocsGone(src, isDir)
	case a.inTrash(src):
		os.Remove(filepath.Dir(src)) // the now empty slot
		a.markDocsBack(dst, isDir)
	default:
		a.retargetDocs(src, dst, isDir)
	}
	return nil
}

func (a *App) undoFileOp() { a.replayFileOp(true) }
func (a *App) redoFileOp() { a.replayFileOp(false) }

func (a *App) replayFileOp(undo bool) {
	from, to, verb := &a.fileUndo, &a.fileRedo, "Undid"
	if !undo {
		from, to, verb = &a.fileRedo, &a.fileUndo, "Redid"
	}
	if len(*from) == 0 {
		if undo {
			a.infof("No file operation to undo")
		} else {
			a.infof("No file operation to redo")
		}
		return
	}
	op := (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]

	type mv struct {
		src, dst string
		isDir    bool
	}
	var moves []mv
	for _, s := range op.steps {
		if undo {
			moves = append(moves, mv{s.to, s.from, s.isDir})
		} else {
			moves = append(moves, mv{s.from, s.to, s.isDir})
		}
	}
	if undo {
		slices.Reverse(moves)
	}
	// Check everything first, so an operation is never half undone because
	// the files changed since.
	for _, m := range moves {
		if _, err := os.Lstat(m.src); err != nil {
			*from = append(*from, op) // keep it: retry once the conflict is resolved
			a.errorf("Cannot %s %q: %s is gone", strings.ToLower(verb[:4]), op.desc, a.relPath(m.src))
			return
		}
		if _, err := os.Lstat(m.dst); err == nil {
			*from = append(*from, op)
			a.errorf("Cannot %s %q: %s exists again", strings.ToLower(verb[:4]), op.desc, a.relPath(m.dst))
			return
		}
	}
	var shown []string
	var failed error
	for _, m := range moves {
		if err := a.applyMove(m.src, m.dst, m.isDir); err != nil {
			failed = err
			break
		}
		if !a.inTrash(m.dst) {
			shown = append(shown, m.dst)
		}
	}
	a.afterFileSystemChange(true)
	a.selectPaths(shown)
	if failed != nil {
		a.errorf("%s %q partly: %v", verb, op.desc, failed)
		return
	}
	*to = append(*to, op)
	a.infof("%s: %s", verb, op.desc)
}

// deleteToTrash moves path into the trash and returns the step to record,
// or deletes it for good when the trash is on another disk (ok=false).
func (a *App) deleteToTrash(path string, isDir bool) (step fileStep, undoable bool, err error) {
	if slot := a.trashSlot(filepath.Base(path)); slot != "" {
		if err := workspace.MovePath(path, slot); err != nil {
			return fileStep{}, false, err
		}
		a.markDocsGone(path, isDir)
		return fileStep{from: path, to: slot, isDir: isDir}, true, nil
	}
	if err := workspace.Delete(path); err != nil {
		return fileStep{}, false, err
	}
	a.markDocsGone(path, isDir)
	return fileStep{}, false, nil
}

// createdStep records that path appeared (created, copied): undo moves it
// to the trash, redo brings it back.
func (a *App) createdStep(path string, isDir bool) (fileStep, bool) {
	slot := a.trashSlot(filepath.Base(path))
	if slot == "" {
		return fileStep{}, false
	}
	return fileStep{from: slot, to: path, isDir: isDir}, true
}

// explorerKeyHint names a key for an explorer command, for messages.
func (a *App) explorerKeyHint(cmd string) string {
	if seq := keymap.Preferred(a.keys.KeysFor(keymap.Explorer, cmd), a.extKeys); seq != nil {
		return seq.Display(a.mac)
	}
	return "the command palette"
}
