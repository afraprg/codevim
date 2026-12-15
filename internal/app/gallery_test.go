package app

import (
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"codevim/internal/theme"
)

// TestUIGallery renders real frames of the app to HTML, one section per
// scene, for design review:
//
//	CODEVIM_UI_GALLERY=/tmp/gallery go test ./internal/app -run TestUIGallery
//
// then open /tmp/gallery/index.html. It is skipped in normal test runs.
func TestUIGallery(t *testing.T) {
	out := os.Getenv("CODEVIM_UI_GALLERY")
	if out == "" {
		t.Skip("set CODEVIM_UI_GALLERY=<dir> to render the gallery")
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	var page strings.Builder
	page.WriteString(`<!doctype html><meta charset="utf-8"><title>codevim UI gallery</title>
<style>
body{background:#0b0d10;color:#c8ccd4;font:13px -apple-system,system-ui,sans-serif;margin:24px}
h2{font-weight:600;margin:28px 0 8px;font-size:14px}
pre{font:13px/1.25 "SF Mono",Menlo,Consolas,monospace;display:inline-block;margin:0;
border:1px solid #2a2f3a;border-radius:6px;overflow:hidden;letter-spacing:0}
pre span{display:inline-block;height:1.25em;vertical-align:top;white-space:pre;overflow:hidden}
</style>`)
	shot := func(h *harness, title string) {
		t.Helper()
		time.Sleep(60 * time.Millisecond) // let highlighting land
		h.sync()
		var body string
		h.do(func(a *App) {
			a.draw()
			body = screenHTML(h.s, a)
		})
		var bg string
		h.do(func(a *App) {
			_, c, _ := a.st.get("editor").Decompose()
			r, g, b := c.RGB()
			bg = fmt.Sprintf("#%02x%02x%02x", r, g, b)
		})
		fmt.Fprintf(&page, "<h2 id=%q>%s</h2><pre style=\"background:%s\">%s</pre>\n", slug(title), html.EscapeString(title), bg, body)
	}

	root := galleryProject(t)
	mainGo := filepath.Join(root, "cmd", "server", "main.go")
	for _, themeName := range strings.Split(galleryThemes(), ",") {
		tn := themeName
		open := func(files ...string) *harness {
			var args []FileArg
			for _, f := range files {
				args = append(args, FileArg{Path: f})
			}
			h := newHarness(t, root, args...)
			h.resize(118, 32)
			h.do(func(a *App) {
				if th := theme.Builtin(tn); th != nil {
					a.setTheme(th)
				}
				a.explorer.visible = true
				for _, d := range []string{"cmd", "cmd/server", "internal"} {
					if n := a.tree.Reveal(filepath.Join(root, d)); n != nil {
						a.tree.Expand(n)
					}
				}
			})
			return h
		}
		tag := " (" + tn + ")"

		h := open(filepath.Join(root, "README.md"), filepath.Join(root, "internal", "store.go"), mainGo)
		h.do(func(a *App) { a.activeView().SetCursor(editorPos(11, 8)) })
		shot(h, "Editor"+tag)
		h.typeText("x")
		h.press("ctrl+f")
		h.typeText("err")
		shot(h, "Find in file"+tag)
		h.press("esc")
		h.press("ctrl+shift+a")
		h.typeText("spl")
		shot(h, "Command palette"+tag)
		h.press("esc")
		h.press("ctrl+shift+n")
		h.typeText("sto")
		h.wantScreen("store.go")
		shot(h, "Search files"+tag)
		h.press("esc")
		h.do(func(a *App) { a.cfg.Search.UseRipgrep = false })
		h.press("ctrl+shift+f")
		h.typeText("http")
		h.wantScreen("match")
		shot(h, "Find in project"+tag)
		h.press("esc")
		h.rightClick(h.explorerRow("store.go"))
		shot(h, "Explorer context menu"+tag)
		h.press("esc")
		h.selectInExplorer(filepath.Join(root, "internal", "store.go"))
		h.press("shift+down")
		h.press("delete")
		shot(h, "Confirm dialog"+tag)
		h.press("esc")
		h.press("esc")
		h.press("ctrl+k h")
		shot(h, "Keyboard shortcuts"+tag)
		h.press("esc")
		h.do(func(a *App) { a.focus = focusEditor })
		h.press("ctrl+k \\")
		h.press("ctrl+g")
		shot(h, "Split + prompt"+tag)
		h.press("esc")
		h.selectInExplorer(filepath.Join(root, "go.mod"))
		ax, ay := h.explorerRow("go.mod")
		sx, sy := h.explorerRow("internal")
		h.s.InjectMouse(ax, ay, tcell.Button1, 0)
		h.s.InjectMouse(sx+6, sy, tcell.Button1, 0)
		h.sync()
		shot(h, "Dragging a file"+tag)
		h.s.InjectMouse(ax, ay, tcell.ButtonNone, 0)
		h.sync()
		h.press("esc")
		h.close()

		h = open()
		shot(h, "Welcome (no file open)"+tag)
		h.resize(72, 20)
		h.do(func(a *App) {
			if err := a.openFile(mainGo, 0, 0); err != nil {
				t.Error(err)
			}
		})
		shot(h, "Small terminal 72x20"+tag)
		h.close()

		if runtime.GOOS != "windows" {
			h = open(mainGo)
			h.do(func(a *App) { a.cfg.Terminal.Shell = "/bin/sh" })
			h.press("ctrl+k t")
			h.typeText("PS1='shop $ '; clear\n")
			h.typeText(`printf '\033[1;34m==>\033[0m \033[36mtesting\033[0m \033[35mv0.1.0\033[0m \033[90m(3 packages)\033[0m\n\033[32mok\033[0m    shop/internal      0.412s\n\033[31mFAIL\033[0m  shop/cmd/server    0.118s\n\033[33mwarning:\033[0m unused variable \033[1mctx\033[0m\n\033[97;41m 1 failed \033[0m \033[30;42m 1 passed \033[0m \033[38;2;255;135;0mtruecolor\033[0m\n'` + "\n")
			h.wantScreen("v0.1.0 (3 packages)")
			h.wantScreen("1 passed")
			shot(h, "Terminal panel, focused"+tag)
			h.do(func(a *App) { a.focus = focusEditor })
			shot(h, "Terminal panel, editor focused"+tag)
			h.do(func(a *App) { a.focus = focusTerminal })
			h.typeText("exit\n")
			h.wantScreen("exited")
			shot(h, "Terminal panel, shell exited"+tag)
			h.close()
		}
	}
	if err := os.WriteFile(filepath.Join(out, "index.html"), []byte(page.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("gallery written to %s", filepath.Join(out, "index.html"))
}

func galleryThemes() string {
	if v := os.Getenv("CODEVIM_UI_GALLERY_THEMES"); v != "" {
		return v
	}
	return "midnight"
}

func slug(s string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		if r >= 'A' && r <= 'Z' {
			return r + 32
		}
		return '-'
	}, s)
}

// screenHTML converts the simulated screen to styled spans.
func screenHTML(s tcell.SimulationScreen, a *App) string {
	cells, w, h := s.GetContents()
	baseFg, baseBg, _ := a.st.get("editor").Decompose()
	css := func(c, def tcell.Color) string {
		if c == tcell.ColorDefault || !c.Valid() {
			c = def
		}
		r, g, b := c.RGB()
		return fmt.Sprintf("#%02x%02x%02x", r, g, b)
	}
	cx, cy, cursorOn := s.GetCursor()
	var sb strings.Builder
	for y := 0; y < h; y++ {
		run, runStyle, runLen := "", "", 0
		flush := func() {
			if runLen > 0 {
				fmt.Fprintf(&sb, `<span style="%s;width:%dch">%s</span>`, runStyle, runLen, html.EscapeString(run))
			}
			run, runLen = "", 0
		}
		for x := 0; x < w; x++ {
			c := cells[y*w+x]
			fg, bg, attr := c.Style.Decompose()
			f, b := css(fg, baseFg), css(bg, baseBg)
			if attr&tcell.AttrReverse != 0 {
				f, b = b, f
			}
			style := "color:" + f + ";background:" + b
			if attr&tcell.AttrBold != 0 {
				style += ";font-weight:700"
			}
			if attr&tcell.AttrItalic != 0 {
				style += ";font-style:italic"
			}
			if attr&tcell.AttrUnderline != 0 {
				style += ";text-decoration:underline"
			}
			if attr&tcell.AttrDim != 0 {
				style += ";opacity:.6"
			}
			if cursorOn && x == cx && y == cy {
				style += ";box-shadow:inset 2px 0 0 #fff"
			}
			ch := " "
			if len(c.Runes) > 0 && c.Runes[0] != 0 {
				ch = string(c.Runes)
			}
			if style != runStyle {
				flush()
				runStyle = style
			}
			run += ch
			runLen++
		}
		flush()
		sb.WriteString("\n")
	}
	return sb.String()
}

// galleryProject builds a small realistic project with git state.
func galleryProject(t *testing.T) string {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/shop\n\ngo 1.25\n")
	writeFile(t, filepath.Join(root, "README.md"), "# Shop\n\nA small **order service**.\n\n- `make run` starts it\n- see [docs](docs/)\n")
	writeFile(t, filepath.Join(root, "Makefile"), "run:\n\tgo run ./cmd/server\n")
	writeFile(t, filepath.Join(root, "cmd", "server", "main.go"), `package main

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
`)
	writeFile(t, filepath.Join(root, "internal", "store.go"), "package internal\n\nimport \"context\"\n\n// Store keeps orders.\ntype Store struct{ path string }\n\nfunc Open(path string) (*Store, error) { return &Store{path: path}, nil }\n\nfunc (s *Store) Close() error { return nil }\n\nfunc (s *Store) List(ctx context.Context, n int) ([]string, error) {\n\treturn nil, nil // TODO: query over http\n}\n")
	writeFile(t, filepath.Join(root, "internal", "store_test.go"), "package internal\n")
	writeFile(t, filepath.Join(root, "docs", "api.md"), "# API\n")
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=g", "GIT_AUTHOR_EMAIL=g@example.com", "GIT_COMMITTER_NAME=g", "GIT_COMMITTER_EMAIL=g@example.com")
		cmd.Run()
	}
	run("init", "-q")
	run("add", ".")
	run("commit", "-q", "-m", "init")
	writeFile(t, filepath.Join(root, "internal", "store.go"), "package internal\n\nimport \"context\"\n\n// Store keeps orders on disk.\ntype Store struct{ path string }\n\nfunc Open(path string) (*Store, error) { return &Store{path: path}, nil }\n\nfunc (s *Store) Close() error { return nil }\n\nfunc (s *Store) List(ctx context.Context, n int) ([]string, error) {\n\treturn nil, nil // TODO: query over http\n}\n")
	writeFile(t, filepath.Join(root, "internal", "cache.go"), "package internal\n")
	return root
}
