package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"codevim/internal/editor"
	"codevim/internal/search"
)

// projectSearchState survives between invocations so the dialog reopens with
// the last query and options.
type projectSearchState struct {
	query                     string
	caseSens, wholeWord, regx bool
	cancel                    context.CancelFunc
	gen                       int
	scope                     string // folder to search, relative to the root; "" = project
}

var psDebounce = 150 * time.Millisecond

func (a *App) projectSearch() { a.projectSearchIn("") }

// projectSearchIn opens Find in Project limited to dir ("" or the root for
// the whole project).
func (a *App) projectSearchIn(dir string) {
	ps := &a.psState
	ps.scope = ""
	title := "Find in Project"
	if dir != "" {
		if r, err := filepath.Rel(a.root, dir); err == nil && r != "." && !strings.HasPrefix(r, "..") {
			ps.scope = r
			title = "Find in " + filepath.ToSlash(r) + "/"
		}
	}
	d := &listDialog{title: title, placeholder: "Text or regular expression", width: 110}
	d.toggles = []toggle{
		{label: "Aa", key: "alt+c", on: &ps.caseSens},
		{label: "W", key: "alt+w", on: &ps.wholeWord},
		{label: ".*", key: "alt+x", on: &ps.regx},
	}
	initial := ps.query
	if v := a.activeView(); v != nil {
		if sel := v.SelectedText(); sel != "" && !strings.Contains(sel, "\n") {
			initial = sel
		}
	}
	d.input.set(initial)
	d.input.selAll = true

	var hits []search.Hit
	a.refreshFiles() // for files added outside CodeVim since the last listing
	d.onQuery = func(d *listDialog, q string) {
		ps.query = q
		if ps.cancel != nil {
			ps.cancel()
			ps.cancel = nil
		}
		ps.gen++
		gen := ps.gen
		hits = hits[:0]
		d.setItems(nil)
		if strings.TrimSpace(q) == "" {
			d.status = "Type to search · Alt+C case · Alt+W word · Alt+X regex"
			return
		}
		query := search.Query{
			Pattern: q, CaseSensitive: ps.caseSens, WholeWord: ps.wholeWord, Regex: ps.regx,
			Exclude: a.cfg.Search.Exclude, MaxResults: a.cfg.Search.MaxResults,
			RespectGitignore: a.cfg.Files.RespectGitignore,
		}
		if _, err := query.Compile(); err != nil {
			d.status = "Invalid pattern: " + err.Error()
			return
		}
		d.status = "Searching…"
		time.AfterFunc(psDebounce, func() {
			a.post(func() {
				if ps.gen != gen || a.dialog != d {
					return
				}
				a.loadFiles(func() {
					if ps.gen != gen || a.dialog != d {
						return
					}
					a.startProjectSearch(d, query, gen, &hits)
				})
			})
		})
	}
	d.onAccept = func(d *listDialog, it listItem) {
		a.stopProjectSearch()
		h := it.data.(search.Hit)
		a.openHit(h)
	}
	d.onCancel = func(d *listDialog) { a.stopProjectSearch() }
	d.refresh()
	a.openDialog(d)
}

func (a *App) stopProjectSearch() {
	ps := &a.psState
	if ps.cancel != nil {
		ps.cancel()
		ps.cancel = nil
	}
	ps.gen++
}

func (a *App) startProjectSearch(d *listDialog, q search.Query, gen int, hits *[]search.Hit) {
	ps := &a.psState
	ctx, cancel := context.WithCancel(a.ctx)
	ps.cancel = cancel
	root := a.root
	files := a.files
	rg := ""
	if a.cfg.Search.UseRipgrep && ps.scope == "" {
		rg = search.RipgrepPath()
	}
	if ps.scope != "" {
		prefix := ps.scope + string(filepath.Separator)
		var in []string
		for _, f := range files {
			if strings.HasPrefix(f, prefix) {
				in = append(in, f)
			}
		}
		files = in
	}
	started := time.Now()
	// Batches are merged on the UI goroutine; the search goroutine never
	// touches UI state.
	emit := func(batch []search.Hit) bool {
		b := append([]search.Hit(nil), batch...)
		a.post(func() {
			if ps.gen != gen {
				return
			}
			*hits = append(*hits, b...)
			a.showHits(d, *hits, false, time.Since(started))
		})
		return ctx.Err() == nil
	}
	a.goSafe(func(_ context.Context) {
		var err error
		if rg != "" {
			err = search.SearchRipgrep(ctx, rg, root, q, emit)
		} else {
			err = search.SearchNative(ctx, root, files, q, emit)
		}
		a.post(func() {
			if ps.gen != gen {
				return
			}
			cancel()
			if err != nil && ctx.Err() == nil {
				d.status = "Search failed: " + err.Error()
				return
			}
			a.showHits(d, *hits, true, time.Since(started))
		})
	})
}

func (a *App) showHits(d *listDialog, hits []search.Hit, done bool, took time.Duration) {
	items := make([]listItem, 0, len(hits))
	files := map[string]bool{}
	for _, h := range hits {
		files[h.Rel] = true
		text := strings.TrimLeft(strings.ReplaceAll(h.Text, "\t", " "), " ")
		trim := len(h.Text) - len(strings.TrimLeft(h.Text, " \t"))
		var pos []int
		for i := h.MatchStart - trim; i < h.MatchEnd-trim && i < len(text); i++ {
			if i >= 0 {
				pos = append(pos, i)
			}
		}
		items = append(items, listItem{
			label:     text,
			positions: pos,
			hint:      fmt.Sprintf("%s:%d", h.Rel, h.Line+1),
			data:      h,
		})
	}
	sel := d.sel
	d.setItems(items)
	d.sel = min(sel, max(0, len(items)-1))
	state := "Searching…"
	if done {
		state = fmt.Sprintf("in %s", took.Round(time.Millisecond))
	}
	limit := ""
	if a.cfg.Search.MaxResults > 0 && len(hits) >= a.cfg.Search.MaxResults {
		limit = " (limit reached)"
	}
	d.status = fmt.Sprintf("%s in %s%s %s", plural(len(hits), "match", "matches"), plural(len(files), "file", "files"), limit, state)
}

// openHit opens a search hit and selects the match.
func (a *App) openHit(h search.Hit) {
	path := h.Path
	if !filepath.IsAbs(path) {
		path = filepath.Join(a.root, path)
	}
	a.pushNav()
	a.navFwd = a.navFwd[:0]
	if err := a.openFile(path, 0, 0); err != nil {
		a.errorf("%v", err)
		return
	}
	v := a.activeView()
	if v == nil {
		return
	}
	line := min(h.Line, v.Doc.LineCount()-1)
	start := editor.Pos{Line: line, Col: h.Col}
	end := editor.Pos{Line: line, Col: h.Col + (h.MatchEnd - h.MatchStart)}
	start = v.Doc.Buffer().Clamp(start)
	end = v.Doc.Buffer().Clamp(end)
	v.SetSelection(start, end)
	v.CenterOn(end)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
