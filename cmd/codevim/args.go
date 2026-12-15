package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"codevim/internal/app"
)

// cliArgs is the parsed command line.
type cliArgs struct {
	help      bool
	version   bool
	noSession bool
	keys      bool
	root      string
	files     []app.FileArg
	warnings  []string
}

const usage = `codevim — a minimal terminal code editor

Usage:
  codevim [options] [path[:line[:column]] ...]

Examples:
  codevim                 open the current directory (restores the last session)
  codevim .               same, explicitly
  codevim ./project       open a project directory
  codevim main.go         open a file
  codevim main.go:42      open a file at line 42
  codevim main.go:42:10   open a file at line 42, column 10
  codevim a.go b.go       open several files

Options:
  -h, --help       show this help
  -v, --version    print the version
  -n, --new        do not restore the previous session
      --keys       show what the terminal sends for each key (diagnose shortcuts)
      --           treat every following argument as a path

Files that do not exist are created when first saved.
Configuration: %s
`

// parseArgs interprets argv (without the program name). stat is os.Stat in
// production and a fake in tests.
func parseArgs(argv []string, cwd string, stat func(string) (os.FileInfo, error)) (*cliArgs, error) {
	c := &cliArgs{}
	var paths []string
	onlyPaths := false
	for _, arg := range argv {
		if !onlyPaths && strings.HasPrefix(arg, "-") && arg != "-" {
			switch arg {
			case "-h", "--help", "-help":
				c.help = true
			case "-v", "--version", "-version":
				c.version = true
			case "-n", "--new", "--no-session", "--clean":
				c.noSession = true
			case "--keys":
				c.keys = true
			case "--":
				onlyPaths = true
			default:
				return nil, fmt.Errorf("unknown option %s (see --help)", arg)
			}
			continue
		}
		paths = append(paths, arg)
	}
	abs := func(p string) string {
		if strings.HasPrefix(p, "~"+string(filepath.Separator)) || p == "~" {
			if home, err := os.UserHomeDir(); err == nil {
				p = filepath.Join(home, p[1:])
			}
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(cwd, p)
		}
		return filepath.Clean(p)
	}
	var dirs []string
	for _, p := range paths {
		if p == "" {
			continue
		}
		full := abs(p)
		if info, err := stat(full); err == nil {
			if info.IsDir() {
				dirs = append(dirs, full)
			} else {
				c.files = append(c.files, app.FileArg{Path: full})
			}
			continue
		}
		name, line, col, err := splitPosition(p)
		if err != nil {
			return nil, err
		}
		full = abs(name)
		if info, err := stat(full); err == nil && info.IsDir() {
			return nil, fmt.Errorf("%s is a directory", name)
		}
		c.files = append(c.files, app.FileArg{Path: full, Line: line, Col: col})
	}
	switch {
	case len(dirs) > 0:
		c.root = dirs[0]
		if len(dirs) > 1 {
			c.warnings = append(c.warnings, fmt.Sprintf("only one project directory can be open; using %s", dirs[0]))
		}
	case len(c.files) > 0:
		// The working directory is the project when the files are inside it;
		// otherwise the first file's directory is.
		c.root = cwd
		if rel, err := filepath.Rel(cwd, c.files[0].Path); err != nil || strings.HasPrefix(rel, "..") {
			c.root = filepath.Dir(c.files[0].Path)
		}
	default:
		c.root = cwd
	}
	return c, nil
}

// splitPosition splits "file:line[:col]". A path without a numeric suffix is
// returned unchanged.
func splitPosition(p string) (string, int, int, error) {
	parts := strings.Split(p, ":")
	nums := 0
	for i := len(parts) - 1; i > 0 && nums < 2; i-- {
		if _, err := strconv.Atoi(parts[i]); err != nil {
			break
		}
		nums++
	}
	if nums == 0 {
		return p, 0, 0, nil
	}
	name := strings.Join(parts[:len(parts)-nums], ":")
	if name == "" {
		return "", 0, 0, errors.New("missing file name before :line")
	}
	line, _ := strconv.Atoi(parts[len(parts)-nums])
	col := 0
	if nums == 2 {
		col, _ = strconv.Atoi(parts[len(parts)-1])
	}
	if line < 1 {
		return "", 0, 0, fmt.Errorf("invalid line number in %s", p)
	}
	if nums == 2 && col < 1 {
		return "", 0, 0, fmt.Errorf("invalid column in %s", p)
	}
	return name, line, col, nil
}
