package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"codevim/internal/keymap"
	"codevim/internal/workspace"
)

// fileClipboard holds files cut or copied in the explorer. Copy keeps them
// for repeated pastes; a paste after Cut moves them and empties it.
type fileClipboard struct {
	paths []string
	cut   bool
}

func (c *fileClipboard) has(path string) bool { return slices.Contains(c.paths, path) }

// explorerCopyFiles puts the selected explorer item on the file clipboard,
// and its path on the text clipboard (pasting in an editor gives the path).
func (a *App) explorerCopyFiles(cut bool) {
	nodes := a.selectedTopNodes()
	if len(nodes) == 0 {
		a.infof("Select a file or folder first")
		return
	}
	paths := nodePaths(nodes)
	a.fileClip = fileClipboard{paths: paths, cut: cut}
	a.clip.Copy(strings.Join(paths, "\n"), false)
	verb := "Copied"
	if cut {
		verb = "Cut"
	}
	hint := ""
	if seq := keymap.Preferred(a.keys.KeysFor(keymap.Explorer, "explorer.paste"), a.extKeys); seq != nil {
		hint = " · select a folder and press " + seq.Display(a.mac) + " to paste"
	}
	a.infof("%s %s%s", verb, describeNodes(nodes), hint)
}

// explorerPasteFiles pastes the file clipboard into the selected folder (or
// the folder of the selected file). With nothing cut or copied it falls back
// to file paths on the text clipboard, e.g. copied in Finder as text.
func (a *App) explorerPasteFiles() {
	fc := a.fileClip
	if len(fc.paths) == 0 {
		if text, _ := a.clip.Paste(); text != "" && a.explorerPaste(text) {
			return
		}
		a.infof("Nothing to paste: cut or copy a file in the explorer first")
		return
	}
	dir := a.pasteDir()
	var live []string
	for _, p := range fc.paths {
		if _, err := os.Lstat(p); err == nil {
			live = append(live, p)
		}
	}
	if len(live) == 0 {
		a.fileClip = fileClipboard{}
		a.errorf("Nothing to paste: %s no longer exists", filepath.Base(fc.paths[0]))
		return
	}
	if !fc.cut {
		a.copyInto(live, dir)
		return
	}
	left := a.moveItems(live, dir)
	// What was moved is gone from the clipboard; the rest stays to retry.
	a.fileClip = fileClipboard{paths: left, cut: len(left) > 0}
}

// retargetFileClip follows a rename or move of old to np.
func (a *App) retargetFileClip(old, np string) {
	for i, p := range a.fileClip.paths {
		if p == old || strings.HasPrefix(p, old+string(filepath.Separator)) {
			a.fileClip.paths[i] = np + strings.TrimPrefix(p, old)
		}
	}
}

// pasteDir is where Paste puts files: the cursor row's folder (or the
// folder of the file at the cursor).
func (a *App) pasteDir() string {
	if n := a.selectedNode(); n != nil && a.focus == focusExplorer {
		return workspace.Dir(n)
	}
	return a.targetDir()
}
