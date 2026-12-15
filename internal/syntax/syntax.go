// Package syntax provides language detection and Chroma-based highlighting
// with a per-line span cache that is updated cheaply on edits and refreshed
// by a cancellable background tokenizer.
package syntax

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// Kind is a theme-level token category.
type Kind uint8

// Token kinds. Themes style each one ("syntax.<name>").
const (
	None Kind = iota
	Keyword
	Type
	Function
	String
	Escape
	Number
	Constant
	Comment
	Preproc
	Operator
	Punctuation
	Builtin
	Tag
	Attribute
	Decorator
	Label
	Regex
	Heading
	Emphasis
	Strong
	Inserted
	Deleted
	Invalid // text the lexer could not match (e.g. an unterminated string)
	NumKinds
)

// KindNames are the theme keys for each kind.
var KindNames = [NumKinds]string{
	"text", "keyword", "type", "function", "string", "escape", "number", "constant",
	"comment", "preproc", "operator", "punctuation", "builtin", "tag", "attribute",
	"decorator", "label", "regex", "heading", "emphasis", "strong", "inserted", "deleted", "invalid",
}

// Span colors bytes [Start, End) of a line.
type Span struct {
	Start, End int32
	Kind       Kind
}

// CommentSyntax describes comment syntax.
type CommentSyntax struct {
	Line       string
	BlockStart string
	BlockEnd   string
}

// Language is a detected language.
type Language struct {
	Name    string // display name
	ID      string // chroma lexer name ("plaintext" when none)
	Lexer   chroma.Lexer
	Comment CommentSyntax
}

// Plain is the language used when nothing matches.
var Plain = &Language{Name: "Plain Text", ID: "plaintext"}

var displayNames = map[string]string{
	"react":     "JSX",
	"markdown":  "Markdown",
	"Docker":    "Dockerfile",
	"MySQL":     "SQL",
	"plaintext": "Plain Text",
}

var extOverrides = map[string]string{
	".tsx": "TSX",
	".jsx": "JSX",
	".mjs": "JavaScript",
	".cjs": "JavaScript",
}

var plainFiles = map[string]bool{"go.mod": true, "go.sum": true, "go.work": true, "go.work.sum": true}

// Detect picks a language from the file name, then from a shebang line.
func Detect(filename, firstLine string) *Language {
	base := filepath.Base(filename)
	if plainFiles[base] {
		return Plain
	}
	var lx chroma.Lexer
	if base != "" && base != "." {
		lx = lexers.Match(base)
		if lx == nil && strings.HasPrefix(strings.ToLower(base), "dockerfile") {
			lx = lexers.Get("docker")
		}
	}
	if lx == nil && strings.HasPrefix(firstLine, "#!") {
		lx = shebangLexer(firstLine)
	}
	if lx == nil || lx.Config().Name == "plaintext" {
		return Plain
	}
	name := lx.Config().Name
	display := name
	if d, ok := displayNames[name]; ok {
		display = d
	}
	if d, ok := extOverrides[strings.ToLower(filepath.Ext(base))]; ok {
		display = d
	}
	return &Language{Name: display, ID: name, Lexer: chroma.Coalesce(lx), Comment: commentFor(name)}
}

// ByName returns the language for a chroma lexer name or alias, or nil.
func ByName(name string) *Language {
	lx := lexers.Get(name)
	if lx == nil {
		return nil
	}
	n := lx.Config().Name
	if n == "plaintext" {
		return Plain
	}
	display := n
	if d, ok := displayNames[n]; ok {
		display = d
	}
	return &Language{Name: display, ID: n, Lexer: chroma.Coalesce(lx), Comment: commentFor(n)}
}

func shebangLexer(line string) chroma.Lexer {
	fields := strings.Fields(strings.TrimPrefix(line, "#!"))
	if len(fields) == 0 {
		return nil
	}
	interp := filepath.Base(fields[0])
	if interp == "env" {
		for _, f := range fields[1:] {
			if !strings.HasPrefix(f, "-") {
				interp = filepath.Base(f)
				break
			}
		}
	}
	interp = strings.TrimRight(interp, "0123456789.")
	switch interp {
	case "sh", "bash", "zsh", "ksh", "dash", "ash":
		return lexers.Get("bash")
	case "python", "pypy":
		return lexers.Get("python")
	case "node", "nodejs", "deno", "bun":
		return lexers.Get("javascript")
	case "ruby", "perl", "php", "lua", "fish", "tclsh", "awk":
		return lexers.Get(interp)
	}
	return nil
}

