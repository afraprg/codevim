package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"sync/atomic"
	"time"

	"codevim/internal/workspace"
)

// diskWatchEvery is how often CodeVim looks for changes other programs made:
// a shell, git, a formatter, another editor.
const diskWatchEvery = time.Second

// diskWatch notices files created, deleted or changed outside CodeVim. It
// polls rather than asking the system for notifications: reading the folders
// the explorer has loaded once a second costs little, works the same on
// every system and needs no handle per folder (macOS's kqueue needs one per
// file to watch).
type diskWatch struct {
	busy atomic.Bool // the folders are being read
}

// startDiskWatch checks the disk every diskWatchEvery until the app quits.
func (a *App) startDiskWatch() {
	a.goSafe(func(ctx context.Context) {
		t := time.NewTicker(diskWatchEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				a.postQuiet(a.checkDisk)
			}
		}
	})
}

// checkDisk looks for outside changes. The folders the explorer has read are
// read again in the background, and the tree, the file list and git status
// are refreshed when one of them gained, lost or renamed an entry. Open files
// are checked here: there are few. A check that finds nothing draws nothing
// and posts nothing back.
func (a *App) checkDisk() {
	if a.checkOpenFiles() {
		a.dirty = true
	}
	if a.tree == nil || !a.watch.busy.CompareAndSwap(false, true) {
		return
	}
	dirs := a.tree.LoadedDirs()
	a.goSafe(func(ctx context.Context) {
		defer a.watch.busy.Store(false)
		for dir, sig := range dirs {
			if ctx.Err() != nil {
				return
			}
			if workspace.ReadDirSignature(dir) != sig {
				a.post(func() { a.afterFileSystemChange(true) })
				return
			}
		}
	})
}

// checkOpenFiles marks open files deleted on disk, unmarks them when they
// come back, and reloads files without unsaved changes that another program
// changed. Files with unsaved changes are left alone here; switching to them
// or back to CodeVim asks what to do. It reports whether anything changed.
func (a *App) checkOpenFiles() (changed bool) {
	var gone []*docState
	for _, ds := range a.docs {
		p := ds.doc.Path
		if p == "" {
			continue
		}
		_, err := os.Stat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if !ds.deleted {
				ds.deleted = true
				gone = append(gone, ds)
			}
		case err == nil:
			if ds.deleted {
				ds.deleted = false
				changed = true
			}
			if !ds.doc.Dirty() && ds.doc.ChangedOnDisk() {
				if err := ds.doc.Reload(); err == nil {
					a.infof("Reloaded %s (changed on disk)", ds.doc.DisplayName())
					changed = true
				}
			}
		}
	}
	switch len(gone) {
	case 0:
		return changed
	case 1:
		a.setStatus(statusWarn, a.relPath(gone[0].doc.Path)+" was deleted on disk. Its tab keeps the text; "+
			a.keyHint("file.save")+" saves it again.")
	default:
		a.setStatus(statusWarn, itoa(len(gone))+" open files were deleted on disk. Their tabs keep the text; "+
			a.keyHint("file.save")+" saves one again.")
	}
	return true
}
