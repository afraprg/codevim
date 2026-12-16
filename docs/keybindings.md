# Keybindings

Every action in codevim is a command with an ID (for example `file.save`).
Keys are bound to command IDs, so the keyboard, the command palette and the
mouse all run the same code. Press `Ctrl+K H` (or run **Keyboard Shortcuts**
from the palette) for a searchable list of the bindings that are active right
now, including your overrides and any conflicts.

## Terminal compatibility

Terminals deliver keys as byte sequences, and many combinations are lost on the
way:

* **Cmd (⌘) on macOS** is almost always captured by the terminal app (Cmd+C,
  Cmd+S, Cmd+W…). codevim binds the JetBrains Cmd shortcuts *and* the same
  shortcut with Ctrl, so Ctrl+S, Ctrl+Z… work in every macOS terminal. Cmd
  shortcuts only arrive in terminals that forward Super/Cmd through the kitty
  keyboard protocol and are configured not to consume them.
* **Ctrl+Shift+letter** sends the same byte as Ctrl+letter in legacy mode
  (macOS Terminal.app, GNOME Terminal/VTE, tmux without `extended-keys`). It is
  only distinguishable when the terminal supports the kitty keyboard protocol or
  xterm `modifyOtherKeys` (kitty, Ghostty, WezTerm, Alacritty, foot, iTerm2 with
  "CSI u" reporting, Windows Terminal, xterm). codevim enables those protocols
  automatically. So in Terminal.app, **Ctrl+Shift+F opens Find (Ctrl+F) and
  Ctrl+Shift+A selects all (Ctrl+A)**: use Ctrl+K F and F1 there. In iTerm2,
  turn on Settings → Profiles → Keys → "Report keys using CSI u"; in WezTerm
  set `enable_kitty_keyboard = true`.
