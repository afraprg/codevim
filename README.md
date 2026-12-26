<p align="center">
  <img src="docs/images/icon.svg" width="120" alt="CodeVim icon: a code window with syntax-coloured lines and a caret">
</p>

<h1 align="center">CodeVim</h1>

<p align="center">
  <b>A code editor for the terminal that works like the IDE you already know.</b><br>
  JetBrains shortcuts, code suggestions, refactorings, a project explorer, multiple carets,<br>
  project search and a terminal panel, in one small binary. No modes to learn: you type, and it types.
</p>

<p align="center">
  macOS, Linux, Windows and FreeBSD &nbsp;·&nbsp; Intel and ARM &nbsp;·&nbsp; no dependencies
  &nbsp;·&nbsp; <a href="https://github.com/afraprg/codevim/releases">Release notes</a>
</p>

![CodeVim with the project explorer on the left showing Go, TypeScript and Python folders, main.go and orders.ts side by side, a suggestion popup listing the methods and fields of an http.Request with their types, and the terminal panel below with go test output](docs/images/hero.png)

<p align="center"><i>A Go service with a TypeScript client in CodeVim: suggestions for <code>r.Co</code> come from the Go type checker, with signatures and types. The explorer marks changed (M) and new (U) files, and <code>go test</code> runs in the terminal panel.</i></p>

### See it in a minute

<p align="center">
  <img src="docs/images/demo.gif" width="760" alt="Recording: searching for main.go, renaming mux to router with three carets, picking log.Println from the suggestion popup, extracting 50 into a variable in Go, adding a limit parameter to a TypeScript function with Change Signature so its call in another file is updated, extracting two lines of Python into a function that returns both values, then running git status and go test in the terminal panel">
</p>

<p align="center"><i>Find a file, rename a variable with three carets, pick a suggestion, then refactor in three languages: Extract Variable in Go, Change Signature in TypeScript (the call in another file is updated too) and Extract Method in Python. Last, the terminal shows what changed and that the tests pass. Recorded from the real app; the keys pressed are shown at the bottom.</i></p>

## Why CodeVim

**⌨️ The shortcuts are already in your fingers.** Ctrl+Shift+N finds a file, Alt+J adds
the next occurrence to the selection, Ctrl+D duplicates a line, Ctrl+/ comments it out.
CodeVim uses the JetBrains keys of IntelliJ IDEA, GoLand, PyCharm and WebStorm (and the
Cmd versions on macOS), so there is nothing to relearn and nothing to switch off.

**💡 Suggestions as you type.** A popup lists what fits at the caret, best first: in Go,
the fields and methods of the value before the dot and the names in scope, with their
signatures, straight from the Go type checker; in every language, keywords and the
names used in your files. Enter inserts, Tab replaces, and a function arrives with its
parentheses. Inside a call's parentheses, a hint shows the function's parameters
(`format string, v ...any` after `log.Fatalf(`) with the one you're typing in bold.

**🧭 Go to declaration, find usages.** Ctrl+B (or Ctrl+Click) jumps to where a name is
declared, in your code, a dependency or the standard library; on the declaration itself it
lists where the name is used, and you pick one. Alt+F7 lists every usage across the project, and
Ctrl+Alt+← takes you back. In Go this is exact, from the type checker; in other languages
it is a smart text search.

**✏️ Refactor safely.** Shift+F6 renames the name at the caret everywhere it's used. In Go,
CodeVim checks the result before changing anything and warns you if the rename would
break the build or make a reference point at something else. In other languages you
review the matches and untick the ones to leave alone. One Ctrl+Z undoes the whole
rename, in every file. **Extract Method** (Ctrl+K Shift+M) turns the selected code
into a function: its parameters, results and the call are worked out for you, and it
becomes a method when the code uses the receiver. **Extract Variable** (Ctrl+Alt+V) puts an
expression in a well-named variable, and can replace every copy of it. **Inline** (Ctrl+Alt+N)
does the opposite: a variable, constant, function or method is replaced by its value or body
where it is used, even across files. **Change Signature** (Ctrl+F6) renames a function and
adds, removes, reorders or retypes its parameters, updating every call. **Safe Delete**
(Alt+Delete) deletes a declaration only once nothing uses it, and shows you the usages if
something does. All of these work in Go, JavaScript, TypeScript, Python, Ruby, Java, Kotlin,
Swift, Rust, C, C++, C#, PHP, Lua, Dart, Scala and Groovy. Go code is type-checked; the
others are read from their own syntax, with no language server to install, and you're told
what to look over when a guess was involved (a type it had to infer, a match by name).