func commentFor(lexer string) CommentSyntax {
	switch strings.ToLower(lexer) {
	case "go", "c", "c++", "c#", "java", "javascript", "typescript", "tsx", "react", "rust", "php",
		"swift", "kotlin", "scala", "dart", "protocol buffer", "scss", "less", "groovy", "objective-c",
		"zig", "v", "d", "jsonnet", "glsl", "hlsl", "solidity", "json5", "verilog", "odin":
		return CommentSyntax{Line: "//"}
	case "python", "bash", "yaml", "toml", "ruby", "perl", "r", "makefile", "docker", "terraform", "hcl",
		"powershell", "nginx configuration file", "elixir", "nim", "cmake", "fish", "tcl", "julia",
		"coffeescript", "crystal", "gdscript", "systemd", "properties", "nix", "awk", "graphql", "starlark",
		"caddyfile", "dotenv", "zsh", "bash session":
		return CommentSyntax{Line: "#"}
	case "mysql", "sql", "postgresql sql dialect", "plpgsql", "lua", "haskell", "elm", "ada", "transact-sql", "sqlite3con":
		return CommentSyntax{Line: "--"}
	case "ini", "lisp", "clojure", "scheme", "common lisp", "racket", "assembly", "gas", "nasm":
		return CommentSyntax{Line: ";"}
	case "erlang", "tex", "matlab", "prolog":
		return CommentSyntax{Line: "%"}
	case "vim":
		return CommentSyntax{Line: "\""}
	case "html", "xml", "markdown", "svg", "vue", "svelte":
		return CommentSyntax{BlockStart: "<!--", BlockEnd: "-->"}
	case "css":
		return CommentSyntax{BlockStart: "/*", BlockEnd: "*/"}
	case "ocaml", "f#", "pascal", "mathematica":
		return CommentSyntax{BlockStart: "(*", BlockEnd: "*)"}
	}
	return CommentSyntax{}
}

// KindOf maps a chroma token type to a Kind.
func KindOf(tt chroma.TokenType) Kind {
	switch tt {
	case chroma.Error:
		return Invalid
	case chroma.KeywordType:
		return Type
	case chroma.KeywordConstant:
		return Constant
	case chroma.NameFunction, chroma.NameFunctionMagic:
		return Function
	case chroma.NameClass, chroma.NameException, chroma.NameNamespace:
		return Type
	case chroma.NameBuiltin, chroma.NameBuiltinPseudo:
		return Builtin
	case chroma.NameTag:
		return Tag
	case chroma.NameAttribute:
		return Attribute
	case chroma.NameDecorator:
		return Decorator
	case chroma.NameConstant, chroma.NameEntity:
		return Constant
	case chroma.NameLabel:
		return Label
	case chroma.LiteralStringEscape, chroma.LiteralStringInterpol:
		return Escape
	case chroma.LiteralStringRegex:
		return Regex
	case chroma.OperatorWord:
		return Keyword
	case chroma.GenericHeading, chroma.GenericSubheading:
		return Heading
	case chroma.GenericEmph:
		return Emphasis
	case chroma.GenericStrong:
		return Strong
	case chroma.GenericInserted:
		return Inserted
	case chroma.GenericDeleted:
		return Deleted
	}
	switch {
	case tt.InCategory(chroma.Keyword):
		return Keyword
	case tt.InSubCategory(chroma.LiteralString):
		return String
	case tt.InSubCategory(chroma.LiteralNumber):
		return Number
	case tt.InCategory(chroma.Literal):
		return Constant
	case tt.InSubCategory(chroma.CommentPreproc):
		return Preproc
	case tt.InCategory(chroma.Comment):
		return Comment
	case tt.InCategory(chroma.Operator):
		return Operator
	case tt.InCategory(chroma.Punctuation):
		return Punctuation
	}
	return None
}

// ErrCanceled is returned when tokenization is canceled.
var ErrCanceled = errors.New("tokenize canceled")

