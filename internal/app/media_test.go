package app

// README media: the hero screenshot and the demo recording are frames of the
// real application, driven by a script on a simulated screen and drawn as
// HTML. docs/media/render.sh turns them into docs/images/hero.png and
// docs/images/demo.gif with headless Chrome and ffmpeg:
//
//	docs/media/render.sh
//
// The test itself only writes HTML frames and is skipped unless
// CODEVIM_MEDIA=<dir> is set.

import (
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
)

func TestReadmeMedia(t *testing.T) {
	out := os.Getenv("CODEVIM_MEDIA")
	if out == "" {
		t.Skip("set CODEVIM_MEDIA=<dir> to render the README media (see docs/media/render.sh)")
	}
	if runtime.GOOS == "windows" {
		t.Skip("the demo runs a shell in the terminal panel")
	}
	if err := os.MkdirAll(filepath.Join(out, "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A quiet, predictable shell for the terminal panel.
	zdot := t.TempDir()
	writeFile(t, filepath.Join(zdot, ".zshrc"), "PROMPT='%F{blue}%1~%f %F{green}❯%f '\nunsetopt PROMPT_SP\n")
	t.Setenv("ZDOTDIR", zdot)
	t.Setenv("TERM_PROGRAM", "")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(zdot, "gitconfig"))
	writeFile(t, filepath.Join(zdot, "gitconfig"), "[color]\n\tui = always\n[advice]\n\tdetachedHead = false\n")

	t.Run("hero", func(t *testing.T) { recordHero(t, out) })
	t.Run("demo", func(t *testing.T) { recordDemo(t, out) })
}

// --- the scripts ---------------------------------------------------------------

func mediaHarness(t *testing.T, root string, w, h int) *recorder {
	hr := newHarness(t, root)
	hr.resize(w, h)
	hr.do(func(a *App) {
		a.extKeys = true // show the GoLand keys, as a modern terminal delivers them
		a.cfg.Search.UseRipgrep = false
		a.cfg.Terminal.Shell = "/bin/zsh"
		a.explorer.visible = true
	})
	return &recorder{h: hr, t: t, title: filepath.Base(root) + " — codevim"}
}

func recordHero(t *testing.T, out string) {
	root := mediaProject(t)
	r := mediaHarness(t, root, 118, 36)
	h := r.h
	h.do(func(a *App) {
		a.statusText = ""
		for _, d := range []string{"cmd", "cmd/server", "internal", "web", "web/src"} {
			if n := a.tree.Reveal(filepath.Join(root, d)); n != nil {
				a.tree.Expand(n)
			}
		}
		if err := a.openFile(filepath.Join(root, "cmd", "server", "main.go"), 0, 0); err != nil {
			t.Fatal(err)
		}
	})
	h.press("ctrl+k \\")
	h.do(func(a *App) {
		if err := a.openFile(filepath.Join(root, "web", "src", "orders.ts"), 9, 1); err != nil {
			t.Fatal(err)
		}
	})
	h.press("alt+f12")
	r.waitFor("shop ❯", 10*time.Second)
	h.typeText("git status -s && go test ./...\n")
	r.waitForRE(goTestOK, 90*time.Second)
	h.do(func(a *App) {
		a.term.height = 10
		a.activePane = a.firstPane()
		a.focus = focusEditor
		v := a.activeView()
		v.SetCursor(editorPos(23, 9))
		v.ScrollToCursor()
		a.cfg.Editor.Suggestions = true
	})
	// Suggestions for the request, from the type checker.
	h.press("end")
	h.press("enter")
	h.typeText("r.Co")
	r.waitFor("Cookie(name string)", 60*time.Second)
	h.do(func(a *App) { a.statusText = "" })
	time.Sleep(150 * time.Millisecond) // highlighting
	r.snap(0)
	r.writeStill(filepath.Join(out, "hero.html"))
}

func recordDemo(t *testing.T, out string) {
	root := mediaProject(t)
	r := mediaHarness(t, root, 100, 30)
	main := filepath.Join(root, "cmd", "server", "main.go")

	r.snap(1600 * time.Millisecond) // the start screen, with its tip
	r.h.do(func(a *App) { a.statusText = "" })

	// Find a file.
	r.key("ctrl+shift+n", "Search files", 500*time.Millisecond)
	r.typeSlow("main", 900*time.Millisecond)
	r.key("enter", "", 1200*time.Millisecond)

	// Go to the line, then rename `mux` with multiple carets.
	line := 1 + strings.Count(fileBefore(t, main, "\tmux := http.NewServeMux()"), "\n")
	r.key("ctrl+g", "Go to line", 400*time.Millisecond)
	r.typeSlow(fmt.Sprintf("%d:5", line), 600*time.Millisecond) // after the tab
	r.key("enter", "", 700*time.Millisecond)
	r.key("alt+j", "Select next occurrence", 700*time.Millisecond)
	r.key("alt+j", "Select next occurrence", 700*time.Millisecond)
	r.key("alt+j", "Select next occurrence", 900*time.Millisecond)
	r.typeSlow("router", 900*time.Millisecond)
	r.key("esc", "", 300*time.Millisecond)
	r.key("ctrl+s", "Save", 1100*time.Millisecond)

	// Suggestions are on from here; load the package's imports meanwhile.
	r.h.do(func(a *App) {
		a.cfg.Editor.Suggestions = true
		a.cfg.Editor.ParameterHints = true
		a.warmGo(a.activeTab().ds)
	})

	// Code suggestions: what the log package has, with signatures.
	logLine := 1 + strings.Count(fileBefore(t, main, "\tlog.Println(\"listening"), "\n")
	r.key("ctrl+g", "Go to line", 300*time.Millisecond)
	r.typeSlow(fmt.Sprint(logLine), 400*time.Millisecond)
	r.key("enter", "", 400*time.Millisecond)
	r.key("ctrl+alt+enter", "New line above", 500*time.Millisecond)
	r.typeSlow("log.", 0)
	r.waitFor("Fatalf(format string, v ...any)", 60*time.Second)
	r.snap(1500 * time.Millisecond)
	r.typeSlow("pri", 900*time.Millisecond)
	r.key("down", "", 500*time.Millisecond)
	r.key("down", "", 700*time.Millisecond)
	r.key("enter", "Insert suggestion", 0)
	r.waitFor("v ...any", 30*time.Second) // parameter info
	r.snap(900 * time.Millisecond)
	r.typeSlow(`"routes ready"`, 600*time.Millisecond)
	r.key("ctrl+s", "Save", 1000*time.Millisecond)

	// Extract Variable (Go): pick the expression, name it.
	r.h.do(func(a *App) { a.cfg.Editor.Suggestions, a.cfg.Editor.ParameterHints = false, false })
	before := fileBefore(t, main, "50)")
	col := 1 + 8 + len(before[strings.LastIndex(before, "\n")+1:]) - 2 // after two tabs
	r.key("ctrl+g", "Go to line", 300*time.Millisecond)
	r.typeSlow(fmt.Sprintf("%d:%d", 1+strings.Count(before, "\n"), col), 400*time.Millisecond)
	r.key("enter", "", 500*time.Millisecond)
	r.key("ctrl+alt+v", "Extract variable", 0)
	r.waitFor("Name for 50", 30*time.Second)
	r.snap(600 * time.Millisecond)
	r.typeSlow("limit", 700*time.Millisecond)
	r.key("enter", "", 0)
	r.waitFor("limit := 50", 30*time.Second)
	r.snap(1800 * time.Millisecond)
	r.key("ctrl+s", "Save", 300*time.Millisecond)

	// Change Signature (TypeScript): a new parameter, and every call passes it.
	r.key("ctrl+shift+n", "Search files", 400*time.Millisecond)
	r.typeSlow("orders.ts", 700*time.Millisecond)
	r.key("enter", "", 900*time.Millisecond)
	r.key("ctrl+g", "Go to line", 300*time.Millisecond)
	tsLine := 1 + strings.Count(fileBefore(t, filepath.Join(root, "web", "src", "orders.ts"), "export async function"), "\n")
	r.typeSlow(fmt.Sprintf("%d:23", tsLine), 400*time.Millisecond)
	r.key("enter", "", 600*time.Millisecond)
	r.key("ctrl+f6", "Change signature", 0)
	r.waitFor("1 call to update", 30*time.Second)
	r.snap(1000 * time.Millisecond)
	r.key("down", "", 400*time.Millisecond)
	r.key("ctrl+n", "Add parameter", 500*time.Millisecond)
	r.typeSlow("limit", 300*time.Millisecond)
	r.key("tab", "", 200*time.Millisecond)
	r.typeSlow("number", 300*time.Millisecond)
	r.key("tab", "", 200*time.Millisecond)
	r.typeSlow("50", 1600*time.Millisecond)
	r.key("enter", "Refactor", 0)
	r.waitFor("limit: number", 30*time.Second)
	r.snap(1400 * time.Millisecond)
	r.key("ctrl+s", "Save", 400*time.Millisecond)
	r.key("ctrl+shift+n", "Search files", 300*time.Millisecond)
	r.typeSlow("dashboard", 500*time.Millisecond)
	r.key("enter", "", 0)
	r.waitFor("fetchOrders('open', 50)", 10*time.Second)
	r.snap(1800 * time.Millisecond)

	// Extract Method (Python): the results come back as a tuple.
	r.key("ctrl+shift+n", "Search files", 300*time.Millisecond)
	r.typeSlow("report", 500*time.Millisecond)
	r.key("enter", "", 900*time.Millisecond)
	r.key("ctrl+g", "Go to line", 300*time.Millisecond)
	pyLine := 1 + strings.Count(fileBefore(t, filepath.Join(root, "scripts", "report.py"), "    paid ="), "\n")
	r.typeSlow(fmt.Sprintf("%d:5", pyLine), 400*time.Millisecond)
	r.key("enter", "", 400*time.Millisecond)
	r.key("shift+down", "Select lines", 300*time.Millisecond)
	r.key("shift+down", "Select lines", 800*time.Millisecond)
	r.overlay = keyCaps("ctrl+k shift+m") + "\x00Extract method"
	r.h.press("ctrl+k")
	r.h.typeText("M")
	r.waitFor("Extract Method", 30*time.Second)
	r.snap(1300 * time.Millisecond)
	r.typeSlow("paid_orders", 800*time.Millisecond)
	r.key("enter", "", 0)
	r.waitFor("def paid_orders(orders):", 30*time.Second)
	r.snap(2600 * time.Millisecond)
	r.key("ctrl+s", "Save", 300*time.Millisecond)

	// The terminal: what changed, and the Go side still builds.
	r.key("alt+f12", "Terminal", 0)
	r.waitFor("shop ❯", 10*time.Second)
	r.snap(600 * time.Millisecond)
	r.typeSlow("git status -s && go test ./...", 200*time.Millisecond)
	r.key("enter", "", 0)
	r.waitForRE(goTestOK, 90*time.Second)
	r.snap(3500 * time.Millisecond)

	r.writeFrames(filepath.Join(out, "demo"))
}

// fileBefore returns the part of the file before marker.
func fileBefore(t *testing.T, path, marker string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(string(b), marker)
	if i < 0 {
		t.Fatalf("%s: no %q", path, marker)
	}
	return string(b[:i])
}

// mediaProject is a small Go service in a git repository with a modified and
// an untracked file, so the explorer shows git state.
func mediaProject(t *testing.T) string {
	root := filepath.Join(t.TempDir(), "shop")
	files := map[string]string{
		"go.mod":      "module example.com/shop\n\ngo 1.25\n",
		"Makefile":    "run:\n\tgo run ./cmd/server\n\ntest:\n\tgo test ./...\n",
		"README.md":   "# Shop\n\nA small **order service**.\n\n- `make run` starts it on :8080\n- `make test` runs the tests\n",
		"docs/api.md": "# API\n\n`GET /orders` lists the latest orders.\n",
		"cmd/server/main.go": `package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"

	"example.com/shop/internal"
)

// main starts the HTTP server and waits for it to stop.
func main() {
	store, err := internal.Open("orders.db")
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer store.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("/orders", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		orders, err := store.List(ctx, 50)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		fmt.Fprintf(w, "%d orders\n", len(orders))
	})
	log.Println("listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", mux))
}
`,
		"internal/store.go": `package internal

import (
	"context"
	"errors"
)

// Store keeps orders.
type Store struct {
	path   string
	closed bool
}

// Open opens the store at path.
func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("store: empty path")
	}
	return &Store{path: path}, nil
}

// Close releases the store.
func (s *Store) Close() error {
	s.closed = true
	return nil
}

// List returns up to n of the latest orders.
func (s *Store) List(ctx context.Context, n int) ([]string, error) {
	if s.closed {
		return nil, errors.New("store: closed")
	}
	return nil, ctx.Err() // TODO: read the orders table
}
`,
		"internal/store_test.go": `package internal

import (
	"context"
	"testing"
)

func TestList(t *testing.T) {
	s, err := Open("orders.db")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(context.Background(), 10); err != nil {
		t.Fatal(err)
	}
}

func TestOpenEmptyPath(t *testing.T) {
	if _, err := Open(""); err == nil {
		t.Fatal("want an error")
	}
}
`,
	}
	bt := "`"
	files["web/src/api.ts"] = "export const api = {\n  get: (path: string) => fetch('/api' + path),\n}\n"
	files["web/src/orders.ts"] = `import { api } from './api'

export interface Order {
  id: string
  total: number
  status: 'open' | 'paid'
}

// fetchOrders loads the latest orders with a status.
export async function fetchOrders(status: string): Promise<Order[]> {
  const res = await api.get(` + bt + `/orders?status=${status}` + bt + `)
  return res.json()
}

export function totalOf(orders: Order[]): number {
  return orders.reduce((sum, o) => sum + o.total, 0)
}
`
	files["web/src/dashboard.ts"] = `import { fetchOrders, totalOf } from './orders'

export async function render(el: HTMLElement) {
  const open = await fetchOrders('open')
  el.textContent = ` + bt + `${open.length} open, ${totalOf(open)} in total` + bt + `
}
`
	files["scripts/report.py"] = `import json
import sys


def main(path):
    with open(path) as f:
        orders = json.load(f)

    paid = [o for o in orders if o["status"] == "paid"]
    total = sum(o["total"] for o in paid)
    print(f"{len(paid)} paid orders, {total:.2f} in total")


if __name__ == "__main__":
    main(sys.argv[1])
`
	for name, content := range files {
		writeFile(t, filepath.Join(root, name), content)
	}
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=demo", "GIT_AUTHOR_EMAIL=demo@example.com",
			"GIT_COMMITTER_NAME=demo", "GIT_COMMITTER_EMAIL=demo@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("add", ".")
	git("commit", "-q", "-m", "Order service")
	// Work in progress: a changed comment and a new file.
	store := filepath.Join(root, "internal", "store.go")
	b, _ := os.ReadFile(store)
	writeFile(t, store, strings.Replace(string(b), "// Store keeps orders.", "// Store keeps orders on disk.", 1))
	writeFile(t, filepath.Join(root, "internal", "cache.go"), "package internal\n\n// Cache keeps recent orders in memory.\ntype Cache struct {\n\titems map[string]string\n}\n")
	return root
}

// --- recording -------------------------------------------------------------------

type mediaFrame struct {
	html string
	dur  time.Duration
}

type recorder struct {
	h       *harness
	t       *testing.T
	title   string
	overlay string // the key and action shown at the bottom of the window
	frames  []mediaFrame
}

// key presses keys, shows them with what they do, and holds the frame.
func (r *recorder) key(keys, label string, hold time.Duration) {
	r.overlay = ""
	if label != "" {
		r.overlay = keyCaps(keys) + "\x00" + label
	}
	r.h.press(keys)
	time.Sleep(40 * time.Millisecond) // async work (highlighting, results)
	r.snap(max(hold, 120*time.Millisecond))
}

// typeSlow types text one character per frame, like a person. The key
// overlay stays while typing into a dialog it opened, and goes otherwise.
func (r *recorder) typeSlow(text string, hold time.Duration) {
	r.h.do(func(a *App) {
		if a.dialog == nil && a.focus != focusFind {
			r.overlay = ""
		}
	})
	for i, c := range text {
		r.h.typeText(string(c))
		d := 75 * time.Millisecond
		if c == ' ' {
			d = 110 * time.Millisecond
		}
		if i == len(text)-1 {
			d = max(d, hold)
		}
		r.snap(d)
	}
}

// walkTo moves the explorer cursor to path with the arrow keys, opening
// folders on the way with →.
func (r *recorder) walkTo(path string, per time.Duration) {
	for range 60 {
		var cur, want int
		target := path
		var expanded bool
		r.h.do(func(a *App) {
			a.draw()
			want = -1
			// The deepest visible ancestor (or path itself).
			for p := path; ; p = filepath.Dir(p) {
				for i, n := range a.explorer.rows {
					if n.Path == p {
						target, want, expanded = p, i, n.Expanded
					}
				}
				if want >= 0 || p == a.root || p == filepath.Dir(p) {
					break
				}
			}
			cur = a.explorer.sel
		})
		switch {
		case want < 0:
			r.t.Fatalf("%s is not in the explorer", path)
		case want != cur && want > cur:
			r.h.press("down")
		case want != cur:
			r.h.press("up")
		case target == path:
			return
		case !expanded:
			r.h.press("right")
		default:
			r.t.Fatalf("cannot reach %s", path)
		}
		r.snap(per)
	}
}

// goTestOK matches the line go test prints for the passing package.
var goTestOK = regexp.MustCompile(`ok\s+example\.com/shop/internal\s+\d`)

func (r *recorder) waitForRE(re *regexp.Regexp, timeout time.Duration) {
	r.t.Helper()
	deadline := time.Now().Add(timeout)
	for !re.MatchString(r.h.screenText()) {
		if time.Now().After(deadline) {
			r.t.Fatalf("waiting for %s:\n%s", re, r.h.screenText())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (r *recorder) waitFor(text string, timeout time.Duration) {
	r.t.Helper()
	deadline := time.Now().Add(timeout)
	for !strings.Contains(r.h.screenText(), text) {
		if time.Now().After(deadline) {
			r.t.Fatalf("waiting for %q:\n%s", text, r.h.screenText())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// snap records the current screen for d; an unchanged screen extends the
// previous frame.
func (r *recorder) snap(d time.Duration) {
	var page string
	r.h.do(func(a *App) {
		a.draw()
		page = renderWindow(r.h.s, a, r.title, r.overlay)
	})
	if n := len(r.frames); n > 0 && r.frames[n-1].html == page {
		r.frames[n-1].dur += d
		return
	}
	r.frames = append(r.frames, mediaFrame{page, d})
}

func (r *recorder) writeStill(path string) {
	if err := os.WriteFile(path, []byte(r.frames[len(r.frames)-1].html), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// writeFrames writes NNNN.html per frame and frames.txt with "name seconds"
// lines for the renderer.
func (r *recorder) writeFrames(dir string) {
	var list strings.Builder
	var total time.Duration
	for i, f := range r.frames {
		name := fmt.Sprintf("%04d", i)
		if err := os.WriteFile(filepath.Join(dir, name+".html"), []byte(f.html), 0o644); err != nil {
			r.t.Fatal(err)
		}
		fmt.Fprintf(&list, "%s %.3f\n", name, max(f.dur, 40*time.Millisecond).Seconds())
		total += f.dur
	}
	if err := os.WriteFile(filepath.Join(dir, "frames.txt"), []byte(list.String()), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.t.Logf("%d frames, %.1fs", len(r.frames), total.Seconds())
}

// keyCaps turns "ctrl+shift+n" into "Ctrl\x01Shift\x01N" for the overlay.
func keyCaps(keys string) string {
	var caps []string
	for _, chord := range strings.Fields(keys) {
		for _, p := range strings.Split(chord, "+") {
			switch p {
			case "ctrl", "alt", "shift", "esc", "enter", "tab", "up", "down", "left", "right":
				p = strings.ToUpper(p[:1]) + p[1:]
			default:
				p = strings.ToUpper(p)
			}
			caps = append(caps, p)
		}
	}
	return strings.Join(caps, "\x01")
}

// --- drawing ---------------------------------------------------------------------

// renderWindow draws the screen as an HTML page: a window with a title bar,
// the terminal grid, and the key overlay. Cells sit on an exact grid; box
// drawing is drawn with CSS so lines meet across cells.
func renderWindow(s tcell.SimulationScreen, a *App, title, overlay string) string {
	cells, w, h := s.GetContents()
	baseFg, baseBg, _ := a.st.get("editor").Decompose()
	hex := func(c, def tcell.Color) string {
		if c == tcell.ColorDefault || !c.Valid() {
			c = def
		}
		r, g, b := c.RGB()
		return fmt.Sprintf("#%02x%02x%02x", r, g, b)
	}
	chrome := hex(fgOf(a.st.get("statusbar")), baseFg)
	_, chromeBg, _ := a.st.get("statusbar").Decompose()

	classes := map[string]string{}
	var css strings.Builder
	class := func(decl string) string {
		if c, ok := classes[decl]; ok {
			return c
		}
		c := fmt.Sprintf("c%d", len(classes))
		classes[decl] = c
		fmt.Fprintf(&css, ".%s{%s}\n", c, decl)
		return c
	}

	cx, cy, cursorOn := s.GetCursor()
	block := a.focus == focusTerminal
	var bgs, text strings.Builder
	for y := 0; y < h; y++ {
		// Backgrounds as runs.
		for x := 0; x < w; {
			_, bg, attr := cells[y*w+x].Style.Decompose()
			fg, _, _ := cells[y*w+x].Style.Decompose()
			col := hex(bg, baseBg)
			if attr&tcell.AttrReverse != 0 {
				col = hex(fg, baseFg)
			}
			end := x + 1
			for end < w {
				fg2, bg2, attr2 := cells[y*w+end].Style.Decompose()
				c2 := hex(bg2, baseBg)
				if attr2&tcell.AttrReverse != 0 {
					c2 = hex(fg2, baseFg)
				}
				if c2 != col {
					break
				}
				end++
			}
			if col != hex(baseBg, baseBg) {
				fmt.Fprintf(&bgs, `<b class="%s" style="--x:%d;--y:%d;--n:%d"></b>`, class("background:"+col), x, y, end-x)
			}
			x = end
		}
		// Glyphs, one per cell.
		for x := 0; x < w; x++ {
			c := cells[y*w+x]
			ch := " "
			if len(c.Runes) > 0 && c.Runes[0] != 0 {
				ch = string(c.Runes)
			}
			fg, bg, attr := c.Style.Decompose()
			f, b := hex(fg, baseFg), hex(bg, baseBg)
			if attr&tcell.AttrReverse != 0 {
				f, b = b, f
			}
			isCursor := cursorOn && x == cx && y == cy
			if isCursor && block {
				fmt.Fprintf(&bgs, `<b class="%s" style="--x:%d;--y:%d;--n:1"></b>`, class("background:"+f), x, y)
				f = b
			}
			if isCursor && !block {
				fmt.Fprintf(&text, `<i class="%s" style="--x:%d;--y:%d"></i>`, class("background:#e6eaf0;width:2px!important"), x, y)
			}
			wide := uniseg.StringWidth(ch)
			if ch == " " {
				if wide > 1 {
					x += wide - 1
				}
				continue
			}
			if box, ok := boxCSS(ch, f); ok {
				fmt.Fprintf(&text, `<i class="%s" style="--x:%d;--y:%d"></i>`, class(box), x, y)
				continue
			}
			decl := "color:" + f
			if attr&tcell.AttrBold != 0 {
				decl += ";font-weight:700"
			}
			if attr&tcell.AttrItalic != 0 {
				decl += ";font-style:italic"
			}
			if attr&tcell.AttrUnderline != 0 {
				decl += ";text-decoration:underline;text-underline-offset:3px"
			}
			if attr&tcell.AttrDim != 0 {
				decl += ";opacity:.55"
			}
			fmt.Fprintf(&text, `<i class="%s" style="--x:%d;--y:%d">%s</i>`, class(decl), x, y, html.EscapeString(ch))
			if wide > 1 {
				x += wide - 1
			}
		}
	}

	var ov string
	if overlay != "" {
		parts := strings.SplitN(overlay, "\x00", 2)
		var caps strings.Builder
		for _, k := range strings.Split(parts[0], "\x01") {
			fmt.Fprintf(&caps, "<kbd>%s</kbd>", html.EscapeString(k))
		}
		ov = fmt.Sprintf(`<div class="ov">%s<span>%s</span></div>`, caps.String(), html.EscapeString(parts[1]))
	}

	return fmt.Sprintf(`<!doctype html><html><head><meta charset="utf-8"><style>
html,body{margin:0;background:transparent}
:root{--cw:8.43px;--rh:18px;--m:40px;--pad:6px;--shadow:0 14px 34px rgba(0,0,0,.38),0 3px 10px rgba(0,0,0,.25)}
:root.flat{--m:0px;--shadow:none}
.win{position:absolute;left:var(--m);top:var(--m);border-radius:11px;overflow:hidden;background:%[1]s;
 box-shadow:0 0 0 1px rgba(255,255,255,.09),var(--shadow);width:calc(var(--cw)*%[2]d + 2*var(--pad));}
.bar{height:34px;background:%[3]s;position:relative;font:13px -apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;
 color:%[4]s;text-align:center;line-height:34px;border-bottom:1px solid rgba(255,255,255,.06)}
.bar i{position:absolute;top:11px;width:12px;height:12px;border-radius:50%%}
.grid{position:relative;margin:var(--pad);height:calc(var(--rh)*%[5]d);width:calc(var(--cw)*%[2]d);
 font:14px/var(--rh) "SF Mono",Menlo,monospace;-webkit-font-smoothing:antialiased}
.grid b,.grid i{position:absolute;top:calc(var(--rh)*var(--y));left:calc(var(--cw)*var(--x));height:var(--rh);
 font-style:normal;white-space:pre}
.grid b{width:calc(var(--cw)*var(--n))}
.grid i{width:var(--cw);text-align:left}
.ov{position:absolute;left:50%%;bottom:calc(var(--rh)*1.6 + var(--pad));transform:translateX(-50%%);
 background:rgba(13,15,19,.92);border:1px solid rgba(255,255,255,.14);border-radius:10px;padding:7px 12px 7px 8px;
 font:600 14px -apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;color:#e6eaf0;display:flex;gap:5px;
 align-items:center;box-shadow:0 6px 24px rgba(0,0,0,.45);white-space:nowrap}
.ov kbd{font:600 13px -apple-system,BlinkMacSystemFont,sans-serif;background:#2b313d;border:1px solid #454d5c;
 border-bottom-width:2px;border-radius:6px;padding:2px 7px;color:#fff}
.ov span{margin-left:7px;color:#c9d2e0;font-weight:500}
%[6]s</style></head><body>
<div class="win"><div class="bar"><i style="left:14px;background:#ff5f57"></i><i style="left:34px;background:#febc2e"></i><i style="left:54px;background:#28c840"></i>%[7]s</div>
<div class="grid">%[8]s%[9]s</div>%[10]s</div>
<script>
if(location.search.includes('flat'))document.documentElement.classList.add('flat');
const m=document.createElement('span');m.style.font='14px "SF Mono",Menlo,monospace';m.style.position='absolute';
m.textContent='0'.repeat(100);document.body.appendChild(m);
document.documentElement.style.setProperty('--cw',(m.getBoundingClientRect().width/100)+'px');m.remove();
</script></body></html>`,
		hex(baseBg, baseBg), w, hex(chromeBg, baseBg), chrome, h, css.String(),
		html.EscapeString(title), bgs.String(), text.String(), ov)
}

// boxCSS draws line and block characters as CSS so they join across cells.
func boxCSS(ch, color string) (string, bool) {
	line := func(pos, size string) string {
		return fmt.Sprintf("linear-gradient(%s,%s) %s/%s no-repeat", color, color, pos, size)
	}
	h := line("0 50%", "100% 1px")
	v := line("50% 0", "1px 100%")
	hl := line("0 50%", "50% 1px")
	hr := line("100% 50%", "50% 1px")
	vt := line("50% 0", "1px 50%")
	vb := line("50% 100%", "1px 50%")
	var bg string
	switch ch {
	case "─":
		bg = h
	case "│":
		bg = v
	case "├":
		bg = v + "," + hr
	case "┤":
		bg = v + "," + hl
	case "┬":
		bg = h + "," + vb
	case "┴":
		bg = h + "," + vt
	case "┼":
		bg = h + "," + v
	case "┃":
		return fmt.Sprintf("background:%s;width:3px!important;margin-left:calc(var(--cw)/2 - 1.5px);border-radius:2px", color), true
	case "▎":
		return fmt.Sprintf("background:%s;width:calc(var(--cw)/4)!important", color), true
	case "╭", "╮", "╰", "╯":
		// A rounded quarter from the cell centre towards the lines it joins.
		border := map[string]string{
			"╭": "border-left:1px solid;border-top:1px solid;border-top-left-radius:6px",
			"╮": "border-right:1px solid;border-top:1px solid;border-top-right-radius:6px",
			"╰": "border-left:1px solid;border-bottom:1px solid;border-bottom-left-radius:6px",
			"╯": "border-right:1px solid;border-bottom:1px solid;border-bottom-right-radius:6px",
		}[ch]
		return fmt.Sprintf("color:%s;box-sizing:border-box;%s;%s", color, border, cornerBox(ch)), true
	default:
		return "", false
	}
	return "background:" + bg, true
}

// cornerBox places a rounded corner's box inside its cell: it covers the
// half of the cell from the centre towards the lines it joins.
func cornerBox(ch string) string {
	const half = "width:calc(var(--cw)/2 + 0.5px)!important;height:calc(var(--rh)/2 + 0.5px)!important"
	switch ch {
	case "╭":
		return half + ";margin-left:calc(var(--cw)/2 - 0.5px);margin-top:calc(var(--rh)/2 - 0.5px)"
	case "╮":
		return half + ";margin-top:calc(var(--rh)/2 - 0.5px)"
	case "╰":
		return half + ";margin-left:calc(var(--cw)/2 - 0.5px)"
	default: // ╯
		return half
	}
}
