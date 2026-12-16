// Package app is the terminal application: event loop, layout, rendering,
// commands, dialogs and the glue between the editing engine and tcell.
package app

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gdamore/tcell/v2"

	"codevim/internal/clipboard"
	"codevim/internal/complete"
	"codevim/internal/config"
	"codevim/internal/editor"
	"codevim/internal/keymap"
	"codevim/internal/session"
	"codevim/internal/termcaps"
	"codevim/internal/theme"
	"codevim/internal/workspace"
)

// Version is set by the build (-ldflags "-X codevim/internal/app.Version=...").
var Version = "0.1.0-dev"

// FileArg is a file to open from the command line.
type FileArg struct {
	Path string
	Line int // 1-based; 0 = not given
	Col  int // 1-based; 0 = not given
}

// Options configure a new App.
type Options struct {
	Root      string    // project root (absolute)
	Files     []FileArg // files to open
	NoSession bool      // do not restore the previous session
	Screen    tcell.Screen
	ConfigDir string // overrides config.Dir() (tests)
	StateDir  string // overrides config.StateDir() (tests)
	GOOS      string // overrides runtime.GOOS (tests)
	// Keyboard overrides the terminal keyboard probe (tests). Without it a
	// real terminal is probed; a supplied Screen counts as delivering every key.
	Keyboard *termcaps.Caps
}

type focusTarget int

const (
	focusEditor focusTarget = iota
	focusExplorer
	focusFind
	focusTerminal
)

type statusKind int

const (
	statusInfo statusKind = iota
	statusWarn
	statusError
)

type funcEvent struct {
	t     time.Time
	fn    func()
	quiet bool // fn sets a.dirty itself when it changes what is shown
}

func (e *funcEvent) When() time.Time { return e.t }

// App is the editor application. All fields are owned by the event loop
// goroutine; background work communicates through post.
type App struct {
	screen tcell.Screen
	cfg    config.Config
	opts   *editor.Options

	configDir string
	stateDir  string
	goos      string
	mac       bool

	themes []*theme.Theme
	theme  *theme.Theme
	st     *styles

	keys       *keymap.Keymap
	cmds       *registry
	pendingSeq keymap.Sequence
	kbd        termcaps.Caps   // what the terminal said about key reporting
	extKeys    bool            // Ctrl+Shift+letter etc. arrive distinctly
	keyTipped  map[string]bool // ambiguous-key tips already shown

	clip   *clipboard.Clipboard
	recent *session.Recent

	root string
	tree *workspace.Tree
	ign  *workspace.Ignorer
	git  *workspace.GitStatus

	docs      []*docState
	untitledN int

	layout     *split
	activePane *pane
	focus      focusTarget

	explorer explorerState
	find     *findBar
	dialog   dialog
	term     termState
	psState  projectSearchState

	statusText  string
	statusKind  statusKind
	statusUntil time.Time

	files        []string // project files relative to root
	filesLoaded  bool
	filesLoading bool
	filesAgain   bool // list again when the running listing ends
	filesStale   bool // other programs may have changed the project: list again on next use
	gitLoading   bool
	gitAgain     bool        // read the git status again when the running read ends
	resizeTimer  *time.Timer // redraws and asks for the terminal modes again once a resize settles
	filesWaiters []func()
	// onFilesListed runs after every listing; an open file picker uses it
	// to show files that appeared since it opened.
	onFilesListed func()
	watch         diskWatch

	zen      bool
	zenSaved [3]bool

	pasting  bool
	pasteBuf []rune
	dnd      dragDrop
	fileClip fileClipboard
	fileUndo []fileOp
	fileRedo []fileOp
	trashSeq int

	mouse mouseState
	geo   geometry

	suggest      *suggestState
	suggestMem   map[string]int // accepted suggestions, by label: when
	suggestTick  int
	wordIdx      map[string]*wordIndex // project identifiers, by extension
	goEngine     *complete.GoEngine
	navBack      []navLoc // places to go back to, the latest last
	navFwd       []navLoc
	navSeq       int
	navCancel    context.CancelFunc
	hint         *hintState // parameter info, when shown
	hintSeq      int
	sigCache     map[string]sigCacheEntry
	lastRefactor *refactoring // the last rename, for undo across files
	goSeq        int
	goCancel     context.CancelFunc
	goWarmed     map[string]bool // package directories loaded ahead of time

	hlTimerPending   bool
	idleTimerPending bool

	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	bg      sync.WaitGroup
	quit    bool
	noSess  bool
	dirty   bool
	started time.Time
}