// Tokenize lexes text ("\n" separated) into per-line spans. It checks ctx
// periodically so a stale job stops early.
func Tokenize(ctx context.Context, lx chroma.Lexer, text string) (lines [][]Span, err error) {
	defer func() {
		// A buggy lexer must never take the editor down.
		if r := recover(); r != nil {
			lines, err = nil, errors.New("lexer panic")
		}
	}()
	nLines := strings.Count(text, "\n") + 1
	lines = make([][]Span, nLines)
	if lx == nil {
		return lines, nil
	}
	it, err := lx.Tokenise(nil, text)
	if err != nil {
		return nil, err
	}
	line, col := 0, 0
	count := 0
	for tok := it(); tok != chroma.EOF; tok = it() {
		count++
		if count&1023 == 0 && ctx != nil && ctx.Err() != nil {
			return nil, ErrCanceled
		}
		kind := KindOf(tok.Type)
		v := tok.Value
		for len(v) > 0 {
			nl := strings.IndexByte(v, '\n')
			seg := v
			if nl >= 0 {
				seg = v[:nl]
			}
			if len(seg) > 0 && kind != None && line < nLines {
				ls := lines[line]
				end := int32(col + len(seg))
				if n := len(ls); n > 0 && ls[n-1].Kind == kind && ls[n-1].End == int32(col) {
					ls[n-1].End = end
				} else {
					ls = append(ls, Span{Start: int32(col), End: end, Kind: kind})
				}
				lines[line] = ls
			}
			col += len(seg)
			if nl < 0 {
				break
			}
			line++
			col = 0
			v = v[nl+1:]
		}
	}
	return lines, nil
}

// Names lists the languages that can be chosen manually.
func Names() []string {
	return lexers.Names(false)
}

// declLine matches lines that start a top-level declaration in common
// languages. Only such lines are used as restart points: a line inside a
// nested construct (a template literal interpolation, say) can look like
// top-level code, but rarely starts with a declaration in column 0.
var declLine = regexp.MustCompile(`^(?:(?:export|pub(?:\([^)]*\))?|public|private|protected|internal|static|async|abstract|final|default|unsafe|extern|inline)\s+)*` +
	`(?:func|def|class|fn|function|type|struct|impl|trait|enum|interface|package|import|from|const|let|var|use|mod|module|namespace|using|template|typedef|require|object|val|data|record|protocol|extension|CREATE|ALTER|INSERT|SELECT|create|alter|insert|select)\b` +
	`|^#(?:include|define|if|ifdef|ifndef|pragma|import)\b|^@[A-Za-z_]|^\[|^#{1,6}\s|^[A-Za-z_][\w.-]*:(?:\s|$)`)

// lineStarts returns the byte offset of every line of text.
func lineStarts(text string) []int {
	starts := make([]int, 1, strings.Count(text, "\n")+1)
	for i := 0; ; {
		j := strings.IndexByte(text[i:], '\n')
		if j < 0 {
			return starts
		}
		i += j + 1
		starts = append(starts, i)
	}
}

func multiLineKind(k Kind) bool { return k == String || k == Comment || k == Invalid || k == Escape }

// Retokenize re-lexes the lines [from, to] of text, whose other lines are
// still described by old (old must have one entry per line of text).
//
// Regex lexers have no restartable state, so lexing restarts at a line
// assumed to begin in the root state: a line starting in column 0 whose
// nearest non-blank predecessor does not end inside a string or comment. The
// assumption is verified: the unchanged lines between the restart point and
// the edit must lex exactly as cached, otherwise an earlier candidate is
// tried. Lexing stops at the first such top-level line after the edit where
// the result agrees with old again. Most edits therefore re-lex a handful of
// lines instead of the whole file. The result can still differ from a
// complete lex when an edit changes how earlier lines lex (typing "*/" that
// closes a comment opened lines above), so callers re-lex completely when
// the user pauses.
func Retokenize(ctx context.Context, lx chroma.Lexer, text string, old [][]Span, from, to int) (lines [][]Span, err error) {
	defer func() {
		if r := recover(); r != nil {
			lines, err = nil, errors.New("lexer panic")
		}
	}()
	starts := lineStarts(text)
	n := len(starts)
	if len(old) != n || lx == nil {
		return Tokenize(ctx, lx, text)
	}
	from = max(0, min(from, n-1))
	to = max(from, min(to, n-1))
	// Text after an unterminated construct can complete it, which changes
	// how the earlier lines lex: restart before the first invalid token.
	for i := 0; i < from; i++ {
		if slices.ContainsFunc(old[i], func(sp Span) bool { return sp.Kind == Invalid }) {
			from = i
			break
		}
	}
	lineAt := func(i int) string {
		end := len(text)
		if i+1 < n {
			end = starts[i+1] - 1
		}
		return text[starts[i]:end]
	}
	blank := func(i int) bool { return strings.TrimSpace(lineAt(i)) == "" }
	// topLevel reports whether line i looks like it starts in the root state
	// according to spans. Blank lines carry no spans, so they are skipped.
	topLevel := func(i int, spans func(int) []Span) bool {
		if i == 0 {
			return true
		}
		l := lineAt(i)
		if l == "" || l[0] == ' ' || l[0] == '\t' {
			return false
		}
		j := i - 1
		for j > 0 && blank(j) && i-j < 64 {
			j--
		}
		if blank(j) && j > 0 {
			return false
		}
		prev := spans(j)
		return len(prev) == 0 || !multiLineKind(prev[len(prev)-1].Kind)
	}
	oldSpans := func(i int) []Span { return old[i] }
	restartable := func(i int) bool { return i == 0 || (topLevel(i, oldSpans) && declLine.MatchString(lineAt(i))) }

	// Lexers look ahead across line breaks (e.g. `name(?=\s*\()`, where \s*
	// also spans blank lines), so the nearest non-blank line before the edit
	// may lex differently too: it is re-lexed but not used for verification.
	near := max(0, from-1)
	for near > 0 && blank(near) {
		near--
	}
	// A restart line in the wrong state can lex a line or two exactly like
	// the cache by coincidence; demand a few verified lines.
	const maxBack, minVerified = 5000, 3
	nonBlank := 0 // non-blank lines in [start, near)
	start := near
	for {
		for start > 0 && near-start < maxBack && !restartable(start) {
			start--
			if !blank(start) {
				nonBlank++
			}
		}
		if start == 0 || near-start >= maxBack {
			return Tokenize(ctx, lx, text)
		}
		if nonBlank >= minVerified {
			fresh, stop, ok, err := relex(ctx, lx, text, starts, old, start, near, to, blank, topLevel)
			if err != nil {
				return nil, err
			}
			if ok {
				out := make([][]Span, 0, n)
				out = append(out, old[:start]...)
				out = append(out, fresh...)
				out = append(out, old[stop:]...)
				return out, nil
			}
		}
		start--
		if !blank(start) {
			nonBlank++
		}
	}
}

