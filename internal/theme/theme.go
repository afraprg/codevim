// Package theme defines UI color themes: three built-ins and user themes
// loaded from TOML files.
package theme

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/gdamore/tcell/v2"
)

// Style is a terminal-independent style. Colors are "#rrggbb", a color name
// ("red", "navy", ...), "color123", or "" / "default" for the terminal default.
type Style struct {
	Fg, Bg                                string
	Bold, Italic, Underline, Reverse, Dim bool
}

// Theme maps roles ("editor", "syntax.keyword", ...) to styles.
type Theme struct {
	Name   string
	Dark   bool
	Styles map[string]Style
}

// Get returns the style for a role. Dotted roles fall back to their parent
// ("sidebar.dir" → "sidebar"), and finally to "editor".
func (t *Theme) Get(role string) Style {
	for r := role; ; {
		if s, ok := t.Styles[r]; ok {
			return s
		}
		i := strings.LastIndexByte(r, '.')
		if i < 0 {
			break
		}
		r = r[:i]
	}
	return t.Styles["editor"]
}

// Has reports whether a role is defined exactly.
func (t *Theme) Has(role string) bool { _, ok := t.Styles[role]; return ok }

// ParseStyle parses "fg=#fff bg=#000 bold italic". A bare color is the fg.
func ParseStyle(s string) (Style, error) {
	var st Style
	for _, f := range strings.Fields(s) {
		lf := strings.ToLower(f)
		switch {
		case strings.HasPrefix(lf, "fg="):
			st.Fg = f[3:]
			if !ValidColor(st.Fg) {
				return st, fmt.Errorf("bad color %q", st.Fg)
			}
		case strings.HasPrefix(lf, "bg="):
			st.Bg = f[3:]
			if !ValidColor(st.Bg) {
				return st, fmt.Errorf("bad color %q", st.Bg)
			}
		case lf == "bold":
			st.Bold = true
		case lf == "italic":
			st.Italic = true
		case lf == "underline":
			st.Underline = true
		case lf == "reverse":
			st.Reverse = true
		case lf == "dim":
			st.Dim = true
		case ValidColor(f):
			st.Fg = f
		default:
			return st, fmt.Errorf("bad style attribute %q", f)
		}
	}
	return st, nil
}

// ValidColor reports whether c is "", "default", "#rgb", "#rrggbb",
// "colorN" (0-255) or a known color name.
func ValidColor(c string) bool {
	lc := strings.ToLower(c)
	switch {
	case lc == "" || lc == "default" || lc == "reset":
		return true
	case strings.HasPrefix(lc, "#"):
		h := lc[1:]
		if len(h) != 3 && len(h) != 6 {
			return false
		}
		for _, r := range h {
			if !strings.ContainsRune("0123456789abcdef", r) {
				return false
			}
		}
		return true
	case strings.HasPrefix(lc, "color"):
		n, err := strconv.Atoi(lc[5:])
		return err == nil && n >= 0 && n < 256
	}
	_, ok := tcell.ColorNames[lc]
	return ok
}

func styles(m map[string]string) map[string]Style {
	out := make(map[string]Style, len(m))
	for k, v := range m {
		st, err := ParseStyle(v)
		if err != nil {
			panic(err)
		}
		out[k] = st
	}
	return out
}

