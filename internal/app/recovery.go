package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Recovery copies of unsaved files, written when CodeVim crashes or is killed.
//
// They go to the state folder, not next to the originals: tools that read
// every file of a folder would take a copy there for one of theirs (Helm
// renders everything in templates/, so a chart got its Service twice). A copy
// keeps the full path of its original under a folder of its own per run, so
// neither files with the same name nor an earlier recovery are overwritten.
// The list in recoveredList is shown at the next start: when a terminal
// window is closed, nobody sees what is printed on the way out.

const recoveredList = "unseen.json"

// Recovered is an unsaved file and the copy written of it.
type Recovered struct {
	Original string `json:"original"` // its path, or its name if it had none
	Copy     string `json:"copy"`
}

// Recovered returns the copies this run wrote of unsaved files.
func (a *App) Recovered() []Recovered { return a.recovered }

func (a *App) recoveryDir() string { return filepath.Join(a.stateDir, "recovered") }

// emergencySave writes unsaved buffers to recovery copies so a crash or a
// killed terminal never loses work.
func (a *App) emergencySave() {
	now := time.Now()
	run := filepath.Join(a.recoveryDir(), fmt.Sprintf("%s-%d", now.Format("20060102-150405.000000"), os.Getpid()))
	for i, ds := range a.docs {
		if !ds.doc.Dirty() {
			continue
		}
		original, rel := ds.doc.Path, ""
		if original == "" {
			original = ds.doc.DisplayName()
			rel = fmt.Sprintf("%d-%s", i+1, filepath.Base(original))
		} else {
			if abs, err := filepath.Abs(original); err == nil {
				original = abs
			}
			rel = pathUnder(original)
		}
		// The short name is for paths that get too long under run.
		names := []string{filepath.Join(run, rel), filepath.Join(run, fmt.Sprintf("%d-%s", i+1, filepath.Base(original)))}
		if ds.doc.Path != "" {
			// Better in the way than lost, if the state folder can't be written.
			names = append(names, original+".codevim-recovered")
		}
		data := ds.doc.Encode()
		for _, name := range names {
			if writeRecovery(name, data) == nil {
				a.recovered = append(a.recovered, Recovered{Original: original, Copy: name})
				break
			}
		}
	}
	if len(a.recovered) > 0 {
		all := append(a.unseenRecovered(), a.recovered...)
		if data, err := json.MarshalIndent(all, "", "  "); err == nil {
			_ = writeRecovery(filepath.Join(a.recoveryDir(), recoveredList), data)
		}
	}
}

func writeRecovery(name string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	return os.WriteFile(name, data, 0o600)
}

// pathUnder turns an absolute path into one that can be joined to a folder:
// /a/b is a/b, C:\a\b is C\a\b.
func pathUnder(abs string) string {
	vol := filepath.VolumeName(abs)
	rest := strings.TrimLeft(abs[len(vol):], `/\`)
	return filepath.Join(strings.Trim(strings.ReplaceAll(vol, ":", ""), `/\.?`), rest)
}

// breakPath splits a path over lines of up to w cells, after separators where
// it can: a dialog cuts off a word that is wider than the terminal.
func breakPath(p string, w int) string {
	out, line := "", ""
	for _, part := range strings.SplitAfter(p, string(filepath.Separator)) {
		if line != "" && textWidth(line)+textWidth(part) > w {
			out += line + "\n"
			line = ""
		}
		for _, r := range part {
			if textWidth(line)+textWidth(string(r)) > w {
				out += line + "\n"
				line = ""
			}
			line += string(r)
		}
	}
	return out + line
}

// unseenRecovered returns the copies the user has not been told about yet.
func (a *App) unseenRecovered() []Recovered {
	data, err := os.ReadFile(filepath.Join(a.recoveryDir(), recoveredList))
	if err != nil {
		return nil
	}
	var all []Recovered
	if json.Unmarshal(data, &all) != nil {
		return nil
	}
	var kept []Recovered
	for _, r := range all {
		if _, err := os.Stat(r.Copy); err == nil {
			kept = append(kept, r)
		}
	}
	return kept
}

// offerRecovered tells about copies written when CodeVim last stopped
// without saving, once, and offers to open them. The copies stay.
func (a *App) offerRecovered() {
	rs := a.unseenRecovered()
	if len(rs) == 0 {
		return
	}
	const show = 3
	msg := "CodeVim stopped with unsaved changes. The originals were left alone; copies with the changes were kept:\n"
	for i, r := range rs {
		if i == show {
			msg += fmt.Sprintf("\n… and %d more in\n%s", len(rs)-show, breakPath(a.recoveryDir(), 54))
			break
		}
		msg += "\n" + breakPath(r.Original, 54) + "\n→ " + breakPath(r.Copy, 54) + "\n"
	}
	a.openDialog(newConfirm("Unsaved Changes Recovered", msg, []string{"Open Copies", "Close"}, 0, func(choice int) {
		_ = os.Remove(filepath.Join(a.recoveryDir(), recoveredList))
		if choice != 0 {
			return
		}
		for _, r := range rs {
			if err := a.openFile(r.Copy, 0, 0); err != nil {
				a.errorf("%v", err)
			}
		}
	}))
}