// relex lexes text from line start, checking that lines [start, near) match
// old. It returns the spans of lines [start, stop) and stop, the line where
// the result re-synchronized with old (n when it did not).
func relex(ctx context.Context, lx chroma.Lexer, text string, starts []int, old [][]Span, start, near, to int,
	blank func(int) bool, topLevel func(int, func(int) []Span) bool) (fresh [][]Span, stop int, ok bool, err error) {
	n := len(starts)
	it, err := lx.Tokenise(nil, text[starts[start]:])
	if err != nil {
		return nil, 0, false, err
	}
	fresh = make([][]Span, 1, to-start+16)
	oldSpans := func(i int) []Span { return old[i] }
	newSpans := func(i int) []Span {
		if i >= start && i-start < len(fresh) {
			return fresh[i-start]
		}
		return old[i]
	}
	line, col, count := start, 0, 0
	for tok := it(); tok != chroma.EOF; tok = it() {
		count++
		if count&1023 == 0 && ctx != nil && ctx.Err() != nil {
			return nil, 0, false, ErrCanceled
		}
		kind := KindOf(tok.Type)
		v := tok.Value
		for len(v) > 0 {
			nl := strings.IndexByte(v, '\n')
			seg := v
			if nl >= 0 {
				seg = v[:nl]
			}
			if len(seg) > 0 && kind != None {
				ls := fresh[line-start]
				end := int32(col + len(seg))
				if k := len(ls); k > 0 && ls[k-1].Kind == kind && ls[k-1].End == int32(col) {
					ls[k-1].End = end
				} else {
					ls = append(ls, Span{Start: int32(col), End: end, Kind: kind})
				}
				fresh[line-start] = ls
			}
			col += len(seg)
			if nl < 0 {
				break
			}
			// Line `line` is complete.
			if line < near && !slices.Equal(fresh[line-start], old[line]) {
				return nil, 0, false, nil // wrong restart state
			}
			line++
			col = 0
			v = v[nl+1:]
			if line >= n {
				return fresh, n, true, nil
			}
			fresh = append(fresh, nil)
			// Re-synchronized: the previous line matches the cache and this
			// line starts at top level, so the lexer is back in its root state.
			if line-1 > to && !blank(line-1) && topLevel(line, oldSpans) && topLevel(line, newSpans) &&
				slices.Equal(fresh[line-1-start], old[line-1]) {
				return fresh[:line-start], line, true, nil
			}
		}
	}
	fresh = append(fresh, make([][]Span, max(0, n-start-len(fresh)))...)
	return fresh[:n-start], n, true, nil
}
