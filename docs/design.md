# CodeVim design

CodeVim is a non-modal terminal code editor written in Go. It aims for the
editing ergonomics of a desktop IDE (JetBrains-style shortcuts, tabs, a project
tree, fuzzy file search, project-wide search) with the footprint of a small
terminal tool: one static binary, no daemons, no language servers.

## Libraries

| Concern | Choice | Why |
|---|---|---|
| Terminal I/O | `github.com/gdamore/tcell/v2` | Cell-level double buffering (only changed cells are written), mouse, bracketed paste, focus events, true-color with automatic down-sampling to 256/16 colors, Windows console support, and it enables the kitty/`modifyOtherKeys`/win32-input keyboard protocols automatically when the terminal supports them. It also ships a simulation screen used by the UI tests. |
| Highlighting | `github.com/alecthomas/chroma/v2` | Pure Go, ~280 lexers including every language in the requirements, filename/MIME matching. |
| Config | `github.com/BurntSushi/toml` | Small, strict, reports undecoded (unknown) keys so we can warn about typos. |
| Integrated terminal | `github.com/creack/pty` + `github.com/hinshun/vt10x` | PTY spawn/resize plus a VT100/xterm state machine. The shell's output passes a filter that caps CSI counts at 9999 first (vt10x loops on huge counts and panics on negative ones), and a panic in the emulator ends only the panel's shell. Unix only; the panel reports "unsupported" on Windows. |
| Unicode | `github.com/rivo/uniseg` (already a tcell dependency) | Grapheme clusters and display widths. |

Written in-house because they are small and dependency-free: fuzzy matching,
`.gitignore` matching, clipboard integration (pbcopy / wl-copy / xclip / xsel /
clip.exe / OSC 52 / internal fallback), and the native project search.

`bubbletea`/`tview` were rejected: both add a widget/update model on top of
tcell that makes precise per-cell rendering and key handling harder, not easier.

## Package layout

```
cmd/codevim          CLI parsing (file[:line[:col]], dirs, --help, --version), panic-safe startup
internal/buffer      Text storage (line array), positions, Unicode helpers (graphemes, widths, words, wrapping)
internal/editor      Document (buffer + undo history + metadata), View (cursors, selections, scroll),
                     every editing operation, in-file search/replace. No terminal dependency.
internal/syntax      Language detection, chroma → token-kind mapping, background tokenizer with per-line cache
internal/keymap      Chord parsing/normalization (tcell events → "ctrl+shift+z"), sequences ("ctrl+k f"),
                     platform default keymaps, user overrides, conflict detection
internal/config      config.toml, platform config/state directories
internal/theme       Built-in themes (midnight, daylight, contrast) and user themes from themes/*.toml
internal/workspace   Lazy file tree, .gitignore matcher, git status
internal/search      Fuzzy matcher, project file listing, concurrent project text search (+ ripgrep)
internal/clipboard   System clipboard with fallbacks
internal/session     Per-project session and recent-files persistence
internal/termpanel   PTY-backed terminal emulator panel
internal/complete    Go code intelligence (go/types): suggestions, navigation and the Go refactorings
internal/textref     The refactorings for other languages, read from their syntax
internal/app         The tcell application: event loop, command registry, layout/splits, tabs, explorer,
                     dialogs, find bar, command palette, rendering
```

The editing engine (`buffer`, `editor`) never imports tcell. Everything a key
does is an `editor` method that can be unit-tested with plain strings.

## Text representation

Options considered:

* **Piece table** – cheap inserts and natural undo, but line indexing needs an
  extra balanced tree (VS Code's "piece tree") to be fast. Substantial code.
* **Rope** – good asymptotics everywhere, most complex to get right.
* **Gap buffer** – great for one cursor, poor for multiple cursors far apart and
  still needs a line index.
* **Array of lines** (chosen) – `[]string`, one entry per line, without the
  newline.

Why lines: rendering, highlighting, cursor movement, line operations (move,
duplicate, comment) and search all work line by line, so a line array makes
nearly every operation `O(line length)`. Inserting/removing lines is a `memmove`
of pointers (16 bytes × lines): about 1–2 ms for a million-line file, which is
acceptable for an interactive edit. Loading is fast because every line is a
substring of the file contents (no copies). Edited lines get their own
allocation. Positions are `(line, byte offset)`; cursor motion steps over
grapheme clusters, and display columns are computed with tab expansion and
East-Asian/emoji widths.

Trade-off accepted: a single 500 MB line would be slow to edit. That is outside
the target workload (source code).

## Documents, views, history

* `Document` owns the buffer, path, line ending (LF/CRLF, detected on load and
  preserved on save), BOM flag, undo history and a version counter. It
  notifies registered listeners about each change.
* `View` is one editor tab in one pane: cursors (each with anchor/selection and
  a sticky "goal" column), scroll position, options. Several views can show the
  same document (split panes); every change is broadcast so each view shifts its
  own cursors and scroll offset.
* Multiple cursors: every edit is applied cursor by cursor through
  `Document.Replace`; the change broadcast keeps the other cursors correct, so
  there is no special multi-cursor arithmetic. Overlapping cursors are merged.
* Undo history stores groups of `{start, oldText, newText}` changes plus the
  cursor state before/after. Consecutive typing or deletion merges into one
  group until a pause (1 s), a word boundary, a cursor jump, or a different kind
  of edit. Compound commands (paste, move line, replace all, multi-cursor
  typing) are always a single group. Undoing back to the saved state clears the
  modified marker.
* Saving writes to a temp file in the same directory, fsyncs, preserves the
  file mode, then renames over the original (atomic on POSIX). If the rename is
  not possible (e.g. cross-device or Windows locking) it falls back to an
  in-place write.

## Syntax highlighting

Chroma tokenizes whole strings, does not expose its lexer state, and its
regex lexers are slow (about 0.8 MB/s for Go: a 10k-line file takes ~220 ms).
Re-lexing the whole document after every edit is therefore not an option for
large files. The strategy:

1. Tokens are converted into per-line spans (`start, end, kind`) and cached
   per document.
2. On edit, the cache is shifted (lines inserted/removed) so unaffected lines
   keep their colors immediately, and the edited lines are re-lexed on the spot
   in isolation (cheap; a line inside a block comment or multi-line string
   keeps that color).
3. After a 40 ms debounce a background job re-lexes a snapshot. Documents up to
   8 KiB are re-lexed completely. Larger documents are re-lexed
   **incrementally** (`syntax.Retokenize`): lexing restarts at the nearest line
   above the edit that looks like a top-level declaration in column 0 and does
   not follow a string or comment; the unchanged lines between that point and
   the edit must reproduce the cached spans exactly (otherwise an earlier
   restart line is tried), and lexing stops at the first top-level line after
   the edit where the output agrees with the cache again. Because lexers look
   ahead across line breaks (`name(?=\s*\()`), the nearest non-blank line
   above the edit is always re-lexed. A typical edit re-lexes 5–20 lines
   (0.5 ms instead of 220 ms for the 10k-line file). Inside a very long
   function the pass covers the whole function, so in large documents the
   debounce grows by 1 ms per 10 KiB, up to 300 ms: the edited lines are
   coloured at once by step 2 meanwhile.
4. Incremental results are exact for ordinary typing (verified by randomized
   tests against a complete lex in Go, Python and JavaScript), but an edit can
   change how *earlier* lines lex — typing `*/` that closes a comment opened
   above, or a quote that terminates a string Chroma had treated as
   unterminated. So once the user pauses, documents that were updated
   incrementally are re-lexed completely in the background. The pause is
   600 ms plus 1 s per 256 KiB, up to 15 s: a complete lex costs about a
   second of CPU per megabyte (Chroma's regexp engine allocates on every
   attempt), and in a big file it would otherwise run on every pause.
5. Jobs run on at most two goroutines, are cancelled by newer edits (the
   context is checked while iterating tokens), and results are dropped if the
   document changed meanwhile. A lexer panic disables highlighting for that
   pass instead of crashing. Files above `max_highlight_bytes` (default 4 MiB)
   are shown without highlighting.

Rendering only touches visible lines, so per-frame cost is proportional to the
window size, not the file size. The UI draws on `frameScreen` (`app/frame.go`),
which keeps the frame being drawn and the one tcell was last given and hands
tcell only the cells that differ. Every frame starts by filling the screen
with spaces, and tcell (v2.13) marks a cell for output whenever its content
changes, even when the frame ends with the content it had; without the
buffer every visible character was written to the terminal again on every
keystroke, scroll step and background update (about 15 KB a frame).

The terminal modes CodeVim needs (bracketed paste, focus reports, mouse button
and drag reports) are asked for at start-up, after "Reload Settings", on every
focus-in, and 200 ms after a resize stops, together with a full redraw. A
terminal can drop them on its own: Termvim resynchronises a pane after a
resize by resetting it and replaying its copy of the screen, and its replay
switched mouse reporting off (it sets each mouse mode on or off in turn, and
switching any of them off switches reporting off), so the mouse stopped
working and the wheel sent arrow keys that moved the caret.

## Event loop and concurrency

All UI state is owned by one goroutine running `screen.PollEvent()`. Background
work (highlighting, file listing, project search, git status, clipboard reads
are synchronous but bounded with a timeout, terminal output) never touches UI
state; it posts a closure event (`app.post(func())`) that runs on the loop.
Each job has a context; replacing or closing its owner cancels it. Redraws are
coalesced: the loop only draws when no other event is pending, so pastes and
key repeats don't render every intermediate state. When idle the process blocks
in `PollEvent`, waking once a second for the disk check below. That check is
posted with `postQuiet`, which does not ask for a redraw: it posts again, with
a redraw, only when it found something.

The terminal is restored on normal exit, on panics (recovered in `App.Run`,
which calls `screen.Fini()` first, then writes modified buffers to recovery
copies and the stack to `crash.log` in the state folder, and returns it to
`main`), and on SIGTERM/SIGHUP/SIGINT (same recovery copies, no prompts).

**Recovery copies** (`recovery.go`) are written to `recovered/<time>/<full path>`
in the state folder. Next to the originals they were picked up by tools that
read whole folders: Helm rendered `templates/service.yaml.codevim-recovered` as
a second Service. `main` prints where they are, and `recovered/unseen.json`
makes the next start offer to open them, since nobody reads the output of a
terminal that was closed.

**Changes on disk.** Other programs (a shell, git, a formatter) change the
project too. Once a second the loop reads again, in the background, every
folder the explorer has loaded, and compares a signature of its entries
(names and kinds) with the one stored when the tree read it; any difference
refreshes the tree, the file list and git status. Polling costs a directory
read per loaded folder and needs no OS watch handles (kqueue needs one per
file). Open files are checked on the loop: a missing file marks its tab
"(deleted)" and keeps the text (saving writes it again), and a file without
unsaved changes that changed on disk is reloaded. Files with unsaved changes
are only reconciled when the user switches to them or back to CodeVim, which
asks. Switching back to CodeVim also checks at once and reads git status
again (one read at a time; a switch during one asks for one more). Folders
the explorer has not read may have changed too, so the file list is marked
stale and listed again when something next uses it, not on every switch of
windows. End-to-end tests run the real binary in a
pseudo-terminal and check that the alternate screen is left in each case.

## Keyboard

See [keybindings.md](keybindings.md). Summary: every action is a registered
command; keys map to command IDs through a keymap that supports chords and
two-key sequences. Defaults are platform-specific (macOS/Linux) and each
shortcut that needs a modern keyboard protocol has a legacy-safe alternative,
usually a `Ctrl+K <key>` sequence. The command palette (`F1`, `Ctrl+Shift+A`,
`Ctrl+K A`) reaches every command.

Before tcell takes the terminal, `internal/termcaps` sends the kitty flags
query (`CSI ? u`), XTQMODKEYS (`CSI ? 4 m`) and primary device attributes
(`CSI c`, which every terminal answers and so ends the wait early; 150 ms cap).
Without kitty or modifyOtherKeys, `keymap.Chord.Legacy` decides which bindings
the terminal can deliver: hints, menus and the status bar show those, and a
Ctrl+letter whose Ctrl+Shift twin is bound triggers a one-time status tip. A
chord that no legacy byte sequence can produce (checked exhaustively in
`TestLegacyBytesDecodeToLegacyChords`) proves extended reporting works, which
covers terminals that ignore the query. `codevim --keys` shows the result and
every decoded key.

## Search

* **Quick file search**: the project file list is built once in the background
  (respecting `.gitignore`, hidden-file and exclude settings) and listed again
  in the background on any change seen on disk and when Search Files or
  project search opens; after CodeVim gets focus back, its next use lists it
  again. The old list serves until the new one is ready. Matching is an fzf-style subsequence scorer:
  bonuses for word/path boundaries, camelCase humps, consecutive runs and
  basename hits; recent files get a boost.
* **In-file search**: literal or regex, case-sensitive/insensitive, whole word;
  matches are computed per document version and highlighted in view.
* **Project search**: uses `rg` when installed (`--null --line-number
  --column`), otherwise a bounded worker pool (`min(8, NumCPU)`) over the file
  list, skipping binary files (NUL in the first 8 KiB) and files over 8 MiB.
  A plain-text query first rules out files without the text: `bytes.Contains`,
  on an ASCII-lower-cased copy when case is ignored. Go's regexp is slow for
  `(?i)` literals, and this made the default search of Go's source tree
  about seven times cheaper. (`(?i)` also matches k with the Kelvin sign and
  s with the long s, so files with those characters go to the regexp.)
  Results stream into the dialog; closing it or typing a new query cancels the
  previous search.

## Configuration

`config.toml`, `keybindings.toml` and `themes/*.toml` live in the config
directory:

* Linux and macOS: `$XDG_CONFIG_HOME/codevim`, or `~/.config/codevim`
* Windows: `%AppData%\codevim`
* `CODEVIM_CONFIG_DIR` overrides all of them.

Session state (open files, cursors, explorer state, recent files) lives in
`$XDG_STATE_HOME/codevim` (default `~/.local/state/codevim`; `%LocalAppData%`
on Windows). Missing files mean defaults; unknown keys produce a warning in the
status bar instead of an error.

## Visual language

The interface is drawn from three ideas, implemented once in
`internal/app/chrome.go`, so every surface says the same thing the same way:

* **One accent, one meaning.** A thin accent bar (`▎`) marks the current
  thing in the area that has the keyboard: the active tab, the explorer
  cursor row, the selected row of a list or menu. In an unfocused pane the
  tab's bar is grey, so in a split you can see where typing will go.
  The explorer title takes the accent colour while the explorer has focus.
* **Floating surfaces sit on a shadow.** Dialogs and menus darken the cells
  right of and below them (the text underneath stays), which separates them
  from the code without a heavy frame. Dialog buttons are solid chips,
  right-aligned; the focused one is filled with the accent, or with the
  danger colour when it throws something away (Delete, Discard). The safe
  choice is the default.
* **Chrome never costs a column.** Scroll thumbs are drawn on a border or
  divider that is already there, indent guides in the tree's own indent.
  Sidebar, tab bar and status bar share one background so the editor is the
  only bright surface.

The terminal panel follows the same rules. Its header reads
`TERMINAL  <shell or the title the shell set>`, takes the accent colour while
the shell has the keyboard, and on the right says how to leave or enter with
the keyboard (`Alt+F12 hide` / `Alt+F12 focus`) next to a `×` that hides the
panel. The header is also the resize handle. Without the keyboard the shell's
caret is a grey block. When the shell exits, its output is dimmed and kept, an
`exited` chip appears, and a Restart button (also *View: Restart Terminal*)
starts a new one; clicking the old output does not discard it. Shell colours
come from the theme (`terminal.ansi0`–`15`), so output is readable on the
light theme; there, "white" text is drawn dark on the panel but stays white on
a coloured background. 24-bit colours are passed through.

Layout adapts instead of clipping: the sidebar takes at most 30% of a narrow
terminal until you drag it; the status bar drops encoding, line ending and
indentation (in that order) before it shortens the file path, and never drops
the caret position; the start screen loses its spacing, then its header.

`CODEVIM_UI_GALLERY=<dir> go test ./internal/app -run TestUIGallery` renders
real frames of every major screen to `<dir>/index.html`
(`CODEVIM_UI_GALLERY_THEMES=midnight,daylight,contrast` for all themes) for
reviewing visual changes side by side.

## Code suggestions

`internal/complete` ranks what can be typed at the caret; `app/suggest.go` is
the popup. Candidates come from:

* **Words** — identifiers in the document (with the kind its highlighting
  gives them, and a bonus for being near the caret), in other open documents
  of the same language, and in the project's files with the same extension
  (counted once in the background, at most 3,000 files / 40 MB, and again
  after a save). After `x.`, names that followed `x.` elsewhere come first,
  so member suggestions work in any language.
* **Keywords** of the language.
* **The Go type checker**, for Go files: `go/types` checks the package being
  edited, with the unsaved text of open files, on a background goroutine.
  Imports (standard library, module packages, dependencies located with
  `go list`) are checked once from source without function bodies and kept
  until their files change. One `go list -deps` per main package's folder
  locates every dependency at once (go/build would run `go list` for each
  import; opening a file of this repository took 5 s of CPU), again when
  go.mod or go.work changes. Whether a non-module-cache package's files
  changed is checked at most once a second. The edited file is checked with
  its function bodies; the other files of its package only for their
  declarations, parsed without bodies and kept until their size or
  modification time changes. After `x.` it lists x's fields and methods,
  promoted ones included; elsewhere, the names in scope at the caret (locals
  declared before it, parameters, package declarations, imports, builtins),
  each with its signature or type. The first request in a module takes a
  second or two, so opening a Go file warms the cache; later ones take
  10–20 ms.

The word list is shown at once and the type checker's answer is merged in
when it arrives (the popup's border says "loading types…" meanwhile). Matching
is IDE-like: case-insensitive, by prefix or by the starts of the words in an
identifier, with the first character at a word start; scores add the
source's relevance and recently accepted suggestions.

## Parameter info

The call around the caret is found by scanning at most 60 lines back to the
caret, keeping a stack of open brackets and the commas in each, skipping
strings and the language's comments; the innermost `(` preceded by a name
(not a keyword, not the function's own declaration) is the call, and its
comma count the argument. In Go the name is resolved by the type checker,
reading the file as if a `)` followed the caret when the call is not closed
yet, and the parameters come from its `types.Signature` (builtins from a
table). Other languages take the parameter lists of the name's declarations,
found with Go to Declaration's patterns in open documents and then the
project (cached for 30 s); Python's `self` and `cls` are dropped.

## Code navigation

Go to Declaration and Find Usages share the suggestion engine's type
checker. For Go files:

* **Declaration**: the package is checked with bodies and the identifier at
  the caret looked up in `types.Info` (Uses, then Defs, then a type switch's
  implicit objects). Imported objects carry positions in the importer's file
  set, so a declaration in the standard library or the module cache opens
  like any file; predeclared names open `$GOROOT/src/builtin/builtin.go`.
* **Usages**: an object is identified by a key that survives separate
  type-checks: `pkgpath.Name`, `pkgpath.Type.Method`, `pkgpath.Type.Field`,
  or the file and offset of a local. The package is checked with its tests,
  then, for an exported name, every package of the module whose files
  import it (found by parsing import clauses only). Each one's Defs and Uses
  are matched by key. Results are listed in a filterable dialog.

Other languages (and Go code the checker can't place) search the project's
files of the same language: declarations by a pattern of common declaration
forms (`func`, `def`, `class`, `fn`, `let x = () =>`, a method header in a
class body, a C function definition), usages by whole word.

Jumps from declarations, usages, Go to Line and Find in Project are recorded
(at most 100) for Back and Forward.

## Rename

Rename builds on Find Usages. In Go, the occurrences are the name's
declaration and uses in the packages that can see it; names declared
outside the module (standard library, dependencies, builtins), `init`, `_`
and imports without an explicit name are refused. Before anything is
written, the searched packages are type-checked twice with a temporary
importer that reads overlaid text, so that packages of the module importing
each other see the edit: once as they are and once renamed. The rename is
reported as unsafe when

* the renamed code has errors the current code doesn't (messages compared
  with the new name read as the old one, so existing errors don't count),
* an edited identifier resolves to another object (the new name is
  shadowed there), or
* an identifier that wasn't edited resolves to the renamed object (the
  rename captures another name's use).

The user can still go ahead. Other languages rename whole-word matches in
files of the same language, after review.

Edits to open documents go through their buffers as one undo group each;
other files are written atomically. The rename is remembered with each
document's version after it and each file's content before and after, so
that undo in any of the documents, while its last change is the rename,
undoes it everywhere (skipping files changed since), and redo redoes it.

## Safe Delete

In Go (other languages: see below). The name's uses are found and the packages checked as for
Inline. What is removed depends on the declaration: a function or method
(with the comment lines above it and a blank line), a type (its spec, or
its whole declaration, and every method whose receiver names it, in any
file of the package), a struct field or interface method (its line, or
its name from a shared `a, b int`), a var or const (its spec or
declaration, or its name and value from a list, or `_` in place of a name
whose value is one multi-value call), a `:=` name (its statement, or `_`
when others share it). A local value with calls is kept as a statement
(`f()`, or `_ = <-ch`); a package one is reported. In a const group, the
next spec gets the deleted one's type and value written out when it was
repeating them, and later specs counting with iota are reported. A
parameter is removed with Change Signature, arguments included.

Uses inside what is removed (a method's use of its type, a recursive
call) don't count; the others are returned as usages, and the dialog
offers to list them before deleting anyway. `init`, `main`, receivers,
named results, imports and parameters of function literals are refused.
The result is type-checked; the problems are shown when there are no
usages to explain them. Imports only the deleted code used are removed.

## Change Signature

In Go (other languages: see below), for functions and methods with source in the module (not
interface methods or generic functions). The declaration and its uses
are found and checked as for Inline. Parameters are listed one per name
with their type as written; each keeps the index it had (`From`), new
ones have -1 and a default value, which is required when there are
calls. Names must be all present or all absent, distinct, not the
receiver's; types and defaults must parse; only the last parameter may be
variadic, and the variadic one must stay last.

The parameter list is rewritten with neighbours of one type sharing it
(`a, b int`), the results replaced as typed, and the name changed at
every occurrence, value uses included. In the body, uses of renamed
parameters are renamed; uses of removed ones, and outer names a new or
renamed parameter would now hide, are reported. Each call's arguments are
grouped by parameter (all the variadic ones in one group, keeping a
trailing `...`), then written in the new order with defaults for new
parameters; a method expression's receiver stays first. Calls whose
arguments come from one multi-value call are left and reported, and
dropped arguments with calls are reported. The result is type-checked,
gofmt-formatted when the file was, and applied as Inline's edits are.

## Inline

In Go (other languages: see below). The name at the caret is resolved and its uses found as for Find
Usages; the packages they are in are type-checked again together (with
the declaring package), and the edits are made on those checks.

A local variable must be declared with a value (`x := v`, `var x = v`, one
of a list) and never assigned, incremented, address-taken, or changed
through a field, an array element or a pointer method afterwards. A
constant must have its own value (not iota, not implied by the line
above). The value is copied to each use, parenthesized by precedence,
with a conversion when the declaration names a type the value doesn't
have. Warnings: a value with calls that would run more than once or at
another time, and variables it reads that change before a use.

A function or method must have a body with one `return`, at the end, no
`defer`, `recover` or labels, no named results or type parameters, and
not call itself. Each call's receiver (with the `&` or `*` and embedded
fields Go adds implicitly) and arguments are matched to the parameters
(variadic ones into a slice literal). A parameter is replaced by its
argument when the argument is pure (no calls but conversions and len,
cap, min, max; no receives; no new slices or maps) and either a name or
constant or used once, or when it is used once and nothing else in the
body could run before it; otherwise `p := arg` (or `var p T = arg` when the
types differ) is declared first. Unused parameters drop pure arguments
and keep others as `_ = arg`. The body's statements go before the
statement that has the call (with the same placement rules as Extract
Variable), re-indented; a call statement is replaced by them. The return
value takes the call's place, converted when the function's result type
differs from the value's (an interface, say). Names the body declares
are numbered when they would clash with any name in scope at the call,
declared anywhere in the calling function, used in the arguments, or
declared by an earlier inline in the same function. Names from the
function's package are qualified, and unexported ones refused, when the
call is in another package; package names follow the calling file's
imports, which are added when missing.

Untyped constants put where a context gives them their type are checked
after the first type check: when their new context would type them
differently, or would compute a larger constant expression differently
(a division, shift, float or string in it), they get a conversion to the
type they had, and the packages are checked again. Every name copied is
checked to mean what it meant (locals by their declaration's moved
position). Calls inside another inlined call's arguments, value uses and
other refused calls are kept, and the declaration with them. Removing a
declaration takes its comment and a blank line; imports used only by
replaced or removed text go too. Edited files that were gofmt-formatted
are formatted again, and the caret follows by counting non-space bytes.
The edits apply to open documents as one undo step each and to other
files on disk; a Ctrl+Z in a document undoes all of them.

## Extract Variable

In Go (other languages: see below). The selection must be exactly one expression with a single value
(not a type, `nil`, a builtin, an assignment target, an address operand, a
call's function or a struct literal's field name). The declaration goes
before the innermost statement of a block that contains it, so the
expression is refused when that would change how often or whether it is
evaluated: a `for` condition or post statement, the right operand of `&&`
or `||`, an `else if`, a `case` expression, a select case, a type switch
guard; also when it uses a name declared earlier in the same statement.

Other occurrences are those with the same `types.ExprString` whose names
resolve to the same objects, from the statement to the end of its block,
outside function literals, before the first statement that changes one of
the expression's variables (assignment, `++`, `&`, a range variable, a
method call). Expressions with calls (other than conversions, `len` and
`cap`), receives or function literals only ever replace the one selected.

Names come from the expression (a call's function without `Get`, `New`,
`To`…; a selector's field; an indexed plural's singular), else the type
(`err`, `s`, `n`, `ok`, a named type's name), numbered when taken. A name
already declared in the block is refused; the result is type-checked, and
new errors or later uses of the name that would now mean the new variable
are shown before anything changes.

## Extract Method

In Go (other languages: see below). The selection is trimmed and must be a run of whole statements of
one block (or case clause), or exactly one expression that isn't assigned
to or addressed. Within the enclosing function's type-checked body:

* **Parameters** are the function's variables declared before the
  selection and read in it, in order of first use. The receiver isn't one:
  using it (or the receiver type's type parameters) makes the new function
  a method on the same receiver; using the function's own type parameters
  copies its type parameter list.
* **Results** are the variables declared in the selection and used after
  it, then the outer variables it changes (assigns, increments, redeclares
  with `:=`, changes a field or element of a struct or array value, or calls
  a pointer method on) that are used outside it. The call is `a, b := f(…)`
  when every result is new, otherwise new ones are declared first and the
  call assigns with `=`. An expression's results are its value types.
* **Refused**: `return`, `defer`, `fallthrough`, and `break`, `continue`
  or `goto` that leave the selection; taking an outer variable's address.

Types are written with the file's import names. The function is formatted
with `go/format`, added after the enclosing declaration, and the package is
type-checked before and after; new errors (a type from a package the file
doesn't import, say) are shown before anything changes.

## Refactoring other languages

Extract Variable, Extract Method, Inline, Change Signature and Safe Delete
work the same way in JavaScript (and JSX), TypeScript (and TSX), Python,
Ruby, Java, Kotlin, Swift, Rust, C, C++, C#, PHP, Lua, Dart, Scala and
Groovy, through `internal/textref`. Both engines take the same requests
and return the same plans (`app.refactorer`), so the commands, dialogs,
previews and multi-file undo are shared. There is no language server: the
engine reads the code itself.

* **Profiles.** Each language has a profile: how blocks are written
  (braces, indentation, or `end`), whether statements end with `;`, how a
  parameter is written (`name`, `name: Type` or `Type name`), how a
  variable is declared, the receiver (`this`, `self`), the keywords, how
  several values are returned, and naming style.
* **Scanning.** Chroma's tokens mark strings and comments, so code inside
  them is never touched (Ruby heredocs are joined into one string, keeping
  `#{...}` as code). The rest is split into tokens, then blocks (functions,
  classes, control blocks) and statements, which follow continuation lines,
  chained calls, `} else {` and Ruby's `return if x` modifiers.
* **Expressions** are parsed with each language's operator precedence, so
  inlined values get parentheses only where they need them, and Extract
  Variable offers the expressions around the caret innermost first. A loop
  variable (`x in xs`), a destructured name, a call's argument list or part
  of an interpolated string is never offered.
* **Names and calls** are found by name across files of the same language
  family (JS and TS, C and C++), skipping strings, comments, member names
  of other objects, object keys and parameters. A method's calls are those
  through `this`/`self` in its class and through other objects anywhere,
  so the dialogs say the usages are text matches.
* **Checks** refuse what can't be done safely rather than guess: a return,
  `break` or `yield` the extracted code can't keep, a getter or setter, a
  value that makes a new list or object inlined twice, a recursive
  function or one with early returns, a parameter order the language
  forbids (`**kwargs`, a rest parameter, Ruby's `&block` and keywords). What
  might be wrong is listed before the change: a guessed type, calls in a
  value that would run more often, a name that changes after the
  declaration.
* **Results** follow the file's own style: its indent, `;` or
  not (a line starting with `(` or `[` gets a `;` in JavaScript without
  semicolons), `pass` where Python would leave a block empty.

`internal/textref/samples_test.go` checks the engine against real code: set
`SAMPLES` to a folder of source files and it runs every refactoring all over
each file, then has `python3`, `node` and `ruby` parse the results. On
projects from Homebrew and npm, 1,584 refactorings left 9 that didn't parse.

## Extensibility

Language servers (diagnostics, rename, refactorings) are out of
scope. The hooks they would need already exist: documents broadcast changes
(an LSP client would subscribe and send `didChange`), commands are registered
by ID, the renderer draws spans per line (diagnostics would add another span
layer), and suggestion sources are plain functions that return items.

## Acceptance criteria

Targets, and the numbers measured on an Apple M1 Pro (Go 1.27, `go test
-bench`, simulation screen for UI benchmarks, a pseudo-terminal for the
binary):

| Area | Criterion | Measured |
|---|---|---|
| Startup | `codevim --version` < 20 ms | 8.7 ms (median of 20 runs, incl. process spawn) |
| Startup | Open a 10k-line Go file and draw the first frame < 50 ms | 6.7 ms (`BenchmarkStartup`) |
| Memory | Opening a 10 MB source file adds < 3× its size | RSS 18 MB → 41.5 MB (≈2.3×) |
| Typing | Insert a character into a 100k-line document (history, listeners) < 50 µs | 0.4 µs (`BenchmarkTypeInLargeDocument`) |
| Typing | Key event → edit → full frame, 100k-line document | 1.0 ms (`BenchmarkKeystroke`) |
| Highlighting | Re-highlight after an edit in a 10k-line Go file | 0.56 ms incremental vs 221 ms full (`BenchmarkRetokenizeEdit`, `BenchmarkTokenizeGo`) |
| Rendering | Full redraw of a 200×60 window with highlighting < 2 ms | 1.1 ms (`BenchmarkRenderFrame`) |
| Scrolling | Page-down through a 100k-line file, per frame < 2 ms | 1.1 ms (`BenchmarkScroll`) |
| Project search | Native search of 5,000 files (~55 MB) < 1 s | 0.25 s (`BenchmarkProjectSearch`) |
| File search | Fuzzy-rank 50,000 paths | 4.3 ms (`BenchmarkFuzzyRank`) |
| Idle CPU | < 0.5% when no input (the disk check runs once a second) | 0.11% over 30 s, 15 wake-ups/s, nothing written to the terminal; 0.18% with Go's source tree (12,000 files) open |
| Typing | Type Go at 12 characters/s into this repository's render.go, suggestions on | 29% of one core (77% before frameScreen, the sibling cache and the batched `go list`); 0.45 MB written to the terminal in 15 s (8.1 MB before) |
| Go engine | Warm up for a file of this repository | 0.5 s, 0.16 s of `go list` CPU (2.6 s and 4.9 s with go/build's per-import `go list`) |
| Big file | Type in a 2.6 MB generated Go file, then pause | 5.0 s of CPU for 27 characters and the pause (8.8 s before the size-scaled delays); footprint as before (≈120 MB) |
| Project search | Case-insensitive search of Go's source tree (156 MB) | 1.35 s of CPU (3.1 s without the literal prefilter) |
| Robustness | Terminal restored after quit, panic, SIGTERM; race-free | e2e PTY tests; `go test -race ./...` clean; no goroutine leaks across open/close cycles |