// Midnight is the default dark theme.
var Midnight = &Theme{Name: "midnight", Dark: true, Styles: styles(map[string]string{
	"editor":                 "fg=#d3d8e2 bg=#191d25",
	"editor.currentLine":     "bg=#21262f",
	"editor.selection":       "bg=#33415a",
	"editor.searchMatch":     "bg=#4a4330",
	"editor.searchCurrent":   "fg=#191d25 bg=#e5c07b",
	"editor.bracket":         "bg=#3d4a5f bold",
	"editor.secondaryCursor": "fg=#191d25 bg=#9fb3d1",
	"editor.whitespace":      "fg=#363c48",
	"editor.wrapMarker":      "fg=#4a5160",
	"accent":                 "fg=#7aa2d6",
	"scrollbar":              "fg=#3d4556",
	"gutter":                 "fg=#4c5466 bg=#191d25",
	"gutter.current":         "fg=#b8c0cc bg=#21262f",
	"tabs":                   "fg=#7d8596 bg=#14171d",
	"tabs.active":            "fg=#e6eaf0 bg=#191d25 bold",
	"tabs.activeUnfocused":   "fg=#b8c0cc bg=#191d25",
	"tabs.modified":          "fg=#e5c07b",
	"tabs.deleted":           "fg=#e06c75",
	"sidebar":                "fg=#aab2bf bg=#14171d",
	"sidebar.title":          "fg=#7d8596 bg=#14171d bold",
	"sidebar.dir":            "fg=#8fb0e0 bg=#14171d",
	"sidebar.selected":       "fg=#e6eaf0 bg=#2c3647",
	"sidebar.dropTarget":     "fg=#ffffff bg=#3b5278 bold",
	"sidebar.cut":            "fg=#5d6578 italic",
	"sidebar.selectedBlur":   "fg=#d3d8e2 bg=#222833",
	"sidebar.open":           "fg=#e6eaf0 bg=#14171d",
	"sidebar.guide":          "fg=#272c37",
	"git.modified":           "fg=#e5c07b",
	"git.added":              "fg=#98c379",
	"git.untracked":          "fg=#7fbf8f",
	"git.deleted":            "fg=#e06c75",
	"git.conflict":           "fg=#e06c75 bold",
	"git.ignored":            "fg=#5c6370",
	"statusbar":              "fg=#9aa3b2 bg=#14171d",
	"statusbar.accent":       "fg=#14171d bg=#7aa2d6 bold",
	"statusbar.error":        "fg=#ffffff bg=#b8434e",
	"statusbar.warn":         "fg=#14171d bg=#e5c07b",
	"statusbar.info":         "fg=#d3d8e2 bg=#14171d",
	"dialog":                 "fg=#d3d8e2 bg=#232833",
	"dialog.border":          "fg=#5d6578 bg=#232833",
	"dialog.title":           "fg=#e6eaf0 bg=#232833 bold",
	"dialog.input":           "fg=#e6eaf0 bg=#191d25",
	"dialog.selected":        "fg=#ffffff bg=#33415a",
	"dialog.match":           "fg=#e5c07b bold",
	"dialog.dim":             "fg=#7d8596 bg=#232833",
	"dialog.key":             "fg=#8fb0e0 bg=#232833",
	"dialog.shadow":          "fg=#3d4350 bg=#0d0f13",
	"dialog.button":          "fg=#d3d8e2 bg=#343b4b",
	"dialog.buttonFocus":     "fg=#14171d bg=#7aa2d6 bold",
	"dialog.buttonDanger":    "fg=#ffffff bg=#b8434e bold",
	"divider":                "fg=#2b313c bg=#191d25",
	"terminal":               "fg=#d3d8e2 bg=#14171d",
	"terminal.ansi0":         "fg=#2b313c",
	"terminal.ansi1":         "fg=#e06c75",
	"terminal.ansi2":         "fg=#98c379",
	"terminal.ansi3":         "fg=#e5c07b",
	"terminal.ansi4":         "fg=#7aa2d6",
	"terminal.ansi5":         "fg=#c792ea",
	"terminal.ansi6":         "fg=#7fd4e6",
	"terminal.ansi7":         "fg=#d3d8e2",
	"terminal.ansi8":         "fg=#5d6578",
	"terminal.ansi9":         "fg=#ef7a83",
	"terminal.ansi10":        "fg=#a9d38a",
	"terminal.ansi11":        "fg=#f0d399",
	"terminal.ansi12":        "fg=#9bbcf0",
	"terminal.ansi13":        "fg=#d7aef5",
	"terminal.ansi14":        "fg=#9be3f0",
	"terminal.ansi15":        "fg=#ffffff",
	"syntax.keyword":         "fg=#c792ea",
	"syntax.type":            "fg=#e8c27a",
	"syntax.function":        "fg=#7fb0f5",
	"syntax.string":          "fg=#a9d38a",
	"syntax.escape":          "fg=#7fd4e6",
	"syntax.number":          "fg=#f29766",
	"syntax.constant":        "fg=#f29766",
	"syntax.comment":         "fg=#677285 italic",
	"syntax.preproc":         "fg=#c792ea",
	"syntax.operator":        "fg=#7fd4e6",
	"syntax.punctuation":     "fg=#a3abbd",
	"syntax.builtin":         "fg=#7fb0f5",
	"syntax.tag":             "fg=#ef7a83",
	"syntax.attribute":       "fg=#e8c27a",
	"syntax.decorator":       "fg=#7fb0f5",
	"syntax.label":           "fg=#ef7a83",
	"syntax.regex":           "fg=#7fd4e6",
	"syntax.heading":         "fg=#7fb0f5 bold",
	"syntax.emphasis":        "italic",
	"syntax.strong":          "bold",
	"syntax.inserted":        "fg=#a9d38a",
	"syntax.deleted":         "fg=#ef7a83",
})}