* **Ctrl+Tab, Ctrl+Backspace, Ctrl+/** follow the same rule. Ctrl+/ is
  special-cased: most legacy terminals send `0x1F` for it, which codevim reads
  as Ctrl+/.
* **Option/Alt on macOS** only works as Alt when the terminal sends it as Meta
  ("Use Option as Meta key" in Terminal.app, "Esc+" in iTerm2). Otherwise
  Option types special characters.
* **Ctrl+S / Ctrl+Q** (XON/XOFF) and **Ctrl+Z / Ctrl+C** (signals) are safe:
  codevim switches the terminal to raw mode, so it receives them as keys.
* **tmux / screen**: add `set -s extended-keys on` (tmux ≥ 3.2) to forward
  modified keys; otherwise the legacy fallbacks below apply.

Nothing essential depends on a modern protocol. Every shortcut that needs one
has a fallback that works in a plain VT100-style terminal, usually a
**`Ctrl+K` sequence**: press Ctrl+K, release, then press the second key. The
status bar shows `Ctrl+K …` while a sequence is pending. **F1** opens the
command palette, which reaches every command.

codevim asks the terminal at startup which protocols it supports. When the
answer is "none", menus, hints and the status bar show the fallback keys
instead, the Keyboard Shortcuts list (Ctrl+K H) marks keys the terminal cannot
send with †, and the first time a key such as Ctrl+F arrives that might really
have been Ctrl+Shift+F, the status bar names the key to use instead.

To see exactly what your terminal sends, run **`codevim --keys`**: it reports
the detected protocols and, for every key you press, the key codevim receives
and the command it runs (Esc twice quits).

## Default bindings

"Fallbacks" work in every terminal. On macOS every `Cmd+X` binding also has a
`Ctrl+X` twin unless that combination is already taken by another macOS
JetBrains shortcut.

### Files and tabs

| Command | Linux / Windows | macOS | Fallbacks |
|---|---|---|---|
| Save file | Ctrl+S | Cmd+S | Ctrl+S |
| Save all | — | — | Ctrl+K S |
| Open file (path prompt) | Ctrl+O | Cmd+O | Ctrl+O |
| New file | Ctrl+N | Cmd+N | Ctrl+N |
| Close tab | Ctrl+W | Cmd+W | Ctrl+W |
| Quit | Ctrl+Q | Cmd+Q | Ctrl+Q |
| Next tab | Ctrl+Tab, Alt+Right | Ctrl+Tab, Cmd+Shift+] | Ctrl+PgDn, Ctrl+K → |
| Previous tab | Ctrl+Shift+Tab, Alt+Left | Ctrl+Shift+Tab, Cmd+Shift+[ | Ctrl+PgUp, Ctrl+K ← |
| Move tab left / right | Ctrl+Shift+PgUp / PgDn | same | Ctrl+K , / Ctrl+K . |
| Recent files | Ctrl+E | Cmd+E | Ctrl+E |
| Rename current file | Shift+F6 (on no name), explorer | same | palette |

### Editing

| Command | Linux / Windows | macOS | Fallbacks |
|---|---|---|---|
| Undo | Ctrl+Z | Cmd+Z | Ctrl+Z |
| Redo | Ctrl+Shift+Z | Cmd+Shift+Z | Ctrl+K Z |
| Copy / Cut / Paste | Ctrl+C / X / V | Cmd+C / X / V | Ctrl+C / X / V, Ctrl+Insert / Shift+Delete / Shift+Insert |
| Select all | Ctrl+A | Cmd+A | Ctrl+A |
| Duplicate line or selection | Ctrl+D | Cmd+D | Ctrl+D |
| Start new line below / above | Shift+Enter / Ctrl+Alt+Enter | Shift+Enter / Cmd+Alt+Enter | Ctrl+K N / Ctrl+K Shift+N |
| Delete line | Ctrl+Y | Cmd+Backspace | Ctrl+Y |
| Toggle line comment | Ctrl+/ | Cmd+/ | Ctrl+/ (0x1F) |
| Move line up / down | Alt+Shift+↑ / ↓ | Option+Shift+↑ / ↓ | Ctrl+K ↑ / Ctrl+K ↓ |
| Indent / unindent | Tab / Shift+Tab | Tab / Shift+Tab | — |
| Select next occurrence | Alt+J | Ctrl+G | — |
| Unselect last occurrence | Alt+Shift+J | Ctrl+Shift+G | Ctrl+K U |
| Select all occurrences | Ctrl+Alt+Shift+J | Ctrl+Cmd+G | Ctrl+K J |
| Add cursor above / below | — | — | Ctrl+K [ / Ctrl+K ] |
| Add / remove cursor | Alt+Click | Option+Click | — |
| Clear extra cursors / selection | Esc | Esc | — |
| Start new line below | Shift+Enter | Shift+Enter | — |
| Start new line above | Ctrl+Alt+Enter | Cmd+Option+Enter | — |
| Delete word left / right | Ctrl+Backspace / Ctrl+Delete | Option+Backspace / Option+Delete | Alt+Backspace |
| Jump to matching bracket | Ctrl+Shift+M | Ctrl+Shift+M | Ctrl+K M |
| Show code suggestions | Ctrl+Space | Ctrl+Space | Ctrl+K Space |
| Show parameter info | Alt+P | Cmd+P | Ctrl+K I |

### Code suggestions (while the popup is open)

The popup opens by itself as you type a name or a dot in code (not in
comments or strings; `suggestions = false` in `config.toml` turns that off),
and with **Ctrl+Space** anywhere. Keys it does not use go to the editor, so
you can keep typing to narrow the list.

| Key | Does |
|---|---|
| ↑ / ↓, PgUp / PgDn | choose a suggestion |
| Enter | insert it (a function gets its parentheses, with the caret inside when it takes arguments) |
| Tab | insert it, replacing the rest of the word after the caret |
| Esc | close the popup |
| Click | insert the suggestion clicked; the wheel scrolls the list |

Typing matches the start of the name or the starts of the words in it:
`nsm` and `NewSM` both find `NewServeMux`. On macOS, Ctrl+Space usually
switches the input source; use **Ctrl+K Space**, or turn that shortcut off in
System Settings → Keyboard → Keyboard Shortcuts → Input Sources.

### Parameter info

While the caret is inside a call's parentheses, a hint above the line lists
the function's parameters, the one being typed in bold (for a variadic
function, the last one takes every later argument; dimmed means more
arguments than parameters). It opens when you type `(` after a name or
accept a function suggestion, and with **Ctrl+K I** (Alt+P, Cmd+P on macOS)
anywhere in a call. It follows the caret into nested calls and back, and
closes when the caret leaves the call or with **Esc**. `parameter_hints =
false` stops it opening by itself.

### Navigation

| Command | Linux / Windows | macOS |
|---|---|---|
| Character / line | Arrows | Arrows |
| Word | Ctrl+← / → | Option+← / → (also Alt+B / Alt+F) |
| Line start (smart) / end | Home / End | Home / End, Cmd+← / → |
| Document start / end | Ctrl+Home / Ctrl+End | Cmd+↑ / ↓, Ctrl+Home / End |
| Page | PgUp / PgDn | PgUp / PgDn |
| Scroll without moving cursor | Ctrl+↑ / ↓ | — |
| Extend selection | add Shift to any of the above | add Shift |
| Go to line[:column] | Ctrl+G | Cmd+L (Ctrl+L) |

### Code navigation

| Command | Linux / Windows | macOS | Fallbacks |
|---|---|---|---|
| Go to declaration (on a declaration: its usages) | Ctrl+B, F12, Ctrl+Click | Cmd+B, Ctrl+B, F12 | Ctrl+K G |
| Find usages | Alt+F7, Shift+F12 | Alt+F7, Shift+F12 | Ctrl+K Shift+G |
| Back / forward | Ctrl+Alt+← / → | Cmd+[ / Cmd+], Ctrl+Alt+← / → | Ctrl+K P / Ctrl+K Shift+P |
| Rename the symbol at the caret | Shift+F6, F2 | Shift+F6, F2 | Ctrl+K Shift+R |
| Extract variable | Ctrl+Alt+V | Cmd+Alt+V, Ctrl+Alt+V | Ctrl+K Shift+V |
| Extract method | Ctrl+Alt+M | Cmd+Alt+M, Ctrl+Alt+M | Ctrl+K Shift+M |
| Inline | Ctrl+Alt+N | Cmd+Alt+N, Ctrl+Alt+N | Ctrl+K Shift+I |
| Change signature | Ctrl+F6 | Cmd+F6, Ctrl+F6 | Ctrl+K Shift+S |
| Safe delete | Alt+Delete | Cmd+Delete | Ctrl+K Shift+D |

The refactorings below work in Go and in JavaScript, TypeScript, Python,
Ruby, Java, Kotlin, Swift, Rust, C, C++, C#, PHP, Lua, Dart, Scala and
Groovy. In Go they're type-checked. In the others they work from the
code's syntax, and finding calls and usages by name: the dialogs say so
("text matches"), and anything guessed (a parameter's type, say) is listed
before the change.

Back and forward move through the places you jumped from: declarations,
usages, Go to Line and Find in Project results. Usages always open in a
list, even a single one, so you choose where to go: the first usage after
the caret is selected, typing filters by text or file, and Enter opens the
selected usage.

Rename asks for the new name, then, in Go, renames every occurrence in the
module, or first lists the problems the rename would cause (**Rename
Anyway** or **Cancel**). In other languages it lists the whole-word matches
in files of the same language: **Space** unticks or ticks one, **Enter**
renames the ticked ones. Open files are changed in the editor (save them as
usual); other files are rewritten on disk. **Ctrl+Z** in any changed file
undoes the rename in all of them, and **Ctrl+Shift+Z** redoes it. Shift+F6
with no name at the caret renames the file instead.

Safe Delete deletes the declaration of the function, method, type,
field, interface method, variable, constant or parameter at the caret,
as Alt+Delete does in JetBrains IDEs (which is why Alt+Delete no longer deletes
the next word on Linux; Ctrl+Delete still does). When nothing uses it,
it asks once and deletes it with its comment; a type goes with its
methods, a parameter with its argument at every call, and imports that
nothing needs any more go too. When something uses it, View Usages lists
them, and Delete Anyway deletes it all the same. A local variable whose
value has calls keeps them (`n := load()` becomes `load()`), and in a
const group the next constant gets the value it was repeating. One
Ctrl+Z undoes it.

Change Signature opens a dialog for the function or method at the caret
(on its declaration or any call): its name, a table of parameters (name,
type, and for new ones the default value the calls pass) and its
results, with the signature it will have below. Up and Down move between
rows, Tab between cells, Alt+Up and Alt+Down move a parameter, Ctrl+N
(or Alt+Insert) adds one after the current row, Ctrl+D (or Alt+Delete)
removes it, and Enter applies the change: the declaration, the body's
uses of renamed parameters, and every call's arguments, in every
package. If it would not compile, the body still uses a removed
parameter, or an argument with calls would be dropped, a dialog lists
the problems; Back returns to the form. One Ctrl+Z undoes it in every
file.

Inline works on the name at the caret: a local variable or constant is
replaced by its value, a package constant too (in every package), and a
function or method call by the function's body. On a use it asks
whether to inline every use and remove the declaration, or only that
one; on the declaration it inlines every use. Arguments go straight into
the body when that keeps their meaning, else into variables first; the
body's names get a number when they would clash; package names are
qualified and imported where needed, and the declaration's imports that
nothing uses any more are removed. Functions with a `defer`, labels, more
than one `return`, named results or type parameters, and functions that
call themselves, are refused with the reason. If the result would not
compile, or a variable's value has calls that would now run more often
or later, a dialog says so first. One Ctrl+Z undoes it in every file.

Extract Variable takes the selected expression; without a selection it
lists the expressions around the caret, innermost first, and selects each
in the editor as you move through the list. When the same expression
occurs again further down the block, it asks whether to replace all of
them or only this one. Then it suggests a name (`upper` for
`strings.ToUpper(s)`, `path` for `r.URL.Path`, `err` for an error); Enter
declares `name := expression` before the statement and uses it. One
Ctrl+Z undoes it. An expression that isn't always evaluated there (a loop
condition, the right side of `&&` or `||`, an `else if` or `case`) is
refused.

Extract Method takes the selected statements or expression (the caret's
line without a selection) and shows the new function's signature; type its
name and press Enter. The selection becomes a call, the function is added
after the enclosing one, and one Ctrl+Z undoes it. Code with `return`,
`defer`, or a `break`, `continue` or `goto` that leaves the selection can't
be extracted. Most terminals send Ctrl+Alt+M as Alt+Enter, so use
**Ctrl+K Shift+M** unless yours supports the kitty keyboard protocol.

### Search

| Command | Linux / Windows | macOS | Fallbacks |
|---|---|---|---|
| Find in file | Ctrl+F | Cmd+F | Ctrl+F |
| Replace in file | Ctrl+R | Cmd+R | Ctrl+R |
| Find next / previous | F3 / Shift+F3 | Cmd+G / Cmd+Shift+G | F3 / Shift+F3, Enter / ↑ in the find bar |
| Find in project | Ctrl+Shift+F | Cmd+Shift+F | Ctrl+K F |
| Search files | Ctrl+Shift+N | Cmd+Shift+O | Ctrl+P |

Inside the find bar: `Enter`/`↓` next match, `Shift+Enter`/`↑` previous,
`Tab` switches between find and replace fields, `Enter` in the replace field
replaces the current match, `Alt+A` replaces all, `Alt+C` case sensitivity,
`Alt+W` whole words, `Alt+X` regular expressions, `Esc` closes. The toggles
can also be clicked.

### Panels and layout

| Command | Linux / Windows | macOS | Fallbacks |
|---|---|---|---|
| Command palette | Ctrl+Shift+A | Cmd+Shift+A | F1, Ctrl+K A |
| Toggle / focus project explorer | Alt+1 | Cmd+1 | Ctrl+K E |
| Reveal current file in explorer | Alt+F1 | Alt+F1 | Ctrl+K R |
| Toggle / focus terminal | Alt+F12 | Alt+F12 | Ctrl+`, Ctrl+K T |
| Split right / down | — | — | Ctrl+K \ / Ctrl+K - |
| Focus next pane | — | — | Ctrl+K O |
| Close pane | — | — | Ctrl+K X |
| Toggle word wrap | — | — | Ctrl+K W |
| Toggle line numbers | — | — | Ctrl+K L |
| Distraction-free (hide all panels) | — | — | Ctrl+K D |
| Keyboard shortcuts | — | — | Ctrl+K H |
| Context menu of the focused area | Shift+F10 | Shift+F10 | Ctrl+K C |
| Open settings | Ctrl+Alt+S | Cmd+, | palette |

### Project explorer (when focused)

| Key | Action |
|---|---|
| ↑ ↓ PgUp PgDn Home End | Move |
| Enter / Space | Open file, expand/collapse folder |
| → / ← | Expand / collapse (← on a file jumps to its folder) |
| N | New file in the selected folder |
| Shift+N | New folder |
| R or F2 | Rename |
| Delete or D | Delete (asks first) |
| Ctrl+Z (Cmd+Z on macOS) | Undo the last file operation |
| Ctrl+Shift+Z (Cmd+Shift+Z), Ctrl+K Z | Redo it |
| Shift+↑ ↓ PgUp PgDn Home End | Extend the selection |
| Insert | Mark / unmark the row and move down |
| Ctrl+A (Cmd+A on macOS) | Select all visible items |
| Esc | Clear a multi-selection (a second Esc goes to the editor) |
| Ctrl+X / Ctrl+C (Cmd on macOS) | Cut / copy the selected files and folders |
| Ctrl+V (Cmd on macOS) | Paste into the selected folder (or the selected file's folder) |
| Shift+R or F5 | Refresh |
| . | Show / hide hidden files |
| - | Collapse all |
| Esc | Back to the editor |

### Context menus (right click)

Right-click opens a JetBrains-style menu; Shift+F10 or Ctrl+K C opens the same
menu from the keyboard. Click an item, or hold the right button, drag onto an
item and release. In the menu: ↑ ↓ to move, Enter to run, the first letter of
an item to jump to it (runs it when only one item starts with that letter),
Esc to close.

* **Project explorer** (file, folder, or the empty area for the project root):
  New File…, New Folder…, Open, Open in Split Right / Down, Find in Folder…,
  Copy Path / Relative Path / Name, Reveal in Finder (Linux: Open Containing
  Folder; Windows: Show in Explorer), Rename…, Delete…, Collapse All,
  Show / Hide Hidden Files, Refresh. New files go into the folder clicked.
* **Editor tab**: Close, Close Other Tabs, Close Tabs to the Left / Right,
  Close All Tabs, Split Right / Down, Copy Path / Relative Path, Reveal in
  Explorer, Reveal in Finder, Rename File…, Reload from Disk.
* **Editor text**: Cut, Copy, Paste, Select All, Toggle Line Comment, Duplicate,
  Find in File…, Find in Project…, Go to Line…, Split Right / Down, the file
  path actions, Rename File…. Right-clicking outside the selection moves the
  caret there first, as in JetBrains IDEs; inside it the selection is kept.

### Undo file operations (explorer)

With the explorer focused, **Ctrl+Z** undoes the last file operation and
**Ctrl+Shift+Z** (or Ctrl+K Z) redoes it; in the editor these keys keep undoing
text. The palette commands *Undo File Operation* / *Redo File Operation* work
from anywhere. Up to 100 operations are remembered for the session:

* create file or folder (including sub-folders created by `a/b/new.go`),
* rename, move (cut/paste, drag), copy (copy/paste, Alt-drag, files dropped
  from Finder),
* delete: deleted items go to codevim's trash (in its state folder) and
  stay there for 7 days, so an undo brings them back with their content.
  If that folder is on another disk than the project, delete is permanent and
  the confirmation says so.

Open files follow: undoing a rename or move renames their tabs back, a
restored file's tab is no longer marked modified when its content matches,
and a file removed by undo keeps its tab, marked modified. Undo refuses rather
than overwrite: if something took the original name in the meantime it says
so and leaves the operation on the stack to retry.

### Multi-select (explorer)

Select several items with **Shift+click** (range), **Ctrl/Alt/Cmd+click**
(add or remove one; whichever modifier your terminal reports), **Shift+arrows**,
**Insert** or **Ctrl+A**. The selection then acts as a group:

* **Delete** asks once ("Delete 3 items (a.go, b.go, sub/)?").
* **Cut / Copy / Paste**, **drag and drop** (press on any selected row and
  drag; Alt to copy) and **dropping on an editor pane** take all of it.
* **Enter** opens every selected file.
* **Right-click** inside the selection shows a menu for all of it: Open Files,
  Cut, Copy, Copy Paths, Copy Relative Paths, Delete N Items…. Right-clicking
  outside it selects just that row.
* A folder covers anything selected inside it; Rename needs a single item.
* A plain click or arrow key goes back to a single selection.

### Cut, copy and paste files (explorer)

With the explorer focused, Ctrl+C / Ctrl+X / Ctrl+V (also Ctrl+Insert,
Shift+Delete, Shift+Insert; Cmd+C/X/V where the terminal forwards Cmd) work on
files instead of text, as in JetBrains IDEs. The same items are in the explorer's
right-click menu.

* **Copy** then **Paste** duplicates into the target folder; the copy stays on
  the clipboard for further pastes. A name that is taken becomes `a copy.go`.
* **Cut** then **Paste** moves (open files follow, unsaved edits included) and
  empties the clipboard. The cut item is shown dimmed until then; a refused
  move (into itself, onto an existing name) keeps it cut.
* The item's path also goes on the text clipboard, so pasting in an editor
  gives the path, and the terminal's own paste (Cmd+V) in the explorer acts
  like Ctrl+V.
* With nothing cut or copied, Ctrl+V in the explorer takes file paths from the
  text clipboard (for example copied in Finder with Option+Cmd+C) and offers to
  copy those files in.

### Drag and drop (explorer)

* **Move**: drag a file or folder onto a folder (or below the last row for
  the project root) and release; codevim asks before moving. Open files follow
  the move, unsaved changes included. Esc while dragging cancels.
* **Copy**: hold Alt (or Ctrl) while releasing. Copying into the same folder
  names the copy like Finder: `a copy.go`, `a copy 2.go`.
* **Open in a pane**: drop a file onto an editor pane to open it there.
* **From Finder / your file manager**: click the target folder in the
  explorer, then drag files onto the terminal window. Terminals deliver a drop
  as pasted paths, so codevim recognizes them while the explorer has focus and
  offers to copy them into that folder. Elsewhere the paths are pasted as text.
* Plain clicks still open files and expand folders; a click acts on release so
  that rows can be dragged.

Option-drag is taken by some macOS terminals (Terminal.app moves the cursor,
iTerm2 makes a rectangular selection); use the context menu's Copy Path and
New File there, or enable mouse reporting for Option in the terminal settings.

### Integrated terminal (when focused)

All keys go to the shell, including `Ctrl+K` and `Esc`. Only single-key
bindings of these commands are intercepted: toggle terminal (`Alt+F12`,
`Ctrl+``), toggle explorer (`Alt+1`) and the command palette (`F1`). Click the
editor to move focus back without closing the terminal.

## Customizing

Create `keybindings.toml` in the config directory (`Open Keybindings` in the
palette creates it with comments). Each entry replaces *all* default keys for
that command:

```toml
# command id = list of key sequences
"edit.redo"          = ["ctrl+shift+z", "ctrl+y"]
"edit.deleteLine"    = ["ctrl+shift+k"]
"view.commandPalette" = ["f1", "ctrl+shift+p"]
"nav.gotoLine"       = []          # unbind

[explorer]           # bindings that only apply while the explorer has focus
"explorer.newFile"   = ["n", "alt+insert"]
```

Syntax: modifiers `ctrl`, `alt` (Option), `shift`, `cmd` (also `super`,
`meta`), joined with `+`; keys are letters, digits, punctuation, `space`,
`enter`, `tab`, `esc`, `backspace`, `delete`, `insert`, `home`, `end`, `pgup`,
`pgdn`, `up`, `down`, `left`, `right`, `f1`–`f24`. A sequence is several
chords separated by spaces (`"ctrl+k f"`).

When a key you bind was a default for another command, it is moved to your
command (no conflict). Two of your own bindings using the same keys, or a key
that is both a complete binding and the start of a sequence, are reported as
conflicts at startup and marked in the shortcuts dialog; the first binding
loaded wins.
