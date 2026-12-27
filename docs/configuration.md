# Configuration

Files live in `~/.config/codevim/` (`$XDG_CONFIG_HOME/codevim`;
`%AppData%\codevim` on Windows; override with `CODEVIM_CONFIG_DIR`). All of them
are optional. Run **Open Settings** (`Ctrl+Alt+S`) or **Open Keybindings** from
the command palette to create a commented template, then **Reload Settings**.

## `config.toml`

An excerpt; the template lists every option:

```toml
[editor]
tab_width = 4
insert_spaces = true
detect_indentation = true
word_wrap = false
trim_trailing_whitespace = false
suggestions = true        # code suggestions while typing; Ctrl+Space always shows them
parameter_hints = true    # a function's parameters after typing "("; Ctrl+K I always shows them

[appearance]
theme = "midnight"        # midnight, daylight, contrast, or themes/<name>.toml

[search]
use_ripgrep = true
exclude = [".git", "node_modules", "vendor", "dist", "target"]

[terminal]
shell = ""                # empty: $SHELL
```

## `keybindings.toml`

Each entry replaces all default keys of a command, and a
key you assign is taken away from any default command that used it (here
Ctrl+Y becomes Redo instead of Delete Line on Linux):

```toml
"edit.redo" = ["ctrl+shift+z", "ctrl+y"]
"nav.gotoLine" = []                  # unbind
"edit.duplicate" = ["ctrl+d", "ctrl+shift+d"]

[explorer]                           # keys while the explorer has focus
"explorer.newFile" = ["n", "a"]
```

## Themes

A theme file extends a built-in one and changes only what it lists. `themes/mine.toml`:

```toml
name = "mine"
extends = "midnight"                 # start from a built-in theme
[colors]
"editor" = "fg=#d8dee9 bg=#1e222a"
"syntax.keyword" = "fg=#c678dd bold"
"syntax.string" = "fg=#98c379"
"editor.selection" = "bg=#3e4451"
```

Colors are `#rrggbb`, color names, or `colorN` (0–255). Unknown settings and
conflicting key bindings are reported in the status bar, never fatal.

### Theme roles

Roles the interface itself uses, besides `editor.*`, `syntax.*`, `tabs.*`,
`sidebar.*`, `statusbar.*` and `dialog.*`:

| Role | Used for |
| --- | --- |
| `accent` | the one accent colour: the bar on the active tab, the explorer cursor and the selected row of a list or menu; key hints on the start screen |
| `scrollbar` | the scroll thumb on the sidebar edge and on list borders |
| `sidebar.guide` | indent guides in the explorer |
| `sidebar.dropTarget` | the folder a drag would drop into |
| `dialog.shadow` | the shadow under dialogs and menus (leave it out for none) |
| `dialog.button`, `dialog.buttonFocus`, `dialog.buttonDanger` | dialog buttons: idle, focused, and focused on a destructive choice |
| `terminal`, `terminal.ansi0` … `terminal.ansi15` | the terminal panel's own colours and its 16 ANSI colours (black, red, green, yellow, blue, magenta, cyan, white, then the bright eight). Leave the ANSI roles out, as `contrast` does, to use your terminal's palette |

## Where CodeVim keeps its state

Sessions and recent files are stored in `~/.local/state/codevim`
(`$XDG_STATE_HOME`; `CODEVIM_STATE_DIR` overrides).

On Windows that is `%LocalAppData%\codevim`. Deleted files wait in its
`trash` folder for 7 days so that **Undo** in the explorer can bring them back.

If CodeVim ever crashes, it first gives your terminal back (cursor and mouse
included), then writes the report to `crash.log` in this folder. Please attach it
when you report the crash.

Unsaved files are kept as copies when CodeVim crashes, is killed or its terminal
is closed. They go to `recovered` in this folder, under the time and the full
path of the original (`recovered/<time>/home/me/shop/cart.go`), and never into
your project, where a tool could mistake a copy for one of your files. CodeVim
prints where they are and offers to open them the next time it starts. It does
not delete them: remove them when you no longer need them. Only if this folder
can't be written is a copy put next to the original, as `<file>.codevim-recovered`.


See [keybindings.md](keybindings.md) for every command id and default key.