// Daylight is the light theme.
var Daylight = &Theme{Name: "daylight", Styles: styles(map[string]string{
	"editor":                 "fg=#2a2e35 bg=#fbfbfa",
	"editor.currentLine":     "bg=#f0f1f3",
	"editor.selection":       "bg=#cddff9",
	"editor.searchMatch":     "bg=#f7e6a6",
	"editor.searchCurrent":   "fg=#000000 bg=#f2c94c",
	"editor.bracket":         "bg=#d7e3f4 bold",
	"editor.secondaryCursor": "fg=#fbfbfa bg=#4a6fa5",
	"editor.whitespace":      "fg=#d4d6da",
	"editor.wrapMarker":      "fg=#b8bcc4",
	"accent":                 "fg=#3d6db5",
	"scrollbar":              "fg=#b4bac5",
	"gutter":                 "fg=#a2a8b2 bg=#fbfbfa",
	"gutter.current":         "fg=#3b4048 bg=#f0f1f3",
	"tabs":                   "fg=#6b717c bg=#eef0f3",
	"tabs.active":            "fg=#1b1e23 bg=#fbfbfa bold",
	"tabs.activeUnfocused":   "fg=#3b4048 bg=#fbfbfa",
	"tabs.modified":          "fg=#b07800",
	"tabs.deleted":           "fg=#c0392b",
	"sidebar":                "fg=#3b4048 bg=#eef0f3",
	"sidebar.title":          "fg=#6b717c bg=#eef0f3 bold",
	"sidebar.dir":            "fg=#2f5d9e bg=#eef0f3",
	"sidebar.selected":       "fg=#000000 bg=#cddff9",
	"sidebar.dropTarget":     "fg=#000000 bg=#a9c6f5 bold",
	"sidebar.cut":            "fg=#a0a6b0 italic",
	"sidebar.selectedBlur":   "fg=#1b1e23 bg=#e3e6eb",
	"sidebar.open":           "fg=#000000 bg=#eef0f3",
	"sidebar.guide":          "fg=#d9dde3",
	"git.modified":           "fg=#9a6700",
	"git.added":              "fg=#2f7d32",
	"git.untracked":          "fg=#2f7d32",
	"git.deleted":            "fg=#c0392b",
	"git.conflict":           "fg=#c0392b bold",
	"git.ignored":            "fg=#a2a8b2",
	"statusbar":              "fg=#4b515b bg=#eef0f3",
	"statusbar.accent":       "fg=#ffffff bg=#3d6db5 bold",
	"statusbar.error":        "fg=#ffffff bg=#c0392b",
	"statusbar.warn":         "fg=#000000 bg=#f2c94c",
	"statusbar.info":         "fg=#2a2e35 bg=#eef0f3",
	"dialog":                 "fg=#2a2e35 bg=#ffffff",
	"dialog.border":          "fg=#9aa1ad bg=#ffffff",
	"dialog.title":           "fg=#000000 bg=#ffffff bold",
	"dialog.input":           "fg=#000000 bg=#f0f1f3",
	"dialog.selected":        "fg=#000000 bg=#cddff9",
	"dialog.match":           "fg=#b05a00 bold",
	"dialog.dim":             "fg=#80868f bg=#ffffff",
	"dialog.key":             "fg=#2f5d9e bg=#ffffff",
	"dialog.shadow":          "fg=#7f8590 bg=#d3d6dc",
	"dialog.button":          "fg=#2a2e35 bg=#e3e6eb",
	"dialog.buttonFocus":     "fg=#ffffff bg=#3d6db5 bold",
	"dialog.buttonDanger":    "fg=#ffffff bg=#c0392b bold",
	"divider":                "fg=#dcdfe4 bg=#fbfbfa",
	"terminal":               "fg=#2a2e35 bg=#eef0f3",
	"terminal.ansi0":         "fg=#2a2e35",
	"terminal.ansi1":         "fg=#c0392b",
	"terminal.ansi2":         "fg=#2f7d32",
	"terminal.ansi3":         "fg=#9a6700",
	"terminal.ansi4":         "fg=#2f5d9e",
	"terminal.ansi5":         "fg=#8e44ad",
	"terminal.ansi6":         "fg=#0f7b8a",
	"terminal.ansi7":         "fg=#6b717c",
	"terminal.ansi8":         "fg=#80868f",
	"terminal.ansi9":         "fg=#d64541",
	"terminal.ansi10":        "fg=#3a9a3e",
	"terminal.ansi11":        "fg=#b07800",
	"terminal.ansi12":        "fg=#3d6db5",
	"terminal.ansi13":        "fg=#a55cc4",
	"terminal.ansi14":        "fg=#1593a5",
	"terminal.ansi15":        "fg=#3b4048",
	"syntax.keyword":         "fg=#8a3ca8",
	"syntax.type":            "fg=#9c5f00",
	"syntax.function":        "fg=#2b5fbd",
	"syntax.string":          "fg=#387a2b",
	"syntax.escape":          "fg=#0b7f8f",
	"syntax.number":          "fg=#b4470d",
	"syntax.constant":        "fg=#b4470d",
	"syntax.comment":         "fg=#8a909b italic",
	"syntax.preproc":         "fg=#8a3ca8",
	"syntax.operator":        "fg=#0b7f8f",
	"syntax.punctuation":     "fg=#4b515b",
	"syntax.builtin":         "fg=#2b5fbd",
	"syntax.tag":             "fg=#b83227",
	"syntax.attribute":       "fg=#9c5f00",
	"syntax.decorator":       "fg=#2b5fbd",
	"syntax.label":           "fg=#b83227",
	"syntax.regex":           "fg=#0b7f8f",
	"syntax.heading":         "fg=#2b5fbd bold",
	"syntax.emphasis":        "italic",
	"syntax.strong":          "bold",
	"syntax.inserted":        "fg=#387a2b",
	"syntax.deleted":         "fg=#b83227",
})}

