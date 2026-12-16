package search

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"codevim/internal/workspace"
)

// MaxFiles caps the number of files listed in a project.
const MaxFiles = 300000

// MaxSearchFileSize skips larger files in the native search.
const MaxSearchFileSize = 8 << 20

// ListFiles walks root and returns project files relative to root, skipping
// ignored paths, excluded directory names and the .git directory.
func ListFiles(ctx context.Context, root string, ign *workspace.Ignorer, exclude []string) ([]string, error) {
	ex := map[string]bool{}
	for _, e := range exclude {
		ex[e] = true
	}
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p == root {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if name == ".git" || ex[name] || ign.Ignored(p, true) {
				return fs.SkipDir
			}
			return nil
		}
		if ex[name] || name == ".DS_Store" || ign.Ignored(p, false) {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		out = append(out, filepath.ToSlash(rel))
		if len(out) >= MaxFiles {
			return errors.New("too many files")
		}
		return nil
	})
	if err != nil && len(out) >= MaxFiles {
		return out, nil
	}
	return out, err
}

// Query is a project search request.
type Query struct {
	Pattern          string
	CaseSensitive    bool
	WholeWord        bool
	Regex            bool
	Exclude          []string
	MaxResults       int
	RespectGitignore bool
}

// Hit is one matching line.
type Hit struct {
	Path       string // absolute
	Rel        string // relative to the project root
	Line       int    // 0-based
	Col        int    // byte offset of the match in the line
	Text       string // the line (truncated)
	MatchStart int    // match range in Text
	MatchEnd   int
}

// Compile builds the Go regexp for a query.
func (q Query) Compile() (*regexp.Regexp, error) {
	pat := q.Pattern
	if !q.Regex {
		pat = regexp.QuoteMeta(pat)
	}
	if !q.CaseSensitive {
		pat = "(?i)" + pat
	}
	return regexp.Compile(pat)
}

const maxPreview = 400

func wholeWordAt(line []byte, s, e int) bool {
	isWord := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	if s > 0 {
		r, _ := utf8.DecodeLastRune(line[:s])
		if isWord(r) {
			return false
		}
	}
	if e < len(line) {
		r, _ := utf8.DecodeRune(line[e:])
		if isWord(r) {
			return false
		}
	}
	return true
}

// findInLine returns the first acceptable match in line.
func findInLine(re *regexp.Regexp, line []byte, whole bool) (int, int, bool) {
	for _, m := range re.FindAllIndex(line, -1) {
		if m[0] == m[1] {
			continue
		}
		if whole && !wholeWordAt(line, m[0], m[1]) {
			continue
		}
		return m[0], m[1], true
	}
	return 0, 0, false
}

func makeHit(root, rel string, lineNo int, line []byte, s, e int) Hit {
	text := string(line)
	ms, me := s, e
	if len(text) > maxPreview {
		start := 0
		if s > maxPreview/2 {
			start = s - maxPreview/4
			for start > 0 && !utf8.RuneStart(text[start]) {
				start--
			}
		}
		end := start + maxPreview
		if end > len(text) {
			end = len(text)
		}
		for end < len(text) && end > start && !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[start:end]
		ms, me = s-start, e-start
		if me > len(text) {
			me = len(text)
		}
	}
	return Hit{
		Path: filepath.Join(root, filepath.FromSlash(rel)), Rel: rel, Line: lineNo, Col: s,
		Text: strings.TrimRight(text, "\r"), MatchStart: ms, MatchEnd: me,
	}
}

