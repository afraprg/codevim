// Package session persists per-project editor state (open files, cursors,
// layout of the explorer) and the global list of recent files.
package session

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// FileState is the restorable state of an open file.
type FileState struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Col     int    `json:"col"`
	TopLine int    `json:"top_line"`
}

// Session is the restorable state of a project.
type Session struct {
	Root           string      `json:"root"`
	Files          []FileState `json:"files"`
	Active         int         `json:"active"`
	SidebarVisible bool        `json:"sidebar_visible"`
	Expanded       []string    `json:"expanded"`
	Saved          time.Time   `json:"saved"`
}

func fileFor(stateDir, root string) string {
	sum := sha1.Sum([]byte(root))
	return filepath.Join(stateDir, "sessions", hex.EncodeToString(sum[:8])+".json")
}

// Load reads the session for root. A missing session returns nil, nil.
func Load(stateDir, root string) (*Session, error) {
	data, err := os.ReadFile(fileFor(stateDir, root))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s Session
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	if s.Root != root {
		return nil, nil
	}
	return &s, nil
}

// Save writes the session for its root.
func Save(stateDir string, s *Session) error {
	s.Saved = time.Now()
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(fileFor(stateDir, s.Root), data)
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// MaxRecent is the number of recent files remembered.
const MaxRecent = 50

// Recent is the global most-recently-used file list (most recent first).
type Recent struct {
	Files []string `json:"files"`
	path  string
}

// LoadRecent reads the recent files list.
func LoadRecent(stateDir string) *Recent {
	r := &Recent{path: filepath.Join(stateDir, "recent.json")}
	if data, err := os.ReadFile(r.path); err == nil {
		_ = json.Unmarshal(data, r)
	}
	return r
}

// Add moves path to the front.
func (r *Recent) Add(path string) {
	out := []string{path}
	for _, p := range r.Files {
		if p != path {
			out = append(out, p)
		}
	}
	if len(out) > MaxRecent {
		out = out[:MaxRecent]
	}
	r.Files = out
}

// Remove drops a path.
func (r *Recent) Remove(path string) {
	out := r.Files[:0]
	for _, p := range r.Files {
		if p != path {
			out = append(out, p)
		}
	}
	r.Files = out
}

// Rank returns how recent path is (0 = most recent) or -1.
func (r *Recent) Rank(path string) int {
	for i, p := range r.Files {
		if p == path {
			return i
		}
	}
	return -1
}

// Save writes the list.
func (r *Recent) Save() error {
	if r.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(r.path, data)
}