// New creates the application and loads configuration.
func New(o Options) (*App, error) {
	a := &App{
		configDir: o.ConfigDir,
		stateDir:  o.StateDir,
		goos:      o.GOOS,
		root:      o.Root,
		done:      make(chan struct{}),
		noSess:    o.NoSession,
		started:   time.Now(),

		suggestMem: map[string]int{},
		sigCache:   map[string]sigCacheEntry{},
		wordIdx:    map[string]*wordIndex{},
		goWarmed:   map[string]bool{},
	}
	if a.configDir == "" {
		a.configDir = config.Dir()
	}
	if a.stateDir == "" {
		a.stateDir = config.StateDir()
	}
	if a.goos == "" {
		a.goos = runtime.GOOS
	}
	a.mac = a.goos == "darwin"
	if a.root == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		a.root = wd
	}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	a.cmds = newRegistry()
	registerCommands(a)

	var warnings []string
	a.loadConfig(&warnings)

	switch {
	case o.Keyboard != nil:
		a.kbd = *o.Keyboard
	case o.Screen == nil:
		// Must run before the screen takes over the terminal.
		a.kbd = termcaps.Probe(150 * time.Millisecond)
	default:
		a.kbd = termcaps.Caps{Answered: true, Kitty: true}
	}
	a.extKeys = a.kbd.Extended()
	a.keyTipped = map[string]bool{}

	s := o.Screen
	if s == nil {
		var err error
		s, err = tcell.NewScreen()
		if err != nil {
			return nil, err
		}
	}
	if err := s.Init(); err != nil {
		return nil, err
	}
	a.screen = newFrameScreen(s)
	a.terminalModes()
	s.SetTitle("codevim — " + filepath.Base(a.root))
	a.clip = clipboard.New(func(text string) { s.SetClipboard([]byte(text)) })
	a.recent = session.LoadRecent(a.stateDir)
	a.purgeTrash()
	a.find = newFindBar()
	a.find.caseSens = a.cfg.Search.CaseSensitive
	a.psState.caseSens = a.cfg.Search.CaseSensitive

	a.ign = workspace.NewIgnorer(a.root, a.cfg.Files.RespectGitignore)
	a.tree = workspace.NewTree(a.root, a.ign, a.cfg.Files.ShowHidden)
	a.explorer.visible = a.cfg.Appearance.SidebarVisible
	a.explorer.width = a.cfg.Appearance.SidebarWidth

	p := &pane{}
	a.layout = &split{pane: p}
	a.activePane = p

	restored := false
	if len(o.Files) == 0 && !o.NoSession && a.cfg.Files.RestoreSession {
		restored = a.restoreSession()
	}
	for _, f := range o.Files {
		if err := a.openFile(f.Path, f.Line, f.Col); err != nil {
			warnings = append(warnings, err.Error())
		}
	}
	if len(o.Files) > 0 && !restored {
		a.focus = focusEditor
	} else if a.activeView() == nil && a.explorer.visible {
		a.focus = focusExplorer
	}
	a.refreshGit()
	a.loadFiles(nil)
	if len(warnings) > 0 {
		a.setStatus(statusWarn, warnings[0])
	} else if a.activeView() == nil {
		a.setStatus(statusInfo, fmt.Sprintf("codevim %s — %s opens the command palette, %s finds files",
			Version, a.keyHint("view.commandPalette"), a.keyHint("nav.searchFiles")))
	}
	return a, nil
}

