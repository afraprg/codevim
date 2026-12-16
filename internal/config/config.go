// Package config loads config.toml and resolves platform directories.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/BurntSushi/toml"
)

// Editor settings.
type Editor struct {
	TabWidth             int  `toml:"tab_width"`
	InsertSpaces         bool `toml:"insert_spaces"`
	DetectIndentation    bool `toml:"detect_indentation"`
	LineNumbers          bool `toml:"line_numbers"`
	HighlightCurrentLine bool `toml:"highlight_current_line"`
	AutoIndent           bool `toml:"auto_indent"`
	AutoCloseBrackets    bool `toml:"auto_close_brackets"`
	WordWrap             bool `toml:"word_wrap"`
	MouseEnabled         bool `toml:"mouse_enabled"`
	ScrollMargin         int  `toml:"scroll_margin"`
	ShowWhitespace       bool `toml:"show_whitespace"`
	MaxHighlightBytes    int  `toml:"max_highlight_bytes"`
	TrimTrailingSpace    bool `toml:"trim_trailing_whitespace"`
	FinalNewline         bool `toml:"insert_final_newline"`
	Suggestions          bool `toml:"suggestions"`
	ParameterHints       bool `toml:"parameter_hints"`
}

// Appearance settings.
type Appearance struct {
	Theme            string `toml:"theme"`
	SidebarVisible   bool   `toml:"sidebar_visible"`
	SidebarWidth     int    `toml:"sidebar_width"`
	StatusBarVisible bool   `toml:"status_bar_visible"`
	TabBarVisible    bool   `toml:"tab_bar_visible"`
	GitStatus        bool   `toml:"git_status"`
}

// Files settings.
type Files struct {
	RestoreSession      bool `toml:"restore_session"`
	ConfirmUnsavedClose bool `toml:"confirm_unsaved_close"`
	RespectGitignore    bool `toml:"respect_gitignore"`
	ShowHidden          bool `toml:"show_hidden"`
}

// Search settings.
type Search struct {
	CaseSensitive bool     `toml:"case_sensitive"`
	Exclude       []string `toml:"exclude"`
	UseRipgrep    bool     `toml:"use_ripgrep"`
	MaxResults    int      `toml:"max_results"`
}

// Terminal settings.
type Terminal struct {
	Shell  string `toml:"shell"`
	Height int    `toml:"height"`
}

// Config is the full configuration.
type Config struct {
	Editor     Editor     `toml:"editor"`
	Appearance Appearance `toml:"appearance"`
	Files      Files      `toml:"files"`
	Search     Search     `toml:"search"`
	Terminal   Terminal   `toml:"terminal"`
}

// Default returns the built-in defaults.
func Default() Config {
	return Config{
		Editor: Editor{
			TabWidth: 4, InsertSpaces: true, DetectIndentation: true, LineNumbers: true,
			HighlightCurrentLine: true, AutoIndent: true, AutoCloseBrackets: true, Suggestions: true, ParameterHints: true,
			MouseEnabled: true, ScrollMargin: 3, MaxHighlightBytes: 4 << 20,
		},
		Appearance: Appearance{Theme: "midnight", SidebarVisible: true, SidebarWidth: 30, StatusBarVisible: true, TabBarVisible: true, GitStatus: true},
		Files:      Files{RestoreSession: true, ConfirmUnsavedClose: true, RespectGitignore: true},
		Search: Search{
			Exclude:    []string{".git", "node_modules", "vendor", ".hg", ".svn", ".idea", ".venv", "__pycache__", "dist", "target"},
			UseRipgrep: true, MaxResults: 2000,
		},
		Terminal: Terminal{Height: 12},
	}
}

// Dir returns the configuration directory.
//
//	$CODEVIM_CONFIG_DIR, else
//	Windows: %AppData%\codevim
//	others:  $XDG_CONFIG_HOME/codevim or ~/.config/codevim
func Dir() string {
	if d := os.Getenv("CODEVIM_CONFIG_DIR"); d != "" {
		return d
	}
	if runtime.GOOS == "windows" {
		if d := os.Getenv("AppData"); d != "" {
			return filepath.Join(d, "codevim")
		}
	}
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "codevim")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "codevim-config")
	}
	return filepath.Join(home, ".config", "codevim")
}