**⚡ Starts like a command, works like an IDE.** It opens a 10,000-line file and draws it
in under 7 ms, stays instant in files with 100,000 lines, and uses no CPU while you
think. Run it over SSH, inside tmux, or next to your shell.

**🗂️ A project explorer that does real file work.** Create, rename, move and delete
files; drag them between folders; cut, copy and paste them; select several at once.
Changed and new files are marked from git. Made a mistake? **Ctrl+Z** undoes it, even a
delete.

**🔍 Find anything.** A fuzzy file finder that learns which files you open, find and
replace with regular expressions, search across the whole project (with ripgrep when
it's installed), and a command palette for every action.

**🖥️ A terminal next to your code.** Run tests, git or your dev server in a panel under
the editor, with your own shell and colours. One key moves between them.

**🛟 Hard to lose work.** Saves are atomic and keep file permissions. CodeVim asks before
closing unsaved files, notices files changed, added or deleted by other programs, and
keeps a recovery copy of unsaved changes if it's killed. Your terminal is always restored.

**🎨 At home in any terminal.** Dark, light and high-contrast themes, or your own. True
colour, 256 and 16 colours. Copy and paste work over SSH too.

## Made for days like this

- Fix a config file on a server over SSH without remembering a single Vim command.
- Rename a variable in three places at once with Alt+J, the way you do in a JetBrains IDE.
- Type `r.` and pick `Context()` from the list instead of opening the docs.
- Add a parameter to a TypeScript function and have every call updated, or pull five
  lines of Python out into a function, with the keys you'd use in a JetBrains IDE.
- Keep `go test` in the terminal panel while you edit the file it covers.
- Tidy a project: select five files, drag them into a new folder, and undo it if you
  change your mind.

## Install

**With Homebrew**, on macOS or Linux:

```bash
brew install afraprg/tap/codevim
```

**On Debian or Ubuntu**, download the `.deb` for your processor (`amd64` or `arm64`) from the
[releases page](https://github.com/afraprg/codevim/releases/latest) and install it:

```bash
sudo apt install ./codevim_*_amd64.deb
```

**On Arch Linux**, download the `.pkg.tar.zst` for your processor (`x86_64` or `aarch64`) from
the same page and install it:

```bash
sudo pacman -U codevim-*-x86_64.pkg.tar.zst
```

**On Windows**, with [Scoop](https://scoop.sh):

```powershell
scoop bucket add afraprg https://github.com/afraprg/scoop-bucket
```

```powershell
scoop install codevim
```

**Or download an archive.** Pick the archive for your system on the
[releases page](https://github.com/afraprg/codevim/releases/latest), unpack it and put
`codevim` on your `PATH`. On a Mac with Apple Silicon:

```bash
tar -xzf codevim_*_darwin_arm64.tar.gz
```

```bash
sudo mv codevim_*_darwin_arm64/codevim /usr/local/bin/
```

The binary isn't notarized, so macOS may refuse to open a downloaded copy the first time.
Clear the download flag once:

```bash
xattr -d com.apple.quarantine /usr/local/bin/codevim
```

**Or build it** with Go 1.25 or newer:

```bash
git clone https://github.com/afraprg/codevim && cd codevim && make install
```

## Getting started

```bash
codevim                  # the current directory, where you left off
codevim ~/src/project    # a project
codevim main.go:42       # a file, at line 42
codevim -n               # start fresh, without restoring the last session
```

These shortcuts get you most of the way. Everything else is in the command palette, and
**Ctrl+K H** lists every key.

| To | Linux and Windows | macOS |
|---|---|---|
| Run any command | F1, Ctrl+Shift+A | F1, Cmd+Shift+A |
| Show code suggestions | Ctrl+Space | Ctrl+Space, Ctrl+K Space |
| Show a call's parameters | Alt+P, Ctrl+K I | Cmd+P, Ctrl+K I |
| Open a file by name / a recent file | Ctrl+Shift+N, Ctrl+P / Ctrl+E | Cmd+Shift+O, Ctrl+P / Cmd+E |
| Find / replace / find in project | Ctrl+F / Ctrl+R / Ctrl+Shift+F | Cmd+F / Cmd+R / Cmd+Shift+F |
| Go to declaration / find usages | Ctrl+B, Ctrl+Click / Alt+F7 | Cmd+B, Ctrl+B / Alt+F7 |
| Rename a symbol | Shift+F6, F2 | Shift+F6, F2 |
| Extract variable / method | Ctrl+Alt+V / Ctrl+K Shift+M | Cmd+Alt+V / Ctrl+K Shift+M |
| Inline | Ctrl+Alt+N | Cmd+Alt+N |
| Change signature | Ctrl+F6 | Cmd+F6 |
| Safe delete | Alt+Delete | Cmd+Delete |
| Back / forward | Ctrl+Alt+← / → | Cmd+[ / Cmd+], Ctrl+Alt+← / → |
| Go to line | Ctrl+G | Cmd+L |
| Save / save all | Ctrl+S / Ctrl+K S | Cmd+S / Ctrl+K S |
| Duplicate / delete / comment a line | Ctrl+D / Ctrl+Y / Ctrl+/ | Cmd+D / Cmd+Backspace / Cmd+/ |
| Move a line up / down | Alt+Shift+↑ / ↓ | Alt+Shift+↑ / ↓ |
| Select the next occurrence / all of them | Alt+J / Ctrl+Alt+Shift+J | Ctrl+G / Ctrl+Cmd+G |
| Add a caret above / below | Ctrl+K [ / Ctrl+K ] | Ctrl+K [ / Ctrl+K ] |
| Show the explorer / the terminal | Alt+1 / Alt+F12, Ctrl+` | Cmd+1 / Alt+F12, Ctrl+` |
| Split right / down, next pane | Ctrl+K \ / Ctrl+K -, Ctrl+K O | same |
| Open the context menu | right-click, Shift+F10 | right-click, Shift+F10 |

Every Cmd shortcut also works with Ctrl, because most Mac terminals keep Cmd for
themselves.

**A Ctrl+Shift shortcut does the wrong thing?** Some terminals (macOS Terminal, GNOME
Terminal, tmux without `extended-keys`) send Ctrl+Shift+F as Ctrl+F. CodeVim notices,
says so in the status bar, and its hints show a key that works instead, usually a
**Ctrl+K** sequence: press Ctrl+K, then the letter. In iTerm2, turn on **Report keys
using CSI u**; kitty, WezTerm, Ghostty, Alacritty and Windows Terminal work as they are.
`codevim --keys` shows what your terminal sends. More in
[docs/keybindings.md](docs/keybindings.md).

## The explorer

Press **Alt+1** (Cmd+1 on macOS) to move between the explorer and the editor.

- **Files:** N makes a new file (type `a/b/new.go` to make the folders too),
  Shift+N a folder, R renames, Delete deletes. Right-click for everything else: open in
  a split, copy the path, reveal in Finder or your file manager, find in this folder.
- **Several at once:** Shift+click or Shift+↑↓ selects a range, Ctrl+click picks
  single items, Ctrl+A selects everything.
- **Move and copy:** drag files onto a folder to move them, or hold Alt to copy. Or use
  Ctrl+X, Ctrl+C and Ctrl+V. Drop files from Finder onto CodeVim to copy them into the
  selected folder.
- **Undo:** Ctrl+Z undoes the last file operation and Ctrl+Shift+Z redoes it. Deleted
  files wait in CodeVim's trash for 7 days, so a delete can be undone too.
- **Git:** changed files are marked M, new files U, and the branch is in the status
  bar.

## Make it yours

Settings, key bindings and themes are plain TOML files in `~/.config/codevim/`, all
optional. **Open Settings** in the command palette (or Ctrl+Alt+S) creates a commented
template:

```toml
[editor]
tab_width = 4
word_wrap = false
suggestions = true        # the popup while you type; Ctrl+Space always works
parameter_hints = true    # a function's parameters after "("; Ctrl+K I always works

[appearance]
theme = "daylight"        # midnight, daylight, contrast, or your own
```

Any key can be changed in `keybindings.toml`, and a theme can extend a built-in one and
change only a few colours. See [docs/configuration.md](docs/configuration.md).

## Questions

**Is it a Vim?** No. There are no modes: you type and the text goes in, you select with
Shift and the mouse. The name is about where it lives: in your terminal, next to `vim`.

**Does it have autocomplete?** Yes. Suggestions pop up as you type, and Ctrl+Space
shows them anywhere. For Go they come from the Go type checker, so you see a value's
real fields and methods with their types; this needs Go installed. Other languages get
their keywords and the names used in your files and project.

**Can it go to a definition and find usages?** Yes: Ctrl+B and Alt+F7. In Go they use the
type checker, so `Close` on a file finds that method and not every `Close`. Other languages
get a text search for declarations and whole-word uses in files of the same language.

**Can it refactor?** It renames (Shift+F6 on any name), extracts a variable
(Ctrl+Alt+V) or a method (Ctrl+K Shift+M), inlines (Ctrl+Alt+N), changes signatures
(Ctrl+F6) and deletes safely (Alt+Delete), in Go and 16 other languages. In Go they're
checked by the Go type checker, as in a JetBrains IDE. In the others CodeVim reads the code's
syntax: blocks, statements, parameters and calls. It's careful rather than clever: it
refuses what it can't do safely and lists what to look over. Uses are found by name, so a
method called `load` on an unrelated object is listed with the rest.

**And a debugger?** No. CodeVim is a fast editor, not a language server client: no LSP,
debugger, git commands, plugins or Vim modes, by design.

**Does it work over SSH and in tmux?** Yes. Copy and paste go through your local
clipboard (OSC 52) when the server has no clipboard tool. In tmux, set
`extended-keys on` to get the Ctrl+Shift shortcuts.

**Does it work on Windows?** Yes, in Windows Terminal. Everything works except the
terminal panel, which needs a Unix pseudo-terminal.

**Which languages are highlighted?** Go, Python, JavaScript and TypeScript, Rust, Java,
C and C++, C#, Ruby, PHP, HTML, CSS, JSON, YAML, TOML, Markdown, SQL, shell scripts,
Dockerfiles, Makefiles and about 250 more. CodeVim picks the language from the file
name, the extension or the `#!` line.

**Can it open big files?** Yes. Editing stays instant in files with 100,000 lines, and a
10 MB file needs about 23 MB of memory. Above 4 MB, highlighting is turned off (you
can raise the limit).

## Privacy

CodeVim never connects to the internet. There's no account, telemetry or update check.
The only programs it starts are `git` (for the explorer's markers), `rg` (if you have
it, for project search), `go` (to locate a Go file's imports for suggestions), your
clipboard tool (`pbcopy`, `wl-copy`, `xclip`…) and, in the terminal panel, your shell.

## Uninstall

Delete the `codevim` binary. To also remove your settings, sessions and the trash of
deleted files, delete `~/.config/codevim` and `~/.local/state/codevim` (on Windows,
`%AppData%\codevim` and `%LocalAppData%\codevim`).

## Known limitations

- The terminal panel is not available on Windows.
- Suggestions, declarations, usages and renames know types only in Go. Elsewhere they come
  from the text of your files, so they can offer a name that doesn't fit at the caret, or
  a usage of another thing with the same name (renames show the matches to review first).
- A Go rename changes the code, not comments or strings that mention the name. A method
  that implements an interface is renamed alone; the check then reports the interface
  that no longer matches.
- Files are read as UTF-8, with or without a BOM. Other encodings and binary files are
  refused rather than corrupted.
- In big files, an edit that changes how *earlier* lines are highlighted (typing `*/` to
  close a comment opened above) is corrected after a 600 ms pause.
- Cmd shortcuts on macOS only arrive in terminals that pass Cmd through (kitty or
  WezTerm set up for it). The Ctrl versions always work.

## For developers

CodeVim is written in Go, with no cgo and no runtime dependencies. To build it, run the
tests, re-record the pictures above or read how it works, start with
[docs/README.md](docs/README.md).

## License

CodeVim is released under the [MIT License](LICENSE).
