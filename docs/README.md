# CodeVim for developers

CodeVim is a Go program with no cgo and no runtime dependencies. This page is
the way in: how to build and test it, how the code is laid out, and how the
README's pictures are made.

## Build

With Go 1.25 or newer:

```bash
make build     # ./codevim
make install   # into $(go env GOPATH)/bin
make dist      # release archives for Linux, macOS, Windows and FreeBSD in dist/
```

`.goreleaser.yaml` builds the same archives with GoReleaser.

## Test

```bash
make check     # go vet, go test -race, gofmt
make test      # go test ./...
make bench     # benchmarks
```

The code is organized as a pure editing engine plus a thin terminal UI:

| Package | Purpose |
|---|---|
| `internal/buffer` | line-based text storage, grapheme/width/word helpers |
| `internal/editor` | documents, undo history, views/cursors, editing commands, search, file I/O |
| `internal/syntax` | language detection, Chroma tokenization, incremental highlighting |
| `internal/keymap` | key chords/sequences, terminal event decoding, default bindings |
| `internal/app` | event loop, layout, rendering, dialogs, command registry |
| `internal/workspace` | project tree, `.gitignore`, git status |
| `internal/search` | fuzzy matcher, project file listing and text search |
| `internal/config`, `theme`, `session`, `clipboard`, `termpanel` | settings, themes, state, clipboard backends, PTY terminal |

The editor engine knows nothing about terminals; UI tests drive the real
application on a simulated screen, and end-to-end tests run the binary in a
pseudo-terminal. Design notes and trade-offs are in
[design.md](design.md).

## Performance

Measured on an Apple M1 Pro (see [design.md](design.md#acceptance-criteria)
for the full table and how each number is produced):

| | |
|---|---|
| `codevim --version` | 8.7 ms |
| Open a 10k-line file and draw the first frame | 6.7 ms |
| Typing in a 100k-line file (edit only / key → frame) | 0.4 µs / 1.0 ms |
| Full redraw, 200×60, highlighted | 1.1 ms |
| Re-highlight after an edit in a 10k-line Go file | 0.56 ms (full lex: 221 ms) |
| Find in project, 5,000 files / 55 MB, built-in searcher | 0.25 s |
| Memory for a 10 MB file | +23 MB RSS |
| CPU while idle | 0 |

## The README's pictures

`docs/images/hero.png` and `docs/images/demo.gif` are frames of the real
application. `TestReadmeMedia` in `internal/app/media_test.go` builds a small
project (a Go service, a TypeScript client and a Python script) in a temporary
git repository, drives CodeVim with a script on a simulated screen (the
terminal panel runs a real `zsh`, `git` and `go test`), and writes each frame
as HTML. `docs/media/render.sh` turns those into images
with headless Chrome and into the GIF with ffmpeg:

```bash
docs/media/render.sh          # both
docs/media/render.sh hero     # only the screenshot
```

It needs Go, git, zsh, Google Chrome or Chromium, ffmpeg and ImageMagick.
Change the script in `recordDemo` / `recordHero` to change what they show.

`CODEVIM_UI_GALLERY=<dir> go test ./internal/app -run TestUIGallery` renders
every major screen in every theme into one page, for reviewing visual changes.

To profile CodeVim, set `CODEVIM_CPUPROFILE=<file>` (CPU while it runs) or
`CODEVIM_MEMPROFILE=<file>` (the heap when it exits) and read the file with
`go tool pprof`.

## More

* [design.md](design.md): architecture, trade-offs and the acceptance criteria
* [keybindings.md](keybindings.md): every command and key, terminal notes
* [configuration.md](configuration.md): settings, key bindings and themes