// StateDir returns where sessions and recent files are stored.
func StateDir() string {
	if d := os.Getenv("CODEVIM_STATE_DIR"); d != "" {
		return d
	}
	if runtime.GOOS == "windows" {
		if d := os.Getenv("LocalAppData"); d != "" {
			return filepath.Join(d, "codevim")
		}
	}
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "codevim")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "codevim-state")
	}
	return filepath.Join(home, ".local", "state", "codevim")
}

// Path returns the path of a file in the config directory.
func Path(name string) string { return filepath.Join(Dir(), name) }

// Load reads a config file over the defaults. A missing file yields the
// defaults. Unknown keys are returned as warnings, not errors.
func Load(path string) (Config, []string, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil, nil
	}
	if err != nil {
		return cfg, nil, err
	}
	return Parse(string(data))
}

// Parse decodes TOML text over the defaults.
func Parse(data string) (Config, []string, error) {
	cfg := Default()
	md, err := toml.Decode(data, &cfg)
	if err != nil {
		return Default(), nil, err
	}
	var warnings []string
	for _, k := range md.Undecoded() {
		warnings = append(warnings, fmt.Sprintf("unknown setting %q", k.String()))
	}
	warnings = append(warnings, cfg.validate()...)
	return cfg, warnings, nil
}

func (c *Config) validate() []string {
	var w []string
	if c.Editor.TabWidth < 1 || c.Editor.TabWidth > 16 {
		w = append(w, fmt.Sprintf("tab_width %d out of range, using 4", c.Editor.TabWidth))
		c.Editor.TabWidth = 4
	}
	if c.Editor.ScrollMargin < 0 {
		c.Editor.ScrollMargin = 0
	}
	if c.Appearance.SidebarWidth < 12 {
		c.Appearance.SidebarWidth = 12
	}
	if c.Search.MaxResults <= 0 {
		c.Search.MaxResults = 2000
	}
	if c.Terminal.Height < 4 {
		c.Terminal.Height = 4
	}
	return w
}

// Template is written when the user opens a config that does not exist.
const Template = `# codevim configuration. Delete a line to get the default back.
# Changes apply after "Reload Settings" (command palette) or a restart.

[editor]
tab_width = 4
insert_spaces = true
detect_indentation = true      # follow the file's existing indentation
line_numbers = true
highlight_current_line = true
auto_indent = true
auto_close_brackets = true
suggestions = true             # show code suggestions while typing (Ctrl+Space always does)
parameter_hints = true         # show a function's parameters after typing "(" (Ctrl+K I always does)
word_wrap = false
mouse_enabled = true
scroll_margin = 3
show_whitespace = false
max_highlight_bytes = 4194304  # larger files are shown without highlighting
trim_trailing_whitespace = false
insert_final_newline = false

[appearance]
theme = "midnight"             # midnight, daylight, contrast, or a file in themes/
sidebar_visible = true
sidebar_width = 30
status_bar_visible = true
tab_bar_visible = true
git_status = true

[files]
restore_session = true
confirm_unsaved_close = true
respect_gitignore = true
show_hidden = false

[search]
case_sensitive = false
exclude = [".git", "node_modules", "vendor", ".hg", ".svn", ".idea", ".venv", "__pycache__", "dist", "target"]
use_ripgrep = true
max_results = 2000

[terminal]
shell = ""                     # empty: $SHELL
height = 12
`

// KeybindingsTemplate is written when the user opens keybindings.toml.
const KeybindingsTemplate = `# codevim keybindings. Each entry replaces all default keys for a command.
# Run "Keyboard Shortcuts" (Ctrl+K H) to see command ids and current keys.
#
# Syntax: modifiers ctrl, alt (option), shift, cmd (super) joined with "+";
# a sequence is chords separated by spaces, e.g. "ctrl+k f".
#
# "edit.redo" = ["ctrl+shift+z", "ctrl+y"]
# "nav.gotoLine" = []            # unbind
#
# [explorer]                     # keys used while the file explorer has focus
# "explorer.newFile" = ["n", "alt+insert"]
`

// EnsureFile creates path with content if it does not exist.
func EnsureFile(path, content string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strings.TrimLeft(content, "\n")), 0o644)
}