// Contrast is a high-contrast theme built from the 16 basic colors so it
// looks the same on terminals without 256-color or true-color support.
var Contrast = &Theme{Name: "contrast", Dark: true, Styles: styles(map[string]string{
	"editor":                 "fg=white bg=black",
	"editor.currentLine":     "bg=black",
	"editor.selection":       "fg=white bg=blue",
	"editor.searchMatch":     "fg=black bg=olive",
	"editor.searchCurrent":   "fg=black bg=yellow",
	"editor.bracket":         "fg=black bg=aqua bold",
	"editor.secondaryCursor": "fg=black bg=white",
	"editor.whitespace":      "fg=gray",
	"editor.wrapMarker":      "fg=gray",
	"accent":                 "fg=aqua",
	"scrollbar":              "fg=silver",
	"gutter":                 "fg=gray bg=black",
	"gutter.current":         "fg=yellow bg=black bold",
	"tabs":                   "fg=silver bg=black",
	"tabs.active":            "fg=black bg=white bold",
	"tabs.activeUnfocused":   "fg=white bg=black underline",
	"tabs.modified":          "fg=yellow bold",
	"tabs.deleted":           "fg=red",
	"sidebar":                "fg=white bg=black",
	"sidebar.title":          "fg=white bg=black bold underline",
	"sidebar.dir":            "fg=aqua bg=black bold",
	"sidebar.selected":       "fg=black bg=white",
	"sidebar.dropTarget":     "fg=black bg=aqua bold",
	"sidebar.cut":            "fg=gray italic",
	"sidebar.selectedBlur":   "fg=white bg=black underline",
	"sidebar.open":           "fg=yellow bg=black",
	"sidebar.guide":          "fg=gray",
	"git.modified":           "fg=yellow",
	"git.added":              "fg=lime",
	"git.untracked":          "fg=lime",
	"git.deleted":            "fg=red",
	"git.conflict":           "fg=red bold",
	"git.ignored":            "fg=gray",
	"statusbar":              "fg=black bg=white",
	"statusbar.accent":       "fg=white bg=blue bold",
	"statusbar.error":        "fg=white bg=red bold",
	"statusbar.warn":         "fg=black bg=yellow bold",
	"statusbar.info":         "fg=black bg=white",
	"dialog":                 "fg=white bg=black",
	"dialog.border":          "fg=white bg=black bold",
	"dialog.title":           "fg=yellow bg=black bold",
	"dialog.input":           "fg=white bg=navy",
	"dialog.selected":        "fg=black bg=white",
	"dialog.match":           "fg=yellow bold underline",
	"dialog.dim":             "fg=silver bg=black",
	"dialog.key":             "fg=aqua bg=black",
	"dialog.button":          "fg=black bg=silver",
	"dialog.buttonFocus":     "fg=black bg=yellow bold",
	"dialog.buttonDanger":    "fg=white bg=red bold",
	"divider":                "fg=white bg=black",
	"terminal":               "fg=white bg=black",
	"syntax.keyword":         "fg=yellow bold",
	"syntax.type":            "fg=aqua",
	"syntax.function":        "fg=fuchsia",
	"syntax.string":          "fg=lime",
	"syntax.escape":          "fg=aqua bold",
	"syntax.number":          "fg=red",
	"syntax.constant":        "fg=red",
	"syntax.comment":         "fg=silver italic",
	"syntax.preproc":         "fg=yellow",
	"syntax.operator":        "fg=white bold",
	"syntax.punctuation":     "fg=white",
	"syntax.builtin":         "fg=fuchsia",
	"syntax.tag":             "fg=yellow bold",
	"syntax.attribute":       "fg=aqua",
	"syntax.decorator":       "fg=fuchsia",
	"syntax.label":           "fg=red",
	"syntax.regex":           "fg=aqua",
	"syntax.heading":         "fg=yellow bold underline",
	"syntax.emphasis":        "italic",
	"syntax.strong":          "bold",
	"syntax.inserted":        "fg=lime",
	"syntax.deleted":         "fg=red",
})}