func (a *App) loadConfig(warnings *[]string) {
	cfg, w, err := config.Load(filepath.Join(a.configDir, "config.toml"))
	if err != nil {
		*warnings = append(*warnings, "config.toml: "+err.Error())
	}
	for _, s := range w {
		*warnings = append(*warnings, "config.toml: "+s)
	}
	a.cfg = cfg
	if a.opts == nil {
		a.opts = &editor.Options{}
	}
	a.opts.AutoIndent = cfg.Editor.AutoIndent
	a.opts.AutoClose = cfg.Editor.AutoCloseBrackets
	a.opts.WordWrap = cfg.Editor.WordWrap
	a.opts.ScrollMargin = cfg.Editor.ScrollMargin

	themes, errs := theme.LoadAll(filepath.Join(a.configDir, "themes"))
	for _, e := range errs {
		*warnings = append(*warnings, e.Error())
	}
	a.themes = themes
	th := theme.Find(themes, cfg.Appearance.Theme)
	if th == nil {
		*warnings = append(*warnings, fmt.Sprintf("unknown theme %q", cfg.Appearance.Theme))
		th = theme.Midnight
	}
	a.setTheme(th)

	user, err := keymap.LoadUserFile(filepath.Join(a.configDir, "keybindings.toml"))
	if err != nil {
		*warnings = append(*warnings, "keybindings.toml: "+err.Error())
	}
	km, errs2 := keymap.New(keymap.Defaults(a.goos), user)
	for _, e := range errs2 {
		*warnings = append(*warnings, e.Error())
	}
	for id := range user[keymap.Global] {
		if a.cmds.get(id) == nil {
			*warnings = append(*warnings, "keybindings.toml: unknown command "+id)
		}
	}
	if len(km.Conflicts) > 0 {
		*warnings = append(*warnings, fmt.Sprintf("%d keybinding conflict(s): see Keyboard Shortcuts", len(km.Conflicts)))
	}
	a.keys = km
}

func (a *App) setTheme(th *theme.Theme) {
	a.theme = th
	a.st = newStyles(th)
}

// post schedules fn on the event loop. Safe from any goroutine.
func (a *App) post(fn func()) { a.postEvent(&funcEvent{t: time.Now(), fn: fn}) }

// postQuiet is post for work that usually changes nothing on screen, such as
// the disk check: the screen is drawn again only if fn sets a.dirty.
func (a *App) postQuiet(fn func()) {
	a.postEvent(&funcEvent{t: time.Now(), fn: fn, quiet: true})
}

func (a *App) postEvent(ev *funcEvent) {
	select {
	case <-a.done:
		return
	default:
	}
	if err := a.screen.PostEvent(ev); err == nil {
		return
	}
	go func() {
		for {
			select {
			case <-a.done:
				return
			case <-time.After(5 * time.Millisecond):
				if a.screen.PostEvent(ev) == nil {
					return
				}
			}
		}
	}()
}

// goSafe runs fn in a tracked background goroutine; panics are reported in
// the status bar instead of crashing the editor.
func (a *App) goSafe(fn func(ctx context.Context)) {
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		defer func() {
			if r := recover(); r != nil {
				msg := fmt.Sprint(r)
				a.post(func() { a.setStatus(statusError, "background task failed: "+msg) })
			}
		}()
		fn(a.ctx)
	}()
}

func (a *App) setStatus(kind statusKind, msg string) {
	a.statusText = msg
	a.statusKind = kind
	d := 4 * time.Second
	if kind == statusError {
		d = 8 * time.Second
	}
	a.statusUntil = time.Now().Add(d)
	time.AfterFunc(d+50*time.Millisecond, func() { a.post(func() {}) })
}

func (a *App) errorf(format string, args ...any) {
	a.setStatus(statusError, fmt.Sprintf(format, args...))
}

func (a *App) infof(format string, args ...any) {
	a.setStatus(statusInfo, fmt.Sprintf(format, args...))
}

// Run executes the event loop until the user quits. The terminal is always
// restored, including after a panic (which is returned as an error).
func (a *App) Run() (err error) {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	defer signal.Stop(sigs)
	go func() {
		select {
		case <-sigs:
			a.post(func() { a.forceQuit() })
		case <-a.done:
		}
	}()
	defer func() {
		if r := recover(); r != nil {
			err = a.crash(r, debug.Stack())
		}
	}()
	a.startDiskWatch()
	a.dirty = true
	for !a.quit {
		if a.dirty && !a.screen.HasPendingEvent() {
			a.draw()
			a.dirty = false
		}
		ev := a.screen.PollEvent()
		if ev == nil {
			break
		}
		a.handleEvent(ev)
		if fe, ok := ev.(*funcEvent); !ok || !fe.quiet {
			a.dirty = true
		}
	}
	a.shutdown()
	return nil
}

