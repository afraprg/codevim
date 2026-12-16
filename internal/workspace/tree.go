package workspace

import (
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Node is a file or directory in the tree.
type Node struct {
	Name     string
	Path     string
	IsDir    bool
	Expanded bool
	Loaded   bool
	Children []*Node
	Parent   *Node
	Depth    int
	Err      error
	// Sig is DirSignature of the entries Load read, so that a later read can
	// tell whether another program added, removed or renamed anything.
	Sig uint64
}

// Tree is a lazily loaded directory tree rooted at the project directory.
type Tree struct {
	Root       *Node
	ShowHidden bool
	Ignorer    *Ignorer
}

// NewTree creates a tree and loads the first level.
func NewTree(root string, ign *Ignorer, showHidden bool) *Tree {
	t := &Tree{
		Root:       &Node{Name: filepath.Base(root), Path: root, IsDir: true, Expanded: true, Depth: -1},
		ShowHidden: showHidden,
		Ignorer:    ign,
	}
	t.Load(t.Root)
	return t
}

// Visible reports whether a directory entry should be listed.
func (t *Tree) Visible(path string, isDir bool) bool {
	name := filepath.Base(path)
	if name == ".git" || name == ".DS_Store" {
		return false
	}
	if !t.ShowHidden && strings.HasPrefix(name, ".") {
		return false
	}
	return !t.Ignorer.Ignored(path, isDir)
}

// Load reads a directory's children.
func (t *Tree) Load(n *Node) {
	if !n.IsDir {
		return
	}
	entries, err := os.ReadDir(n.Path)
	n.Loaded = true
	n.Err = err
	n.Sig = DirSignature(entries, err)
	old := map[string]*Node{}
	for _, c := range n.Children {
		old[c.Name] = c
	}
	n.Children = n.Children[:0]
	for _, e := range entries {
		p := filepath.Join(n.Path, e.Name())
		isDir := e.IsDir()
		if e.Type()&os.ModeSymlink != 0 {
			if info, err := os.Stat(p); err == nil {
				isDir = info.IsDir()
			}
		}
		if !t.Visible(p, isDir) {
			continue
		}
		c := old[e.Name()]
		if c == nil || c.IsDir != isDir {
			c = &Node{Name: e.Name(), Path: p, IsDir: isDir}
		}
		c.Parent = n
		c.Depth = n.Depth + 1
		n.Children = append(n.Children, c)
	}
	sort.Slice(n.Children, func(i, j int) bool {
		a, b := n.Children[i], n.Children[j]
		if a.IsDir != b.IsDir {
			return a.IsDir
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
}

// DirSignature sums up a directory listing: the names and kinds of its
// entries, all of them, hidden and ignored ones included (which entries
// show depends on settings, not on the disk). The temporary files of
// CodeVim's own saves are left out. A listing that failed has signature 0.
func DirSignature(entries []os.DirEntry, err error) uint64 {
	if err != nil {
		return 0
	}
	h := fnv.New64a()
	for _, e := range entries {
		if strings.Contains(e.Name(), ".codevim-") {
			continue
		}
		h.Write([]byte(e.Name()))
		kind := byte('f')
		switch {
		case e.IsDir():
			kind = 'd'
		case e.Type()&os.ModeSymlink != 0:
			kind = 'l'
		}
		h.Write([]byte{0, kind})
	}
	return h.Sum64() | 1 // never 0, which means "could not read"
}

// ReadDirSignature returns DirSignature of the directory as it is now.
func ReadDirSignature(path string) uint64 {
	entries, err := os.ReadDir(path)
	return DirSignature(entries, err)
}

// LoadedDirs returns the directories the tree has read and their signatures
// at that time.
func (t *Tree) LoadedDirs() map[string]uint64 {
	out := map[string]uint64{}
	var walk func(n *Node)
	walk = func(n *Node) {
		if !n.IsDir || !n.Loaded {
			return
		}
		out[n.Path] = n.Sig
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(t.Root)
	return out
}

// Rows returns the nodes currently visible, in display order (root excluded).
func (t *Tree) Rows() []*Node {
	var out []*Node
	var walk func(n *Node)
	walk = func(n *Node) {
		for _, c := range n.Children {
			out = append(out, c)
			if c.IsDir && c.Expanded {
				walk(c)
			}
		}
	}
	walk(t.Root)
	return out
}

// Expand opens a directory, loading it on first use.
func (t *Tree) Expand(n *Node) {
	if !n.IsDir {
		return
	}
	if !n.Loaded {
		t.Load(n)
	}
	n.Expanded = true
}

// Collapse closes a directory.
func (t *Tree) Collapse(n *Node) { n.Expanded = false }

// CollapseAll closes every directory.
func (t *Tree) CollapseAll() {
	var walk func(n *Node)
	walk = func(n *Node) {
		for _, c := range n.Children {
			if c.IsDir {
				c.Expanded = false
				walk(c)
			}
		}
	}
	walk(t.Root)
}

// Refresh reloads every loaded directory, keeping expansion state.
func (t *Tree) Refresh() {
	if t.Ignorer != nil {
		t.Ignorer.Invalidate()
	}
	var walk func(n *Node)
	walk = func(n *Node) {
		if !n.Loaded {
			return
		}
		t.Load(n)
		for _, c := range n.Children {
			if c.IsDir && c.Loaded {
				walk(c)
			}
		}
	}
	walk(t.Root)
}

// ExpandedPaths returns the paths of expanded directories (for sessions).
func (t *Tree) ExpandedPaths() []string {
	var out []string
	var walk func(n *Node)
	walk = func(n *Node) {
		for _, c := range n.Children {
			if c.IsDir && c.Expanded {
				out = append(out, c.Path)
				walk(c)
			}
		}
	}
	walk(t.Root)
	return out
}

// Reveal expands the ancestors of path and returns its node (nil if the
// path is outside the tree or hidden).
func (t *Tree) Reveal(path string) *Node {
	rel, err := filepath.Rel(t.Root.Path, path)
	if err != nil || strings.HasPrefix(rel, "..") || rel == "." {
		return nil
	}
	n := t.Root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		t.Expand(n)
		var next *Node
		for _, c := range n.Children {
			if c.Name == part {
				next = c
				break
			}
		}
		if next == nil {
			return nil
		}
		n = next
	}
	return n
}

// Dir returns the directory a new file should go into when n is selected.
func Dir(n *Node) string {
	if n == nil {
		return ""
	}
	if n.IsDir {
		return n.Path
	}
	return filepath.Dir(n.Path)
}

// ValidateName rejects names that would escape the directory.
func ValidateName(name string) error {
	if name == "" || name == "." || name == ".." {
		return errors.New("invalid name")
	}
	if strings.ContainsRune(name, 0) {
		return errors.New("invalid character in name")
	}
	for _, part := range strings.Split(filepath.ToSlash(name), "/") {
		if part == ".." {
			return errors.New("name must not contain ..")
		}
	}
	return nil
}

// CreateFile creates an empty file (and missing parent directories). name
// may contain slashes to create nested paths.
func CreateFile(dir, name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	p := filepath.Join(dir, filepath.FromSlash(name))
	if _, err := os.Stat(p); err == nil {
		return "", fmt.Errorf("%s already exists", name)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	return p, f.Close()
}

// CreateDir creates a directory (and parents).
func CreateDir(dir, name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	p := filepath.Join(dir, filepath.FromSlash(name))
	if _, err := os.Stat(p); err == nil {
		return "", fmt.Errorf("%s already exists", name)
	}
	return p, os.MkdirAll(p, 0o755)
}

// Rename renames path to newName within the same directory (or a relative
// sub-path). It refuses to overwrite.
func Rename(path, newName string) (string, error) {
	if err := ValidateName(newName); err != nil {
		return "", err
	}
	np := filepath.Join(filepath.Dir(path), filepath.FromSlash(newName))
	if np == path {
		return np, nil
	}
	if _, err := os.Stat(np); err == nil && !strings.EqualFold(np, path) {
		return "", fmt.Errorf("%s already exists", newName)
	}
	if err := os.MkdirAll(filepath.Dir(np), 0o755); err != nil {
		return "", err
	}
	return np, os.Rename(path, np)
}

// Delete removes a file or directory tree.
func Delete(path string) error { return os.RemoveAll(path) }
