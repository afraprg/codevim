package workspace

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// GitState is a file's status in the working tree.
type GitState byte

// Git states, in increasing priority for directory roll-up.
const (
	GitClean     GitState = 0
	GitUntracked GitState = '?'
	GitAdded     GitState = 'A'
	GitModified  GitState = 'M'
	GitDeleted   GitState = 'D'
	GitConflict  GitState = 'U'
)

func priority(s GitState) int {
	switch s {
	case GitConflict:
		return 5
	case GitModified, GitDeleted:
		return 4
	case GitAdded:
		return 3
	case GitUntracked:
		return 2
	}
	return 0
}

// GitStatus holds the status of changed files and rolled-up directories.
type GitStatus struct {
	Branch string
	Files  map[string]GitState // absolute path → state
	Dirs   map[string]GitState // absolute dir → most important state inside
}

// State returns the state of a path (file or directory).
func (g *GitStatus) State(path string, isDir bool) GitState {
	if g == nil {
		return GitClean
	}
	if isDir {
		return g.Dirs[path]
	}
	return g.Files[path]
}

// LoadGitStatus runs git in root. It returns nil, nil when root is not in a
// repository or git is unavailable.
func LoadGitStatus(ctx context.Context, root string) (*GitStatus, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	top, err := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return nil, nil
	}
	toplevel := strings.TrimSpace(string(top))
	if resolved, err := filepath.EvalSymlinks(toplevel); err == nil {
		toplevel = resolved
	}
	out, err := exec.CommandContext(ctx, "git", "-C", root, "status", "--porcelain=v1", "-z", "-b", "--untracked-files=all").Output()
	if err != nil {
		return nil, err
	}
	rootResolved := root
	if r, err := filepath.EvalSymlinks(root); err == nil {
		rootResolved = r
	}
	return parseGitStatus(out, toplevel, rootResolved, root), nil
}

// parseGitStatus parses `git status --porcelain=v1 -z -b`. Paths are
// relative to toplevel; results are keyed by paths under displayRoot (the
// unresolved project root the tree uses).
func parseGitStatus(out []byte, toplevel, resolvedRoot, displayRoot string) *GitStatus {
	g := &GitStatus{Files: map[string]GitState{}, Dirs: map[string]GitState{}}
	entries := bytes.Split(out, []byte{0})
	for i := 0; i < len(entries); i++ {
		e := string(entries[i])
		if strings.HasPrefix(e, "## ") {
			b := strings.TrimPrefix(e, "## ")
			if j := strings.Index(b, "..."); j >= 0 {
				b = b[:j]
			}
			b = strings.TrimPrefix(b, "No commits yet on ")
			g.Branch = strings.Fields(b + " ")[0]
			continue
		}
		if len(e) < 4 {
			continue
		}
		x, y := e[0], e[1]
		rel := e[3:]
		if x == 'R' || x == 'C' {
			i++ // skip the original path
		}
		var st GitState
		switch {
		case x == '?' && y == '?':
			st = GitUntracked
		case x == 'U' || y == 'U' || (x == 'A' && y == 'A') || (x == 'D' && y == 'D'):
			st = GitConflict
		case x == 'A':
			st = GitAdded
		case x == 'D' || y == 'D':
			st = GitDeleted
		default:
			st = GitModified
		}
		abs := filepath.Join(toplevel, filepath.FromSlash(rel))
		// Map to the path the tree uses (the project root may be a symlink).
		if r, err := filepath.Rel(resolvedRoot, abs); err == nil && !strings.HasPrefix(r, "..") {
			abs = filepath.Join(displayRoot, r)
		}
		g.Files[abs] = st
		for d := filepath.Dir(abs); len(d) >= len(displayRoot) && d != filepath.Dir(d); d = filepath.Dir(d) {
			if priority(st) > priority(g.Dirs[d]) {
				g.Dirs[d] = st
			}
			if d == displayRoot {
				break
			}
		}
	}
	return g
}
