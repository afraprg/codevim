package textref

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"

	"codevim/internal/syntax"
)

type tkind uint8

const (
	tIdent tkind = iota
	tNum
	tStr
	tPunct
)

// tok is a token of code: strings are one token each, comments none.
type tok struct {
	k    tkind
	s, e int
	nl   bool // a line break comes before it
}

type bkind uint8

const (
	bControl bkind = iota // if, for, while, a lambda's body...
	bFunc
	bClass
)

// block is a body of statements: braces, an indented suite, or the lines
// up to an "end".
type block struct {
	kind   bkind
	hdr    int // token where its header (the clause it belongs to) starts
	open   int // token that opens it: "{", the ":" ending the header, or the opening keyword
	close  int // token that closes it: "}", "end", or the body's last token
	body   int // offset where the body starts (after "{", or the next line)
	bodyTo int // offset where the body ends (before "}" or "end", or after its last line)
	name   string
	nameAt int    // token of the name; -1 when there is none
	lp, rp int    // tokens of its parameter list's parentheses; -1 when none
	parent *block // nil at the top level
	kids   []*block
}

// File is a source file read for refactoring.
type File struct {
	Path   string
	Src    string
	P      *Profile
	toks   []tok
	lines  []int // line start offsets
	blocks []*block
	all    []*block
	opens  map[int]*block // by opening token
	glued  [][2]int       // spans whose tokens go on the line before: heredoc bodies
}

var errNoProfile = errors.New("this language isn't supported")

// Parse reads src as code of its language, which comes from the file name
// (or the first line). id, when not "", overrides it.
func Parse(path, src, id string) (*File, error) {
	var lang *syntax.Language
	if id != "" {
		lang = syntax.ByName(id)
	}
	if lang == nil || lang.ID == "plaintext" {
		first := src
		if i := strings.IndexByte(first, '\n'); i >= 0 {
			first = first[:i]
		}
		lang = syntax.Detect(filepath.Base(path), first)
	}
	if id == "" {
		id = lang.ID
	}
	if id == "TypeScript" && strings.HasSuffix(path, ".tsx") {
		id = "TSX"
	}
	p := profiles[id]
	if p == nil {
		return nil, errNoProfile
	}
	f := &File{Path: path, Src: src, P: p, opens: map[int]*block{}}
	mask := make([]byte, len(src))
	if lang.Lexer != nil {
		spans, err := syntax.Tokenize(context.Background(), lang.Lexer, src)
		if err == nil {
			off := 0
			for _, line := range spans {
				for _, sp := range line {
					var m byte
					switch sp.Kind {
					case syntax.String, syntax.Escape, syntax.Regex:
						m = 1
					case syntax.Comment, syntax.Preproc:
						m = 2
					}
					if m == 1 && p.ID == "Ruby" && off+int(sp.End) < len(src) && src[off+int(sp.End)] == ':' && isWord(src[off+int(sp.Start):off+int(sp.End)]) {
						m = 0 // name: in a hash or a keyword parameter is a name
					}
					if m != 0 {
						for i := off + int(sp.Start); i < off+int(sp.End) && i < len(mask); i++ {
							mask[i] = m
						}
					}
				}
				nl := strings.IndexByte(src[off:], '\n')
				if nl < 0 {
					break
				}
				off += nl + 1
			}
		}
	}
	if p.ID == "Ruby" {
		f.heredocs(mask)
	}
	f.lex(mask)
	for _, g := range f.glued {
		for k := range f.toks {
			if f.toks[k].s >= g[0] && f.toks[k].s < g[1] {
				f.toks[k].nl = false
			}
		}
	}
	f.lines = append(f.lines, 0)
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			f.lines = append(f.lines, i+1)
		}
	}
	switch p.Blocks {
	case Braces:
		f.braceBlocks()
	case Indent:
		f.indentBlocks()
	case KeywordEnd:
		f.endBlocks()
	}
	for _, b := range f.all {
		f.opens[b.open] = b
		f.describe(b)
	}
	return f, nil
}

var ops = []string{">>>=", "<<=", ">>=", "...", "**=", "//=", "===", "!==", "<=>", "&&=", "||=", "??=",
	"?.", "??", "::", "->", "=>", "==", "!=", "<=", ">=", "&&", "||", "++", "--", "+=", "-=", "*=", "/=",
	"%=", "&=", "|=", "^=", ":=", "<<", "**", "//", "..", "!."}