func (a *App) handleEvent(ev tcell.Event) {
	switch e := ev.(type) {
	case *funcEvent:
		e.fn()
	case *tcell.EventResize:
		a.screen.Sync()
		a.settleResize()
	case *tcell.EventKey:
		a.handleKey(e)
	case *tcell.EventMouse:
		a.handleMouse(e)
	case *tcell.EventPaste:
		if e.Start() {
			a.pasting = true
			a.pasteBuf = a.pasteBuf[:0]
		} else {
			a.pasting = false
			a.handlePaste(string(a.pasteBuf))
		}
	case *tcell.EventFocus:
		if e.Focused {
			// Look at once rather than at the next tick. Folders the
			// explorer has not read may have changed too: the project
			// is listed again when something next needs the list, not
			// on every switch of windows (12,000 files take a fifth
			// of a second).
			a.terminalModes()
			a.checkDisk()
			a.checkExternalChanges()
			a.filesStale = a.filesLoaded || a.filesLoading
			a.refreshGit()
		}
	}
}

// terminalModes asks the terminal for what CodeVim needs from it: bracketed
// paste, focus reports and, unless switched off in the settings, mouse
// button and drag reports.
//
// It runs again on focus-in and once a resize has settled, because a terminal
// can lose these modes on its own. Termvim resynchronises a pane after a
// resize, and when it attaches one, by resetting it and replaying its copy of
// the screen. The replay turns each mouse mode on or off in turn, and turning
// any of them off turns mouse reporting off, so the mouse stopped working and
// the wheel moved the caret.
func (a *App) terminalModes() {
	a.screen.EnablePaste()
	a.screen.EnableFocus()
	if a.cfg.Editor.MouseEnabled {
		a.screen.EnableMouse(tcell.MouseButtonEvents | tcell.MouseDragEvents)
	} else {
		a.screen.DisableMouse()
	}
}

// resizeSettle is how long the terminal must keep its size before the modes
// are asked for again and the screen is redrawn whole. Termvim waits 40 ms
// before it resizes the PTY and then replays the screen.
const resizeSettle = 200 * time.Millisecond

// settleResize redraws the screen and asks for the terminal modes again
// once resizing stops (see terminalModes).
func (a *App) settleResize() {
	if a.resizeTimer != nil {
		a.resizeTimer.Stop()
	}
	a.resizeTimer = time.AfterFunc(resizeSettle, func() {
		a.postQuiet(func() {
			a.terminalModes()
			a.screen.Sync()
		})
	})
}

// crash handles a panic of the event loop. The user's terminal comes back
// first: until Fini it has no cursor and still reports mouse clicks, so
// anything that hangs or fails before then would leave it unusable. Then
// unsaved buffers are saved and the report is written to crash.log in the
// state folder. Each step runs even if an earlier one panics.
func (a *App) crash(r any, stack []byte) error {
	report := fmt.Sprintf("codevim %s crashed at %s (%s/%s)\npanic: %v\n\n%s",
		Version, time.Now().Format(time.RFC3339), runtime.GOOS, runtime.GOARCH, r, stack)
	step := func(fn func()) {
		defer func() {
			if r := recover(); r != nil {
				report += fmt.Sprintf("\nwhile recovering: %v\n%s", r, debug.Stack())
			}
		}()
		fn()
	}
	step(a.screen.Fini)
	step(a.emergencySave)
	step(a.shutdown)
	log := filepath.Join(a.stateDir, "crash.log")
	step(func() {
		if err := os.MkdirAll(a.stateDir, 0o700); err != nil {
			log = ""
			return
		}
		if err := os.WriteFile(log, []byte(report), 0o600); err != nil {
			log = ""
		}
	})
	return &CrashError{Report: report, Log: log}
}

// CrashError is what Run returns after a panic.
type CrashError struct {
	Report string // the panic and its stack
	Log    string // where Report was written, or ""
}

func (e *CrashError) Error() string { return e.Report }

