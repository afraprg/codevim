package app

import (
	"codevim/internal/editor"
)

type rect struct{ x, y, w, h int }

func (r rect) contains(x, y int) bool {
	return x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h
}

// tab is one open editor in a pane.
type tab struct {
	view *editor.View
	ds   *docState
}

// pane is a leaf of the split tree with its own tabs.
type pane struct {
	tabs   []*tab
	active int
	scroll int // first visible tab in the tab bar

	// geometry, computed during layout
	rect     rect
	tabBar   rect
	text     rect
	gutterW  int
	tabHits  []tabHit
	findRect rect

	welcomeHits []welcomeHit // clickable rows of the empty-pane screen
}

type tabHit struct {
	x0, x1 int // tab extent
	closeX int // column of the close/modified marker
	index  int
}

func (p *pane) current() *tab {
	if p == nil || len(p.tabs) == 0 {
		return nil
	}
	if p.active >= len(p.tabs) {
		p.active = len(p.tabs) - 1
	}
	if p.active < 0 {
		p.active = 0
	}
	return p.tabs[p.active]
}

func (p *pane) insertTab(t *tab) {
	at := p.active + 1
	if len(p.tabs) == 0 {
		at = 0
	}
	p.tabs = append(p.tabs, nil)
	copy(p.tabs[at+1:], p.tabs[at:])
	p.tabs[at] = t
	p.active = at
}

// split is a node of the layout tree: either a pane or two children.
type split struct {
	pane     *pane
	vertical bool // children side by side
	a, b     *split
	ratio    float64
	parent   *split
}

func (s *split) panes(out []*pane) []*pane {
	if s.pane != nil {
		return append(out, s.pane)
	}
	out = s.a.panes(out)
	return s.b.panes(out)
}

func (s *split) find(p *pane) *split {
	if s.pane == p {
		return s
	}
	if s.pane != nil {
		return nil
	}
	if f := s.a.find(p); f != nil {
		return f
	}
	return s.b.find(p)
}

func (a *App) allPanes() []*pane { return a.layout.panes(nil) }

func (a *App) firstPane() *pane { return a.allPanes()[0] }

// activeTab returns the active tab of the active pane.
func (a *App) activeTab() *tab { return a.activePane.current() }

// activeView returns the editor view that receives editing commands.
func (a *App) activeView() *editor.View {
	if t := a.activeTab(); t != nil {
		return t.view
	}
	return nil
}

// splitActive splits the active pane, showing the current document in both.
func (a *App) splitActive(vertical bool) {
	p := a.activePane
	node := a.layout.find(p)
	np := &pane{}
	if t := p.current(); t != nil {
		v := a.newView(t.ds)
		cur := t.view
		v.SetCursors(cur.Cursors)
		v.TopLine = cur.TopLine
		np.tabs = []*tab{{view: v, ds: t.ds}}
	}
	old := &split{pane: p, parent: node}
	nw := &split{pane: np, parent: node}
	node.pane = nil
	node.vertical = vertical
	node.a, node.b = old, nw
	node.ratio = 0.5
	a.activePane = np
	a.focus = focusEditor
}

// closePane removes a pane (closing its tabs must already be handled).
func (a *App) closePane(p *pane) {
	node := a.layout.find(p)
	if node == nil || node.parent == nil {
		return
	}
	parent := node.parent
	var sibling *split
	if parent.a == node {
		sibling = parent.b
	} else {
		sibling = parent.a
	}
	// Replace parent with sibling.
	parent.pane = sibling.pane
	parent.vertical = sibling.vertical
	parent.a, parent.b = sibling.a, sibling.b
	parent.ratio = sibling.ratio
	if parent.a != nil {
		parent.a.parent = parent
		parent.b.parent = parent
	}
	if a.activePane == p {
		a.activePane = parent.panes(nil)[0]
	}
}

// geometry holds the screen regions computed for the last frame.
type geometry struct {
	w, h       int
	sidebar    rect
	divider    int // x of the sidebar divider, -1 if none
	editor     rect
	terminal   rect
	status     rect
	splitBars  []splitBar
	statusHits []statusHit
}

type splitBar struct {
	node     *split
	vertical bool
	pos      int // x (vertical) or y (horizontal)
	area     rect
}

type statusHit struct {
	x0, x1 int
	cmd    string
}