// SearchNative searches files (relative to root) with a bounded worker pool.
// emit receives batches of hits from multiple goroutines (it must be safe for
// concurrent use) and returns false to stop the search.
func SearchNative(ctx context.Context, root string, files []string, q Query, emit func([]Hit) bool) error {
	re, err := q.Compile()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	workers := runtime.NumCPU()
	if workers > 8 {
		workers = 8
	}
	jobs := make(chan string)
	var wg sync.WaitGroup
	var mu sync.Mutex
	total := 0
	limit := q.MaxResults
	send := func(h []Hit) {
		if len(h) == 0 {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if limit > 0 && total+len(h) > limit {
			h = h[:limit-total]
		}
		total += len(h)
		if !emit(h) || (limit > 0 && total >= limit) {
			cancel()
		}
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pf := newPrefilter(q)
			for rel := range jobs {
				if ctx.Err() != nil {
					continue
				}
				send(searchFile(ctx, root, rel, re, q.WholeWord, pf))
			}
		}()
	}
	for _, f := range files {
		select {
		case jobs <- f:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(jobs)
	wg.Wait()
	return nil
}

// prefilter rules out, cheaply, files that cannot match a plain-text query:
// they must contain the text. Go's regexp finds a literal quickly when case
// matters, but a case-insensitive one ((?i)) is matched rune by rune, which
// made that search, the default, about seven times slower. Each worker of
// SearchNative has its own: it keeps a buffer.
type prefilter struct {
	needle []byte // the text, ASCII lower-cased when fold is set; nil: no filter
	fold   bool
	exotic bool // needle has k or s, which also match U+212A and U+017F
	buf    []byte
}

var asciiLower = func() (t [256]byte) {
	for i := range t {
		t[i] = byte(i)
		if 'A' <= i && i <= 'Z' {
			t[i] += 'a' - 'A'
		}
	}
	return t
}()

func newPrefilter(q Query) *prefilter {
	if q.Regex || q.Pattern == "" {
		return &prefilter{}
	}
	if q.CaseSensitive {
		return &prefilter{needle: []byte(q.Pattern)}
	}
	pf := &prefilter{fold: true}
	for i := 0; i < len(q.Pattern); i++ {
		c := q.Pattern[i]
		if c >= utf8.RuneSelf {
			return &prefilter{} // non-ASCII letters fold in other ways
		}
		c = asciiLower[c]
		pf.exotic = pf.exotic || c == 'k' || c == 's'
		pf.needle = append(pf.needle, c)
	}
	return pf
}

// skip reports whether data certainly has no match.
func (pf *prefilter) skip(data []byte) bool {
	if pf == nil || pf.needle == nil {
		return false
	}
	if !pf.fold {
		return !bytes.Contains(data, pf.needle)
	}
	// (?i) matches k with the Kelvin sign and s with the long s: such files
	// are left to the regexp.
	if pf.exotic && (bytes.Contains(data, []byte("\u212a")) || bytes.Contains(data, []byte("\u017f"))) {
		return false
	}
	if cap(pf.buf) < len(data) {
		pf.buf = make([]byte, len(data))
	}
	low := pf.buf[:len(data)]
	for i, c := range data {
		low[i] = asciiLower[c]
	}
	return !bytes.Contains(low, pf.needle)
}

func searchFile(ctx context.Context, root, rel string, re *regexp.Regexp, whole bool, pf *prefilter) []Hit {
	p := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxSearchFileSize {
		return nil
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	head := data
	if len(head) > 8192 {
		head = head[:8192]
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return nil // binary
	}
	if pf.skip(data) || !re.Match(data) {
		return nil
	}
	var hits []Hit
	lineNo := 0
	for len(data) > 0 {
		if lineNo&4095 == 0 && ctx.Err() != nil {
			return hits
		}
		i := bytes.IndexByte(data, '\n')
		var line []byte
		if i < 0 {
			line, data = data, nil
		} else {
			line, data = data[:i], data[i+1:]
		}
		if s, e, ok := findInLine(re, line, whole); ok {
			hits = append(hits, makeHit(root, rel, lineNo, line, s, e))
		}
		lineNo++
	}
	return hits
}

// RipgrepPath returns the path of rg, or "".
func RipgrepPath() string {
	p, err := exec.LookPath("rg")
	if err != nil {
		return ""
	}
	return p
}

// SearchRipgrep runs ripgrep in root. emit is called from this goroutine.
func SearchRipgrep(ctx context.Context, rg, root string, q Query, emit func([]Hit) bool) error {
	re, err := q.Compile()
	if err != nil {
		return err
	}
	args := []string{"--null", "--line-number", "--column", "--no-heading", "--color=never",
		"--hidden", "--max-filesize", "8M", "--max-columns", "2000", "--glob", "!.git"}
	if !q.Regex {
		args = append(args, "--fixed-strings")
	}
	if q.CaseSensitive {
		args = append(args, "--case-sensitive")
	} else {
		args = append(args, "--ignore-case")
	}
	if q.WholeWord {
		args = append(args, "--word-regexp")
	}
	if !q.RespectGitignore {
		args = append(args, "--no-ignore")
	}
	for _, e := range q.Exclude {
		args = append(args, "--glob", "!"+e)
	}
	args = append(args, "--regexp", q.Pattern)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, rg, args...)
	cmd.Dir = root
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	r := bufio.NewReaderSize(stdout, 64*1024)
	total := 0
	var batch []Hit
	flush := func() bool {
		if len(batch) == 0 {
			return true
		}
		ok := emit(batch)
		batch = nil
		return ok
	}
	stopped := false
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			if h, ok := parseRipgrepLine(root, line, re, q.WholeWord); ok {
				batch = append(batch, h)
				total++
				if len(batch) >= 64 && !flush() {
					stopped = true
					break
				}
				if q.MaxResults > 0 && total >= q.MaxResults {
					stopped = true
					break
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}
	}
	flush()
	if stopped {
		cancel()
		_ = cmd.Wait()
		return nil
	}
	err = cmd.Wait()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return nil // no matches
	}
	if err != nil && ctx.Err() == nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return errors.New(msg)
		}
		return err
	}
	return nil
}

// parseRipgrepLine parses "path\0line:col:text".
func parseRipgrepLine(root string, raw []byte, re *regexp.Regexp, whole bool) (Hit, bool) {
	raw = bytes.TrimRight(raw, "\n")
	nul := bytes.IndexByte(raw, 0)
	if nul < 0 {
		return Hit{}, false
	}
	rel := string(raw[:nul])
	rest := raw[nul+1:]
	c1 := bytes.IndexByte(rest, ':')
	if c1 < 0 {
		return Hit{}, false
	}
	c2 := bytes.IndexByte(rest[c1+1:], ':')
	if c2 < 0 {
		return Hit{}, false
	}
	ln, err1 := strconv.Atoi(string(rest[:c1]))
	col, err2 := strconv.Atoi(string(rest[c1+1 : c1+1+c2]))
	if err1 != nil || err2 != nil {
		return Hit{}, false
	}
	text := rest[c1+1+c2+1:]
	text = bytes.TrimRight(text, "\r")
	s := col - 1
	e := s
	if s < 0 || s > len(text) {
		s, e = 0, 0
	} else if ms, me, ok := findInLine(re, text[s:], false); ok && ms == 0 {
		e = s + me
	} else if ms, me, ok := findInLine(re, text, whole); ok {
		s, e = ms, me
	}
	rel = strings.TrimPrefix(filepath.ToSlash(rel), "./")
	return makeHit(root, rel, ln-1, text, s, e), true
}