// Builtins lists the built-in themes.
var Builtins = []*Theme{Midnight, Daylight, Contrast}

type fileTheme struct {
	Name    string            `toml:"name"`
	Extends string            `toml:"extends"`
	Dark    *bool             `toml:"dark"`
	Colors  map[string]string `toml:"colors"`
}

// LoadFile loads a user theme. It extends a built-in ("midnight" by default).
func LoadFile(path string) (*Theme, error) {
	var ft fileTheme
	if _, err := toml.DecodeFile(path, &ft); err != nil {
		return nil, err
	}
	base := Midnight
	if ft.Extends != "" {
		base = Builtin(ft.Extends)
		if base == nil {
			return nil, fmt.Errorf("%s: unknown base theme %q", path, ft.Extends)
		}
	}
	t := &Theme{Name: ft.Name, Dark: base.Dark, Styles: map[string]Style{}}
	if t.Name == "" {
		t.Name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	if ft.Dark != nil {
		t.Dark = *ft.Dark
	}
	for k, v := range base.Styles {
		t.Styles[k] = v
	}
	for k, v := range ft.Colors {
		st, err := ParseStyle(v)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", path, k, err)
		}
		t.Styles[k] = st
	}
	return t, nil
}

// Builtin returns a built-in theme by name, or nil.
func Builtin(name string) *Theme {
	for _, t := range Builtins {
		if strings.EqualFold(t.Name, name) {
			return t
		}
	}
	return nil
}

// LoadAll returns built-ins plus every themes/*.toml in dir.
func LoadAll(dir string) ([]*Theme, []error) {
	all := append([]*Theme(nil), Builtins...)
	var errs []error
	entries, err := os.ReadDir(dir)
	if err != nil {
		return all, nil
	}
	var user []*Theme
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".toml" {
			continue
		}
		t, err := LoadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		user = append(user, t)
	}
	sort.Slice(user, func(i, j int) bool { return user[i].Name < user[j].Name })
	return append(all, user...), errs
}

// Find returns the theme with a name from a list, or nil.
func Find(list []*Theme, name string) *Theme {
	for _, t := range list {
		if strings.EqualFold(t.Name, name) {
			return t
		}
	}
	return nil
}