func (f *File) lex(mask []byte) {
	src, p := f.Src, f.P
	nl := true
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case mask[i] == 1:
			j := i
			for j < len(src) && mask[j] == 1 && !(src[j] == '\n' && j+1 < len(src) && mask[j+1] != 1) {
				j++
			}
			if j == i {
				j++
			}
			f.toks = append(f.toks, tok{k: tStr, s: i, e: j, nl: nl})
			nl = false
			i = j
		case c == '\n':
			nl = true
			i++
		case mask[i] == 2 || c == ' ' || c == '\t' || c == '\r' || c == '\f':
			i++
		case p.identStart(c):
			j := i + 1
			for j < len(src) && mask[j] == 0 && p.identPart(src[j]) {
				j++
			}
			if p.ID == "Ruby" && j < len(src) && (src[j] == '?' || src[j] == '!') && (j+1 >= len(src) || src[j+1] != '=') {
				j++
			}
			f.toks = append(f.toks, tok{k: tIdent, s: i, e: j, nl: nl})
			nl = false
			i = j
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(src) && src[i+1] >= '0' && src[i+1] <= '9':
			j := i + 1
			for j < len(src) && mask[j] == 0 {
				d := src[j]
				if d >= '0' && d <= '9' || d >= 'a' && d <= 'z' || d >= 'A' && d <= 'Z' || d == '_' ||
					d == '.' && j+1 < len(src) && src[j+1] >= '0' && src[j+1] <= '9' ||
					(d == '+' || d == '-') && (src[j-1] == 'e' || src[j-1] == 'E') && !strings.HasPrefix(src[i:], "0x") {
					j++
					continue
				}
				break
			}
			f.toks = append(f.toks, tok{k: tNum, s: i, e: j, nl: nl})
			nl = false
			i = j
		default:
			n := 1
			for _, op := range ops {
				if strings.HasPrefix(src[i:], op) {
					n = len(op)
					break
				}
			}
			if n == 2 && src[i:i+2] == "//" && p.ID != "Python" {
				n = 1
			}
			f.toks = append(f.toks, tok{k: tPunct, s: i, e: i + n, nl: nl})
			nl = false
			i += n
		}
	}
}

// t returns the text of token i; "" out of range.
func (f *File) t(i int) string {
	if i < 0 || i >= len(f.toks) {
		return ""
	}
	return f.Src[f.toks[i].s:f.toks[i].e]
}

func (f *File) is(i int, words ...string) bool {
	s := f.t(i)
	for _, w := range words {
		if s == w {
			return true
		}
	}
	return false
}

func (f *File) ident(i int) bool {
	return i >= 0 && i < len(f.toks) && f.toks[i].k == tIdent
}

// name reports whether token i is an identifier that isn't a keyword.
func (f *File) name(i int) bool {
	return f.ident(i) && !f.P.reserved(f.t(i))
}

// span is the text from token i to token j, inclusive.
func (f *File) span(i, j int) string {
	if i > j {
		return ""
	}
	return f.Src[f.toks[i].s:f.toks[j].e]
}