// computeLayout assigns rectangles to every region and pane.
func (a *App) computeLayout() {
	w, h := a.screen.Size()
	g := &a.geo
	g.w, g.h = w, h
	g.splitBars = g.splitBars[:0]
	bottom := h
	if a.cfg.Appearance.StatusBarVisible && h > 2 {
		g.status = rect{0, h - 1, w, 1}
		bottom = h - 1
	} else {
		g.status = rect{}
	}
	left := 0
	g.divider = -1
	if a.explorer.visible && w >= 40 {
		sw := a.explorer.width
		// On a narrow terminal the code matters more than the tree: until
		// the user sizes the sidebar themselves it takes at most 30%.
		if !a.explorer.userSized {
			if lim := max(18, w*3/10); sw > lim {
				sw = lim
			}
		}
		if sw > w/2 {
			sw = w / 2
		}
		if sw < 12 {
			sw = 12
		}
		g.sidebar = rect{0, 0, sw, bottom}
		g.divider = sw
		left = sw + 1
	} else {
		g.sidebar = rect{}
	}
	edH := bottom
	if a.term.visible && bottom > 8 {
		th := a.cfg.Terminal.Height
		if a.term.height > 0 {
			th = a.term.height
		}
		if th > bottom-4 {
			th = bottom - 4
		}
		if th < 3 {
			th = 3
		}
		g.terminal = rect{left, bottom - th, w - left, th}
		edH = bottom - th
	} else {
		g.terminal = rect{}
	}
	g.editor = rect{left, 0, w - left, edH}
	a.layoutSplit(a.layout, g.editor)
}

func (a *App) layoutSplit(s *split, r rect) {
	if s.pane != nil {
		a.layoutPane(s.pane, r)
		return
	}
	if s.vertical {
		aw := int(float64(r.w)*s.ratio) - 0
		if aw < 1 {
			aw = 1
		}
		if aw > r.w-2 {
			aw = r.w - 2
		}
		a.layoutSplit(s.a, rect{r.x, r.y, aw, r.h})
		a.geo.splitBars = append(a.geo.splitBars, splitBar{node: s, vertical: true, pos: r.x + aw, area: r})
		a.layoutSplit(s.b, rect{r.x + aw + 1, r.y, r.w - aw - 1, r.h})
		return
	}
	ah := int(float64(r.h) * s.ratio)
	if ah < 1 {
		ah = 1
	}
	if ah > r.h-1 {
		ah = r.h - 1
	}
	a.layoutSplit(s.a, rect{r.x, r.y, r.w, ah})
	a.geo.splitBars = append(a.geo.splitBars, splitBar{node: s, vertical: false, pos: r.y + ah, area: r})
	a.layoutSplit(s.b, rect{r.x, r.y + ah, r.w, r.h - ah})
}

func (a *App) layoutPane(p *pane, r rect) {
	p.rect = r
	y := r.y
	if a.cfg.Appearance.TabBarVisible && r.h > 2 {
		p.tabBar = rect{r.x, y, r.w, 1}
		y++
	} else {
		p.tabBar = rect{}
	}
	textH := r.y + r.h - y
	p.findRect = rect{}
	if p == a.activePane && a.find.open && textH > 4 {
		fh := 1
		if a.find.replaceMode {
			fh = 2
		}
		p.findRect = rect{r.x, r.y + r.h - fh, r.w, fh}
		textH -= fh
	}
	t := p.current()
	p.gutterW = 1
	if t != nil && a.cfg.Editor.LineNumbers {
		p.gutterW = digits(t.ds.doc.LineCount()) + 2
		if p.gutterW < 5 {
			p.gutterW = 5
		}
	}
	if p.gutterW > r.w/2 {
		p.gutterW = 0
	}
	p.text = rect{r.x + p.gutterW, y, r.w - p.gutterW, textH}
	if t != nil {
		v := t.view
		resized := v.Width != p.text.w || v.Height != p.text.h
		v.Width, v.Height = p.text.w, p.text.h
		if v.Width < 1 {
			v.Width = 1
		}
		if v.Height < 1 {
			v.Height = 1
		}
		if resized {
			v.ScrollToCursor()
		}
	}
}

func digits(n int) int {
	d := 1
	for n >= 10 {
		n /= 10
		d++
	}
	return d
}
