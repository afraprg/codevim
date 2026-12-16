package syntax

import (
	"context"
	"sync"
	"time"
)

// Debounce is the delay between the last edit and the background re-lex.
const Debounce = 40 * time.Millisecond

// DebounceFor is Debounce after an edit to a document of size bytes. Above
// FullLexBytes the pass is incremental, but in a large file it can still
// take tens of milliseconds per edit, so it waits longer, up to 300 ms: the
// edited lines are coloured at once by Edit meanwhile.
func DebounceFor(size int) time.Duration {
	if size <= FullLexBytes {
		return Debounce
	}
	d := Debounce + time.Duration(size)*time.Millisecond/(10<<10)
	return min(d, 300*time.Millisecond)
}

// IdleDelay is the pause after which an incrementally highlighted document
// is re-lexed completely, correcting the rare cases the incremental pass
// cannot see (e.g. typing "*/" that closes a comment opened lines above).
const IdleDelay = 600 * time.Millisecond

// IdleDelayFor is IdleDelay for a document of size bytes: a complete lex of
// a large document costs about a second of CPU per megabyte, so it waits
// longer, up to 15 s, for the user to stop typing.
func IdleDelayFor(size int) time.Duration {
	d := IdleDelay + time.Duration(size)*time.Second/(256<<10)
	return min(d, 15*time.Second)
}

// FullLexBytes is the size up to which documents are always re-lexed
// completely (a few tens of milliseconds with the slowest lexers).
const FullLexBytes = 8 << 10

// MaxBytes is the default size above which highlighting is disabled.
const MaxBytes = 4 << 20

// Highlighter caches the spans of one document. It is owned by the UI
// goroutine; background results are applied through Apply.
type Highlighter struct {
	Lang     *Language
	MaxBytes int

	lines   [][]Span
	version uint64 // document version the cache was computed for

	// Lines edited since the cache was last computed (current coordinates);
	// dirtyFrom < 0 means none. Only meaningful while lines != nil.
	dirtyFrom, dirtyTo int
	exact              bool // the cache came from a complete lex
	cancel             context.CancelFunc
	mu                 sync.Mutex
}

// New creates a highlighter for a language.
func New(lang *Language) *Highlighter {
	return &Highlighter{Lang: lang, MaxBytes: MaxBytes, dirtyFrom: -1}
}

// Enabled reports whether highlighting applies to a document of size bytes.
func (h *Highlighter) Enabled(size int) bool {
	return h != nil && h.Lang != nil && h.Lang.Lexer != nil && size <= h.MaxBytes
}

// Spans returns the cached spans of a line (may be nil).
func (h *Highlighter) Spans(line int) []Span {
	if h == nil || line < 0 || line >= len(h.lines) {
		return nil
	}
	return h.lines[line]
}

// KindAt returns the kind at a byte of a line.
func (h *Highlighter) KindAt(line, col int) Kind {
	for _, s := range h.Spans(line) {
		if int32(col) >= s.Start && int32(col) < s.End {
			return s.Kind
		}
	}
	return None
}

// Edit updates the cache for a change spanning [startLine, startLine+removed]
// replaced by [startLine, startLine+added]. lineText returns current lines.
// Unaffected lines keep their spans; edited lines are re-lexed on the spot.
func (h *Highlighter) Edit(startLine, removed, added int, lineText func(int) string) {
	if h == nil || h.lines == nil {
		return
	}
	if startLine >= len(h.lines) {
		return
	}
	// Remember whether the edited line was entirely inside a multi-line
	// construct (block comment, raw string), so we keep that color until the
	// background pass confirms the real state.
	var whole Kind = None
	if prev := h.lines[startLine]; len(prev) == 1 && prev[0].Start == 0 && (prev[0].Kind == Comment || prev[0].Kind == String) {
		whole = prev[0].Kind
	}
	end := startLine + removed + 1
	if end > len(h.lines) {
		end = len(h.lines)
	}
	repl := make([][]Span, added+1)
	for i := range repl {
		repl[i] = h.quickLex(lineText(startLine+i), whole)
	}
	newEnd := startLine + added
	if h.dirtyFrom < 0 {
		h.dirtyFrom, h.dirtyTo = startLine, newEnd
	} else {
		if h.dirtyTo >= startLine+removed {
			h.dirtyTo += added - removed
		}
		h.dirtyFrom = min(h.dirtyFrom, startLine)
		h.dirtyTo = max(h.dirtyTo, newEnd)
	}
	tail := h.lines[end:]
	nl := make([][]Span, 0, startLine+len(repl)+len(tail))
	nl = append(nl, h.lines[:startLine]...)
	nl = append(nl, repl...)
	nl = append(nl, tail...)
	h.lines = nl
}

func (h *Highlighter) quickLex(line string, whole Kind) []Span {
	if line == "" {
		return nil
	}
	if whole != None {
		return []Span{{Start: 0, End: int32(len(line)), Kind: whole}}
	}
	if len(line) > 2000 {
		return nil
	}
	spans, err := Tokenize(nil, h.Lang.Lexer, line)
	if err != nil || len(spans) == 0 {
		return nil
	}
	return spans[0]
}

// Version returns the document version of the cached spans.
func (h *Highlighter) Version() uint64 { return h.version }

// Apply installs a background result computed for version.
// The caller guarantees the document did not change since Start, so the
// dirty range is consumed. full tells whether the result came from a
// complete lex.
func (h *Highlighter) Apply(lines [][]Span, version uint64, full bool) {
	h.lines = lines
	h.version = version
	h.dirtyFrom = -1
	h.exact = full
}

// Exact reports whether the cache came from a complete lex and no edit
// happened since.
func (h *Highlighter) Exact() bool { return h != nil && h.exact && h.dirtyFrom < 0 }

// HasCache reports whether spans exist for incremental updates.
func (h *Highlighter) HasCache() bool { return h != nil && h.lines != nil }

// Clear drops all spans (e.g. when highlighting is disabled).
func (h *Highlighter) Clear() {
	h.lines = nil
	h.dirtyFrom = -1
	h.exact = false
}

// jobs bounds the number of concurrent background tokenizations.
var jobs = make(chan struct{}, 2)

// Start tokenizes snapshot in the background: completely when full is set
// or nothing is cached, otherwise only the lines edited since the last
// result. done is called from another goroutine with the result and must
// hand it to the UI goroutine, which then calls Apply. Starting a new job
// cancels the previous one. Callers debounce.
func (h *Highlighter) Start(snapshot string, version uint64, full bool, done func(lines [][]Span, version uint64, full bool)) {
	if h == nil || h.Lang == nil || h.Lang.Lexer == nil {
		return
	}
	h.mu.Lock()
	if h.cancel != nil {
		h.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	h.mu.Unlock()
	lexer := h.Lang.Lexer
	// Incremental when the cache describes every line and only a range
	// changed; a full pass otherwise.
	old, from, to := h.lines, h.dirtyFrom, h.dirtyTo
	incremental := !full && old != nil && from >= 0
	go func() {
		select {
		case jobs <- struct{}{}:
		case <-ctx.Done():
			return
		}
		defer func() { <-jobs }()
		var lines [][]Span
		var err error
		if incremental {
			lines, err = Retokenize(ctx, lexer, snapshot, old, from, to)
		} else {
			lines, err = Tokenize(ctx, lexer, snapshot)
		}
		if err != nil || ctx.Err() != nil {
			return
		}
		done(lines, version, !incremental)
	}()
}

// Stop cancels pending work.
func (h *Highlighter) Stop() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cancel != nil {
		h.cancel()
	}
}