// tokAt is the token that contains off, or the first one after it.
func (f *File) tokAt(off int) int {
	lo, hi := 0, len(f.toks)
	for lo < hi {
		m := (lo + hi) / 2
		if f.toks[m].e <= off {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo
}

// tokBefore is the last token that ends at or before off; -1 when none.
func (f *File) tokBefore(off int) int { return f.tokAt(off) - 1 }

// line is the 0-based line of off.
func (f *File) line(off int) int {
	lo, hi := 0, len(f.lines)
	for lo < hi {
		m := (lo + hi) / 2
		if f.lines[m] <= off {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo - 1
}

func (f *File) lineStart(off int) int { return f.lines[f.line(off)] }

func (f *File) lineEnd(off int) int {
	if i := strings.IndexByte(f.Src[off:], '\n'); i >= 0 {
		return off + i
	}
	return len(f.Src)
}

func (f *File) lineText(off int) string { return f.Src[f.lineStart(off):f.lineEnd(off)] }

// indentOf is the indentation of the line of off.
func (f *File) indentOf(off int) string {
	l := f.lineText(off)
	return l[:len(l)-len(strings.TrimLeft(l, " \t"))]
}

// indentUnit is one level of indentation as the file writes it.
func (f *File) indentUnit() string {
	tabs, spaces := 0, map[int]int{}
	prev := 0
	for i := range f.lines {
		l := f.lineText(f.lines[i])
		if strings.TrimSpace(l) == "" {
			continue
		}
		if l[0] == '\t' {
			tabs++
			continue
		}
		n := len(l) - len(strings.TrimLeft(l, " "))
		if d := n - prev; d > 0 {
			spaces[d]++
		}
		prev = n
	}
	best, bn := 0, 0
	for d, n := range spaces {
		if n > bn || n == bn && d < best {
			best, bn = d, n
		}
	}
	if tabs > bn {
		return "\t"
	}
	if best > 0 && best <= 8 {
		return strings.Repeat(" ", best)
	}
	return f.P.Indent
}

// match returns the token that closes the bracket at i, or -1.
func (f *File) match(i int) int {
	open := f.t(i)
	var close string
	switch open {
	case "(":
		close = ")"
	case "[":
		close = "]"
	case "{":
		close = "}"
	default:
		return -1
	}
	if b := f.opens[i]; b != nil && open == "{" {
		return b.close
	}
	depth := 0
	for j := i; j < len(f.toks); j++ {
		switch f.t(j) {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
			if depth == 0 {
				if f.t(j) == close {
					return j
				}
				return -1
			}
		}
	}
	return -1
}

// matchBack returns the token that opens the bracket closed at i, or -1.
func (f *File) matchBack(i int) int {
	depth := 0
	for j := i; j >= 0; j-- {
		switch f.t(j) {
		case ")", "]", "}":
			depth++
		case "(", "[", "{":
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

// contEnd: a line ending in one of these goes on on the next line.
var contEnd = map[string]bool{"+": true, "-": true, "*": true, "/": true, "%": true, "=": true, "==": true, "!=": true,
	"===": true, "!==": true, "<": true, "<=": true, ">=": true, "&&": true, "||": true, "??": true,
	"?": true, ".": true, "?.": true, ",": true, "->": true, "=>": true, "+=": true, "-=": true, "*=": true,
	"/=": true, "%=": true, "&=": true, "|=": true, "^=": true, "&": true, "|": true, "^": true, "<<": true,
	"**": true, "\\": true, "::": true, "and": true, "or": true, "not": true, "in": true, ":=": true, "..": true}

// contStart: a line starting with one of these goes on from the line before.
var contStart = map[string]bool{".": true, "?.": true, "&&": true, "||": true, "??": true, "?": true, "->": true,
	"and": true, "or": true, "+": true, "*": true, "/": true, "::": true, "=>": true}

// chain words go on a statement after a block: "} else {".
var chain = map[string]bool{"else": true, "catch": true, "finally": true, "elif": true, "elsif": true, "except": true,
	"rescue": true, "ensure": true, "elseif": true, "when": true}

// continues reports whether token i goes on the statement of token i-1
// across a line break.
func (f *File) continues(i int) bool {
	if i <= 0 || i >= len(f.toks) {
		return false
	}
	prev := f.t(i - 1)
	if f.toks[i-1].k == tPunct || f.toks[i-1].k == tIdent {
		if contEnd[prev] && !(prev == "|" && f.P.ID == "Ruby") {
			if f.toks[i-1].k != tIdent || prev == "and" || prev == "or" || prev == "not" || prev == "in" && f.P.ID != "Python" {
				return true
			}
		}
	}
	cur := f.t(i)
	if f.toks[i].k == tPunct && contStart[cur] {
		return true
	}
	if cur == ":" && f.toks[i].k == tPunct && f.P.Blocks == Braces {
		return true // the else of a ? : split over lines
	}
	if (cur == "and" || cur == "or") && f.P.Blocks != Indent {
		return true
	}
	return false
}

// braceBlocks finds the blocks of a brace language.
func (f *File) braceBlocks() {
	type frame struct {
		tok    int    // the opening bracket; -1 at the top
		b      *block // when it is a block's braces
		clause int    // where the current clause starts; -1 between statements
	}
	stack := []*frame{{tok: -1, clause: -1}}
	var parent *block
	for i := range f.toks {
		fr := stack[len(stack)-1]
		s := f.t(i)
		atBlock := fr.tok < 0 || fr.b != nil
		if atBlock && fr.clause >= 0 && !f.toks[i].nl && f.is(i-1, "}") && f.opens[f.matchBack(i-1)] != nil && f.toks[i].k == tIdent && !chain[s] && s != "while" && !binWords[s] {
			fr.clause = -1
		}
		if atBlock && fr.clause >= 0 && f.toks[i].nl && !f.continues(i) {
			if !(chain[s] && f.is(i-1, "}")) && !(s == "while" && f.is(i-1, "}")) {
				fr.clause = -1
			}
		}
		if fr.clause < 0 {
			fr.clause = i
		}
		switch s {
		case ";":
			if atBlock {
				fr.clause = -1
			}
		case ",":
			if !atBlock {
				fr.clause = -1
			}
		case "(", "[":
			stack = append(stack, &frame{tok: i, clause: -1})
		case "{":
			if f.braceIsBlock(i, fr.clause) {
				b := &block{hdr: fr.clause, open: i, close: -1, parent: parent, nameAt: -1, lp: -1, rp: -1}
				if parent != nil {
					parent.kids = append(parent.kids, b)
				} else {
					f.blocks = append(f.blocks, b)
				}
				f.all = append(f.all, b)
				parent = b
				stack = append(stack, &frame{tok: i, b: b, clause: -1})
			} else {
				stack = append(stack, &frame{tok: i, clause: -1})
			}
		case ")", "]", "}":
			if len(stack) == 1 {
				continue
			}
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if top.b != nil {
				top.b.close = i
				parent = top.b.parent
				up := stack[len(stack)-1]
				// The clause after it: "} else {" starts a new one; the
				// statement may end.
				if i+1 < len(f.toks) && (chain[f.t(i+1)] || f.t(i+1) == "while") && (up.tok < 0 || up.b != nil) {
					up.clause = i + 1
					if f.toks[i+1].nl {
						up.clause = i + 1
					}
				}
			}
		}
	}
	for _, b := range f.all {
		if b.close < 0 {
			b.close = len(f.toks) - 1
		}
		b.body = f.toks[b.open].e
		b.bodyTo = f.toks[b.close].s
		if b.close == len(f.toks)-1 && f.t(b.close) != "}" {
			b.bodyTo = len(f.Src)
		}
	}
}

// braceIsBlock tells a block's "{" from an object or struct literal's.
func (f *File) braceIsBlock(i, clause int) bool {
	if f.P.ID == "Ruby" || f.P.ID == "Lua" {
		return false
	}
	if i == 0 || clause == i {
		return true
	}
	prev := f.t(i - 1)
	switch prev {
	case ")", "=>", "else", "try", "finally", "do", "loop", "unsafe", "async", "static", "get", "set", "init", "deinit", "defer", "repeat", "catch", ";", "}", "{":
		return true
	case "=", ":", "(", ",", "[", "return", "?", "??", "||", "&&", "+", "-", "*", "/", "yield", "await", "!", "==", "in", "of", "<", "...", "|", "&", "throw", "case", "new", "%":
		return false
	}
	first := f.t(clause)
	if f.P.has(controlHeads, first) {
		return true
	}
	hasEq := false
	for j := clause; j < i; j++ {
		if f.P.has(f.P.FuncKeys, f.t(j)) || f.P.has(f.P.ClassKeys, f.t(j)) {
			return true
		}
		if f.t(j) == "=" {
			hasEq = true
		}
		if b := f.t(j); b == "(" || b == "[" {
			if m := f.match(j); m > j && m < i {
				j = m
			}
		}
	}
	return !hasEq && first != "return"
}

var controlHeads = []string{"if", "else", "for", "while", "do", "switch", "match", "when", "try", "catch", "finally",
	"loop", "unsafe", "guard", "defer", "repeat", "foreach", "lock", "using", "synchronized", "until", "unless", "fixed", "checked", "unchecked"}

// indentBlocks finds the suites of an indented language: a header ending
// in ":" and the more indented lines after it.
func (f *File) indentBlocks() {
	type logical struct{ first, last int }
	var ls []logical
	depth := 0
	for i := range f.toks {
		if i == 0 || f.toks[i].nl && depth == 0 && !f.is(i-1, "\\") {
			ls = append(ls, logical{i, i})
		}
		ls[len(ls)-1].last = i
		switch f.t(i) {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth > 0 {
				depth--
			}
		}
	}
	var stack []*block
	var ind []int
	for _, l := range ls {
		in := len(f.indentOf(f.toks[l.first].s))
		for len(stack) > 0 && ind[len(ind)-1] >= in {
			stack, ind = stack[:len(stack)-1], ind[:len(ind)-1]
		}
		for _, b := range stack {
			b.close = l.last
		}
		if f.t(l.last) == ":" && l.last > l.first {
			var parent *block
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}
			b := &block{hdr: l.first, open: l.last, close: l.last, parent: parent, nameAt: -1, lp: -1, rp: -1}
			b.body = min(f.lineEnd(f.toks[l.last].s)+1, len(f.Src))
			if parent != nil {
				parent.kids = append(parent.kids, b)
			} else {
				f.blocks = append(f.blocks, b)
			}
			f.all = append(f.all, b)
			stack, ind = append(stack, b), append(ind, in)
		}
	}
	for _, b := range f.all {
		b.bodyTo = f.lineEnd(f.toks[b.close].s)
		if b.close == b.open || b.bodyTo < b.body {
			b.bodyTo = b.body
		}
	}
}

// endBlocks finds the blocks of Ruby and Lua, closed by "end".
func (f *File) endBlocks() {
	var stack []*block
	stmtStart := func(i int) bool {
		if i == 0 || f.toks[i].nl || f.is(i-1, ";", "=", "(", ",", "return", "local") {
			return true
		}
		return false
	}
	lineFirst := func(i int) int {
		for i > 0 && !f.toks[i].nl {
			i--
		}
		return i
	}
	push := func(i int) {
		var parent *block
		if len(stack) > 0 {
			parent = stack[len(stack)-1]
		}
		b := &block{hdr: lineFirst(i), open: i, close: -1, parent: parent, nameAt: -1, lp: -1, rp: -1}
		b.body = f.lineEnd(f.toks[i].s) + 1
		if b.body > len(f.Src) {
			b.body = len(f.Src)
		}
		if parent != nil {
			parent.kids = append(parent.kids, b)
		} else {
			f.blocks = append(f.blocks, b)
		}
		f.all = append(f.all, b)
		stack = append(stack, b)
	}
	lua := f.P.ID == "Lua"
	for i := range f.toks {
		if f.toks[i].k != tIdent {
			continue
		}
		s := f.t(i)
		switch {
		case s == "end" || lua && s == "until" && len(stack) > 0 && f.t(stack[len(stack)-1].open) == "repeat":
			if len(stack) == 0 {
				continue
			}
			b := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			b.close = i
			b.bodyTo = f.lineStart(f.toks[i].s)
			if b.bodyTo < b.body {
				b.bodyTo = b.body
			}
		case lua && (s == "function" || s == "do" || s == "repeat" || s == "if" && stmtStart(i)):
			push(i)
		case !lua && s == "do":
			// "while x do" has opened already.
			first := lineFirst(i)
			if f.is(first, "while", "until", "for") && first != i {
				continue
			}
			push(i)
		case !lua && (s == "def" || s == "class" && !f.is(i+1, "<<") || s == "module" || s == "begin" || s == "case") && (stmtStart(i) || f.is(i-1, "private", "protected", "public")):
			if s == "def" && f.is(i-1, ".") {
				continue
			}
			if s == "def" && f.endless(i) {
				continue
			}
			push(i)
		case !lua && (s == "if" || s == "unless" || s == "while" || s == "until" || s == "for") && stmtStart(i) && !f.is(i-1, "return"):
			push(i)
		}
	}
	for _, b := range stack {
		b.close = len(f.toks) - 1
		b.bodyTo = len(f.Src)
	}
}

// endless reports whether the Ruby def at i is "def name(args) = value".
func (f *File) endless(i int) bool {
	k := i + 1
	for k < len(f.toks) && (f.ident(k) || f.is(k, ".")) && !f.toks[k].nl {
		k++
	}
	if f.is(k, "(") && !f.toks[k].nl {
		k = f.match(k) + 1
		if k <= 0 {
			return false
		}
	}
	return f.is(k, "=") && !f.toks[k].nl
}

// describe works out whether a block is a function or a class, its name
// and its parameters.
func (f *File) describe(b *block) {
	p := f.P
	h, o := b.hdr, b.open
	if p.Blocks == KeywordEnd {
		o = f.lastOnLine(b.open)
		h = b.open
		if p.ID == "Lua" && f.is(b.open, "function") {
			h = b.hdr
		}
	}
	for j := h; j <= o && j < len(f.toks); j++ {
		s := f.t(j)
		if f.toks[j].k == tIdent && p.has(p.ClassKeys, s) && b.kind == bControl && !f.is(j-1, ".") {
			if p.ID == "Ruby" && s == "class" && f.is(j+1, "<<") {
				continue
			}
			b.kind = bClass
			k := j + 1
			for k < o && (!f.name(k) || f.is(k+1, "::") || f.is(k+1, ".") && p.ID != "Ruby") {
				k++
			}
			if s == "impl" {
				// impl Trait for Type: the type.
				for m := j + 1; m < o; m++ {
					if f.is(m, "for") && f.name(m+1) {
						k = m + 1
					}
				}
			}
			if f.name(k) && k <= o {
				b.name, b.nameAt = f.t(k), k
			}
			return
		}
		if f.toks[j].k == tIdent && p.has(p.FuncKeys, s) && !f.is(j-1, ".") {
			b.kind = bFunc
			k := j + 1
			for k < o && (f.is(k, "*", "self", ".") || p.ID == "Lua" && (f.is(k, ":") || f.name(k) && f.is(k+1, ".", ":"))) {
				k++
			}
			if f.name(k) || p.ID == "Ruby" && f.ident(k) {
				b.name, b.nameAt = f.t(k), k
			} else if n := f.assignedName(h, j); n >= 0 {
				b.name, b.nameAt = f.t(n), n
			}
			for m := k; m <= o; m++ {
				if f.is(m, "(") {
					b.lp, b.rp = m, f.match(m)
					break
				}
			}
			if p.ID == "Ruby" && b.lp < 0 && b.nameAt >= 0 && b.nameAt+1 <= o && !f.toks[b.nameAt+1].nl {
				b.lp, b.rp = b.nameAt, f.lastOnLine(b.nameAt)+1 // def name a, b
			}
			return
		}
	}
	if p.Blocks != Braces {
		return
	}
	// "=> {": a lambda; "name(params) ... {": a function or method.
	if f.is(o-1, "=>") && (SameLanguage(p.ID, "JavaScript") || p.has([]string{"C#", "Scala", "Dart", "PHP"}, p.ID)) {
		b.kind = bFunc
		if n := f.assignedName(h, o); n >= 0 {
			b.name, b.nameAt = f.t(n), n
		}
		k := o - 2
		if f.is(k, ")") {
			b.lp, b.rp = f.matchBack(k), k
		}
		return
	}
	if p.has(controlHeads, f.t(h)) || f.is(h, "new") {
		return
	}
	for j := o - 1; j > h; j-- {
		if f.is(j, ")") {
			lp := f.matchBack(j)
			if lp <= h || !f.ident(lp-1) || f.P.reserved(f.t(lp-1)) && !f.is(lp-1, "init", "constructor") {
				if lp > h && f.is(lp-1, ">") { // generic method: name<T>(
					continue
				}
				return
			}
			for k := h; k < lp; k++ {
				if f.is(k, "=", "new", "return", ".", "?.") {
					return
				}
			}
			b.kind = bFunc
			b.name, b.nameAt = f.t(lp-1), lp-1
			b.lp, b.rp = lp, j
			return
		}
		if f.is(j, "]", "}") {
			return
		}
	}
}

// assignedName finds "name =" or "name :" before token j in the clause from h.
func (f *File) assignedName(h, j int) int {
	for k := j - 1; k >= h; k-- {
		if f.is(k, "=", ":") && f.name(k-1) {
			return k - 1
		}
	}
	return -1
}

// lastOnLine is the last token on the line of token i.
func (f *File) lastOnLine(i int) int {
	for i+1 < len(f.toks) && !f.toks[i+1].nl {
		i++
	}
	return i
}

// blocksAt lists the blocks whose bodies contain off, innermost first.
func (f *File) blocksAt(off int) []*block {
	var out []*block
	list := f.blocks
	for {
		var in *block
		for _, b := range list {
			if b.body <= off && off <= b.bodyTo {
				in = b
				break
			}
		}
		if in == nil {
			break
		}
		out = append([]*block{in}, out...)
		list = in.kids
	}
	return out
}

// funcAt is the innermost function whose body contains off.
func (f *File) funcAt(off int) *block {
	for _, b := range f.blocksAt(off) {
		if b.kind == bFunc {
			return b
		}
		if b.kind == bClass {
			return nil
		}
	}
	return nil
}

// classOf is the class a function is declared in, or nil.
func (f *File) classOf(fn *block) *block {
	for b := fn.parent; b != nil; b = b.parent {
		if b.kind == bClass {
			return b
		}
		if b.kind == bFunc {
			return nil
		}
	}
	return nil
}

// stmt is a statement: tokens first to last.
type stmt struct{ first, last int }

func (f *File) start(s stmt) int { return f.toks[s.first].s }
func (f *File) end(s stmt) int   { return f.toks[s.last].e }

// stmts lists the statements of a block's body (the file's when b is nil).
func (f *File) stmts(b *block) []stmt {
	var lo, hi int
	var kids []*block
	if b == nil {
		lo, hi, kids = 0, len(f.toks)-1, f.blocks
	} else {
		lo, hi, kids = f.tokAt(b.body), b.close, b.kids
		if f.P.Blocks == Braces || f.P.Blocks == KeywordEnd && b.close < len(f.toks) && f.is(b.close, "end", "until") {
			hi = b.close - 1
		}
		if lo <= b.open {
			lo = b.open + 1
		}
	}
	opens := map[int]*block{}
	for _, k := range kids {
		opens[k.open] = k
	}
	var out []stmt
	cur := -1
	depth := 0
	afterBlock := false
	for i := lo; i <= hi && i < len(f.toks); i++ {
		s := f.t(i)
		if cur >= 0 && depth == 0 && afterBlock && !f.toks[i].nl && f.toks[i].k == tIdent && !chain[s] && s != "while" && !binWords[s] && f.P.Blocks == Braces {
			out = append(out, stmt{cur, i - 1})
			cur = -1
		}
		if cur >= 0 && depth == 0 && f.toks[i].nl {
			cont := f.continues(i) && !afterBlock
			if afterBlock && (chain[s] || s == "while" && f.is(cur, "do")) {
				cont = true
			}
			if f.P.Blocks == Indent && afterBlock && chain[s] {
				cont = true
			}
			if !cont {
				out = append(out, stmt{cur, i - 1})
				cur = -1
			}
		}
		if cur < 0 {
			cur = i
		}
		afterBlock = false
		if k := opens[i]; k != nil {
			i = k.close
			if f.P.Blocks == KeywordEnd && i > hi {
				i = hi
			}
			afterBlock = true
			continue
		}
		switch s {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth > 0 {
				depth--
			}
		case ";":
			if depth == 0 {
				out = append(out, stmt{cur, i})
				cur = -1
			}
		}
	}
	if cur >= 0 && cur <= hi {
		last := hi
		if last >= len(f.toks) {
			last = len(f.toks) - 1
		}
		out = append(out, stmt{cur, last})
	}
	return out
}

// stmtAt is the statement of b's body (the file's when nil) that contains off.
func (f *File) stmtAt(b *block, off int) (stmt, bool) {
	for _, s := range f.stmts(b) {
		if f.start(s) <= off && off <= f.end(s) {
			return s, true
		}
	}
	return stmt{}, false
}

// wholeLines widens [start, end) to whole lines when nothing else is on
// them, with the line break; with blank, a blank line after (or before)
// goes too.
func (f *File) wholeLines(start, end int, blank bool) (int, int) {
	ls, le := f.lineStart(start), f.lineEnd(end)
	if strings.TrimSpace(f.Src[ls:start]) != "" || strings.TrimSpace(f.Src[end:le]) != "" {
		return start, end
	}
	if le < len(f.Src) {
		le++
	}
	if blank {
		took := false
		// The last thing in its block: take the blank lines before it.
		next := le
		for next < len(f.Src) && strings.TrimSpace(f.Src[next:f.lineEnd(next)]) == "" {
			next = f.lineEnd(next) + 1
		}
		if next < len(f.Src) && len(f.indentOf(next)) < len(f.indentOf(ls)) {
			for ls > 0 {
				pls := f.lineStart(ls - 1)
				if strings.TrimSpace(f.Src[pls:ls]) != "" {
					break
				}
				ls = pls
			}
			return ls, le
		}
		for le < len(f.Src) {
			nle := f.lineEnd(le)
			if strings.TrimSpace(f.Src[le:nle]) != "" {
				break
			}
			if nle < len(f.Src) {
				nle++
			}
			le, took = nle, true
		}
		for !took && ls > 0 {
			pls := f.lineStart(ls - 1)
			if strings.TrimSpace(f.Src[pls:ls]) != "" {
				break
			}
			ls = pls
		}
	}
	return ls, le
}

// docStart moves start up over the comment, decorator and attribute lines
// right above it.
func (f *File) docStart(start int) int {
	ls := f.lineStart(start)
	if strings.TrimSpace(f.Src[ls:start]) != "" {
		return start
	}
	for ls > 0 {
		pls := f.lineStart(ls - 1)
		l := strings.TrimSpace(f.Src[pls : ls-1])
		if l == "" {
			break
		}
		i := f.tokAt(pls)
		code := i < len(f.toks) && f.toks[i].s < ls-1
		decor := strings.HasPrefix(l, "@") || strings.HasPrefix(l, "#[") || strings.HasPrefix(l, "[") && f.P.ID == "C#"
		if code && !decor {
			break
		}
		ls = pls
	}
	return ls
}

// isWord reports whether s is a plain name.
func isWord(s string) bool {
	if s == "" || s[0] >= '0' && s[0] <= '9' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80) {
			return false
		}
	}
	return true
}

var heredocRE = regexp.MustCompile(`<<<?[~-]?\s*(['"]?)([A-Za-z_][A-Za-z0-9_]*)(['"]?)`)

// heredocs marks <<~ID ... ID as one string that goes on the line where it
// starts, so its lines aren't read as code.
func (f *File) heredocs(mask []byte) {
	src := f.Src
	for from := 0; from < len(src); {
		loc := heredocRE.FindStringSubmatchIndex(src[from:])
		if loc == nil {
			return
		}
		s, e := from+loc[0], from+loc[1]
		from = e
		if mask[s] != 0 || s > 0 && (src[s-1] == '<' || isWord(src[s-1:s]) && f.P.ID == "Ruby" && s > 1 && src[s-2] != ' ') {
			continue
		}
		id := src[from-loc[1]+loc[4] : from-loc[1]+loc[5]]
		body := strings.IndexByte(src[e:], '\n')
		if body < 0 {
			return
		}
		body += e + 1
		end := -1
		for ls := body; ls < len(src); {
			le := strings.IndexByte(src[ls:], '\n')
			if le < 0 {
				le = len(src)
			} else {
				le += ls
			}
			if t := strings.TrimSpace(src[ls:le]); t == id || t == id+";" || f.P.ID == "PHP" && strings.HasPrefix(t, id) {
				end = ls + strings.Index(src[ls:le], id) + len(id)
				break
			}
			ls = le + 1
		}
		if end < 0 {
			continue
		}
		for i := s; i < e; i++ {
			mask[i] = 1
		}
		for i := body; i < end; i++ {
			if src[i] == '#' && i+1 < end && src[i+1] == '{' {
				mask[i], mask[i+1] = 1, 1
				i += 2
				depth := 1
				for ; i < end; i++ { // #{code} stays code
					if src[i] == '{' {
						depth++
					} else if src[i] == '}' {
						if depth--; depth == 0 {
							mask[i] = 1
							break
						}
					}
					mask[i] = 0
				}
				continue
			}
			mask[i] = 1
		}
		f.glued = append(f.glued, [2]int{body, end})
		from = end
	}
}
