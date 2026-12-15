// Package workspace models the project: a lazily loaded file tree,
// .gitignore rules and git status.
package workspace

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

type ignorePattern struct {
	re      *regexp.Regexp
	negate  bool
	dirOnly bool
}

type ignoreRules struct {
	base     string // directory the rules are relative to
	patterns []ignorePattern
}

// ParseIgnore parses .gitignore content whose patterns are relative to base.
func parseIgnore(base, content string) *ignoreRules {
	r := &ignoreRules{base: base}
	for _, line := range strings.Split(content, "\n") {
		if p, ok := compileIgnorePattern(strings.TrimRight(line, "\r")); ok {
			r.patterns = append(r.patterns, p)
		}
	}
	return r
}

func compileIgnorePattern(line string) (ignorePattern, bool) {
	// Trailing spaces are ignored unless escaped.
	for strings.HasSuffix(line, " ") && !strings.HasSuffix(line, "\\ ") {
		line = line[:len(line)-1]
	}
	if line == "" || strings.HasPrefix(line, "#") {
		return ignorePattern{}, false
	}
	var p ignorePattern
	switch {
	case strings.HasPrefix(line, "!"):
		p.negate = true
		line = line[1:]
	case strings.HasPrefix(line, `\!`), strings.HasPrefix(line, `\#`):
		line = line[1:]
	}
	if strings.HasSuffix(line, "/") {
		p.dirOnly = true
		line = strings.TrimRight(line, "/")
	}
	if line == "" {
		return ignorePattern{}, false
	}
	anchored := strings.Contains(line, "/")
	line = strings.TrimPrefix(line, "/")
	var sb strings.Builder
	sb.WriteString("^")
	if !anchored {
		sb.WriteString("(?:.*/)?")
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch c {
		case '*':
			if i+1 < len(line) && line[i+1] == '*' {
				// "**" forms.
				atStart := i == 0 || line[i-1] == '/'
				j := i + 2
				if atStart && j < len(line) && line[j] == '/' {
					sb.WriteString("(?:.*/)?")
					i = j
					continue
				}
				if atStart && j == len(line) {
					sb.WriteString(".*")
					i = j
					continue
				}
				sb.WriteString("[^/]*")
				i++
				continue
			}
			sb.WriteString("[^/]*")
		case '?':
			sb.WriteString("[^/]")
		case '[':
			end := strings.IndexByte(line[i+1:], ']')
			if end < 0 {
				sb.WriteString(`\[`)
				continue
			}
			class := line[i+1 : i+1+end]
			if strings.HasPrefix(class, "!") {
				class = "^" + class[1:]
			}
			sb.WriteString("[" + strings.ReplaceAll(class, `\`, `\\`) + "]")
			i += end + 1
		case '\\':
			if i+1 < len(line) {
				i++
				sb.WriteString(regexp.QuoteMeta(string(line[i])))
			}
		default:
			sb.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	sb.WriteString("$")
	re, err := regexp.Compile(sb.String())
	if err != nil {
		return ignorePattern{}, false
	}
	p.re = re
	return p, true
}

// match returns (matched, ignored) for a path relative to the rules' base.
func (r *ignoreRules) match(rel string, isDir bool) (bool, bool) {
	matched, ignored := false, false
	for _, p := range r.patterns {
		if p.dirOnly && !isDir {
			continue
		}
		if p.re.MatchString(rel) {
			matched = true
			ignored = !p.negate
		}
	}
	return matched, ignored
}

// Ignorer answers "is this path ignored?" using every .gitignore from the
// project root down to the file, plus .git/info/exclude and the user's
// global git excludes. It is safe for concurrent use.
type Ignorer struct {
	root    string
	enabled bool
	mu      sync.Mutex
	cache   map[string]*ignoreRules
	global  []*ignoreRules
}

// NewIgnorer creates an ignorer for a project root.
func NewIgnorer(root string, enabled bool) *Ignorer {
	ig := &Ignorer{root: root, enabled: enabled, cache: map[string]*ignoreRules{}}
	if !enabled {
		return ig
	}
	if data, err := os.ReadFile(filepath.Join(root, ".git", "info", "exclude")); err == nil {
		ig.global = append(ig.global, parseIgnore(root, string(data)))
	}
	if p := globalExcludesFile(); p != "" {
		if data, err := os.ReadFile(p); err == nil {
			ig.global = append(ig.global, parseIgnore(root, string(data)))
		}
	}
	return ig
}

func globalExcludesFile() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "git", "ignore")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".config", "git", "ignore")
	}
	return ""
}

func (ig *Ignorer) rulesFor(dir string) *ignoreRules {
	ig.mu.Lock()
	r, ok := ig.cache[dir]
	ig.mu.Unlock()
	if ok {
		return r
	}
	if data, err := os.ReadFile(filepath.Join(dir, ".gitignore")); err == nil {
		r = parseIgnore(dir, string(data))
	}
	ig.mu.Lock()
	ig.cache[dir] = r
	ig.mu.Unlock()
	return r
}

// Invalidate forgets cached rules (call after .gitignore files change).
func (ig *Ignorer) Invalidate() {
	ig.mu.Lock()
	ig.cache = map[string]*ignoreRules{}
	ig.mu.Unlock()
}

// Ignored reports whether path (absolute) is ignored. The .git directory is
// always ignored.
func (ig *Ignorer) Ignored(path string, isDir bool) bool {
	if filepath.Base(path) == ".git" {
		return true
	}
	if ig == nil || !ig.enabled {
		return false
	}
	rel, err := filepath.Rel(ig.root, path)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	// A path inside an excluded directory is excluded, and git does not let
	// a negation re-include it.
	for k := 1; k < len(parts); k++ {
		if ig.matchParts(parts[:k], true) {
			return true
		}
	}
	return ig.matchParts(parts, isDir)
}

func (ig *Ignorer) matchParts(parts []string, isDir bool) bool {
	rel := strings.Join(parts, "/")
	ignored := false
	for _, g := range ig.global {
		if m, ign := g.match(rel, isDir); m {
			ignored = ign
		}
	}
	// Apply the .gitignore of each directory from the root down to the
	// parent of the path; deeper files take precedence.
	dir := ig.root
	for i := 0; i < len(parts); i++ {
		if r := ig.rulesFor(dir); r != nil {
			if m, ign := r.match(strings.Join(parts[i:], "/"), isDir); m {
				ignored = ign
			}
		}
		dir = filepath.Join(dir, parts[i])
	}
	return ignored
}