// shutdown stops background work and restores the terminal.
func (a *App) shutdown() {
	select {
	case <-a.done:
		return
	default:
	}
	close(a.done)
	a.cancel()
	a.closeTerminal()
	for _, ds := range a.docs {
		ds.hl.Stop()
	}
	a.screen.Fini()
	waitTimeout(&a.bg, 2*time.Second)
}

func waitTimeout(wg *sync.WaitGroup, d time.Duration) {
	c := make(chan struct{})
	go func() { wg.Wait(); close(c) }()
	select {
	case <-c:
	case <-time.After(d):
	}
}

// requestQuit asks about unsaved files, saves the session and quits.
func (a *App) requestQuit() {
	dirty := a.dirtyDocs()
	if len(dirty) == 0 || !a.cfg.Files.ConfirmUnsavedClose {
		a.finishQuit()
		return
	}
	msg := fmt.Sprintf("%d file(s) have unsaved changes.", len(dirty))
	if len(dirty) == 1 {
		msg = fmt.Sprintf("%s has unsaved changes.", dirty[0].doc.DisplayName())
	}
	a.openDialog(newConfirm("Quit", msg, []string{"Save All", "Discard", "Cancel"}, 0, func(choice int) {
		switch choice {
		case 0:
			if a.saveAll() {
				a.finishQuit()
			}
		case 1:
			a.finishQuit()
		}
	}))
}

func (a *App) finishQuit() {
	a.saveSession()
	_ = a.recent.Save()
	a.quit = true
}

// forceQuit is used for signals: no prompts.
func (a *App) forceQuit() {
	a.emergencySave()
	a.saveSession()
	_ = a.recent.Save()
	a.quit = true
}

// emergencySave writes unsaved buffers to backup files so a crash or a
// killed terminal never loses work.
func (a *App) emergencySave() {
	for _, ds := range a.docs {
		if !ds.doc.Dirty() {
			continue
		}
		name := ds.doc.Path
		if name == "" {
			name = filepath.Join(a.stateDir, "recovered-"+ds.doc.DisplayName())
		}
		_ = os.MkdirAll(filepath.Dir(name), 0o755)
		_ = os.WriteFile(name+".codevim-recovered", ds.doc.Encode(), 0o600)
	}
}

// keyHint names a key for cmd that this terminal can deliver, for messages.
func (a *App) keyHint(cmd string) string {
	seq := keymap.Preferred(a.keys.KeysFor(keymap.Global, cmd), a.extKeys)
	if seq == nil {
		return "the command palette"
	}
	return seq.Display(a.mac)
}

// noteExtendedKey records proof that the terminal reports extended keys: no
// legacy byte sequence decodes to a chord that Legacy rejects.
func (a *App) noteExtendedKey(c keymap.Chord) {
	if !a.extKeys && !c.Legacy() {
		a.extKeys = true
	}
}

// tipAmbiguousKey explains, once per key, that a legacy terminal delivered
// Ctrl+Shift+<letter> as Ctrl+<letter>, so the user knows why the "wrong"
// command ran and which key to use instead.
func (a *App) tipAmbiguousKey(ctx string, c keymap.Chord, ran string) {
	if a.extKeys || c.Mod != keymap.Ctrl || len(c.Key) != 1 || c.Key[0] < 'a' || c.Key[0] > 'z' {
		return
	}
	twin := keymap.Chord{Mod: keymap.Ctrl | keymap.Shift, Key: c.Key}
	other, _ := a.keys.Lookup(ctx, keymap.Sequence{twin})
	if other == "" || other == ran || a.keyTipped[twin.String()] {
		return
	}
	a.keyTipped[twin.String()] = true
	title := other
	if cmd := a.cmds.get(other); cmd != nil {
		title = strings.TrimSuffix(cmd.Title, "…")
	}
	// Key first: the status bar truncates. The fix for the terminal itself
	// is in the Keyboard Shortcuts list and `codevim --keys`.
	msg := fmt.Sprintf("For %s use %s (this terminal sends %s as %s)", title, a.keyHint(other), twin.Display(a.mac), c.Display(a.mac))
	a.setStatus(statusWarn, msg)
}
