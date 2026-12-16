// Package textref refactors code in languages the editor has no type
// checker for, from their text: a profile per language says how variables
// and functions are declared, how blocks are delimited and how parameters
// are written, and the syntax highlighter's tokens tell code apart from
// strings and comments. The results are good guesses, not proofs: callers
// say so to the user.
package textref

import "strings"

// BlockStyle is how a language delimits blocks.
type BlockStyle int

const (
	Braces     BlockStyle = iota // { ... }
	Indent                       // a line ending in ":" and the more indented lines after it
	KeywordEnd                   // def ... end
)

// ParamStyle is how a language writes a parameter.
type ParamStyle int

const (
	NameOnly      ParamStyle = iota // a, b
	NameColonType                   // a: int
	TypeName                        // int a
)

// Profile is what the refactorings need to know about a language.
type Profile struct {
	ID       string // the syntax package's language ID
	Name     string
	Blocks   BlockStyle
	Semi     bool // statements end with ";"
	Params   ParamStyle
	Snake    bool   // names_like_this rather than namesLikeThis
	Sigil    string // the prefix of variable names: "$" in PHP
	Extra    string // other characters that can start a name: "$" in JavaScript, "@" in Ruby
	Self     string // the receiver: "this", "self", "$this"; "" when there is none
	SelfCall string // how a method is called on its receiver: "this.", "self.", "$this->"; "" when implicit
	VarDecl  string // a variable declaration, with the name and the value: "const %s = %s"
	Unknown  string // the type written when it isn't known; "" for languages without types
	Void     string // the result type of a function that returns nothing; "" when it is omitted
	Tuple    string // how several values are returned and received: "array", "tuple", "pair", ""
	Labels   bool   // arguments are labelled (Swift)
	Loose    bool   // Unknown compiles (any, auto, dynamic), so a guessed type is no problem
	Indent   string // one level of indentation, when the file doesn't say

	FuncKeys  []string // words that start a function declaration
	DeclKeys  []string // words that start a variable declaration
	ClassKeys []string // words that start a class-like declaration
	Control   []string // words that start statements that aren't declarations
	Words     []string // other reserved words
	Ends      []string // keyword-end languages: words that open a block closed by "end"
}

var profiles = map[string]*Profile{}

func init() {
	cControl := []string{"if", "else", "for", "while", "do", "switch", "case", "default", "return", "break", "continue", "goto", "sizeof", "catch", "try", "finally", "throw", "new", "delete", "typeof", "instanceof", "in", "of", "await", "yield", "with", "foreach", "lock", "using", "when", "is", "as", "match", "loop", "where", "unsafe", "move", "guard", "defer", "repeat", "elif", "elsif", "unless", "until", "then", "begin", "rescue", "ensure", "end", "not", "and", "or", "pass", "lambda", "except", "raise", "assert", "del", "global", "nonlocal", "from", "import", "package", "synchronized", "throws", "extends", "implements", "super", "true", "false", "null", "nil", "None", "True", "False", "undefined", "void", "static", "public", "private", "protected", "internal", "final", "const", "let", "var", "val", "def", "fn", "fun", "func", "function", "class", "struct", "enum", "interface", "trait", "impl", "mod", "pub", "self", "this", "Self", "override", "abstract", "virtual", "async", "export", "default", "readonly", "inline", "extern", "auto", "register", "volatile", "mut", "ref", "out", "params", "object", "companion", "data", "sealed", "open", "lateinit", "local", "my", "our", "sub", "echo", "print", "require", "include", "namespace", "use", "type", "typedef", "template", "typename", "operator", "friend", "explicit", "noexcept", "constexpr", "dyn", "crate", "extension", "protocol", "init", "deinit", "inout", "where", "some", "any", "Any"}
	add := func(p *Profile) {
		if p.Indent == "" {
			p.Indent = "    "
		}
		profiles[p.ID] = p
	}
	js := func(id, name string, typed bool) *Profile {
		p := &Profile{ID: id, Name: name, Blocks: Braces, Semi: true, Params: NameOnly, Self: "this", SelfCall: "this.",
			VarDecl: "const %s = %s", Tuple: "array", Indent: "  ",
			FuncKeys: []string{"function"}, DeclKeys: []string{"const", "let", "var"}, ClassKeys: []string{"class"},
			Control: cControl}
		p.Extra = "$#" // # starts a private name: this.#count
		if typed {
			p.Params, p.Unknown, p.Loose = NameColonType, "any", true
			p.ClassKeys = []string{"class", "interface", "enum", "namespace"}
		}
		return p
	}
	add(js("JavaScript", "JavaScript", false))
	add(js("react", "JSX", false))
	add(js("TypeScript", "TypeScript", true))
	add(js("TSX", "TSX", true))
	add(&Profile{ID: "Python", Name: "Python", Blocks: Indent, Params: NameOnly, Snake: true, Self: "self", SelfCall: "self.",
		VarDecl: "%s = %s", Tuple: "tuple", FuncKeys: []string{"def"}, ClassKeys: []string{"class"}, Control: cControl})
	add(&Profile{ID: "Ruby", Name: "Ruby", Blocks: KeywordEnd, Params: NameOnly, Snake: true, Self: "self", SelfCall: "",
		VarDecl: "%s = %s", Tuple: "array", Indent: "  ", Extra: "@$", FuncKeys: []string{"def"}, ClassKeys: []string{"class", "module"},
		Control: cControl, Ends: []string{"def", "class", "module", "begin", "case", "do", "if", "unless", "while", "until", "for"}})
	add(&Profile{ID: "Lua", Name: "Lua", Blocks: KeywordEnd, Params: NameOnly, Self: "self", SelfCall: "self:",
		VarDecl: "local %s = %s", Tuple: "multi", FuncKeys: []string{"function"}, DeclKeys: []string{"local"},
		Control: cControl, Ends: []string{"function", "do", "if"}})
	add(&Profile{ID: "Rust", Name: "Rust", Blocks: Braces, Semi: true, Params: NameColonType, Snake: true, Self: "self", SelfCall: "self.",
		VarDecl: "let %s = %s", Unknown: "_", Tuple: "tuple", FuncKeys: []string{"fn"}, DeclKeys: []string{"let"},
		ClassKeys: []string{"impl", "struct", "enum", "trait", "mod"}, Control: cControl})
	add(&Profile{ID: "C", Name: "C", Blocks: Braces, Semi: true, Params: TypeName, VarDecl: "__auto_type %s = %s", Unknown: "int", Void: "void",
		ClassKeys: []string{"struct", "union", "enum"}, Control: cControl})
	add(&Profile{ID: "C++", Name: "C++", Blocks: Braces, Semi: true, Params: TypeName, Self: "this", VarDecl: "auto %s = %s", Unknown: "auto", Loose: true,
		Void: "void", Tuple: "cpptuple", DeclKeys: []string{"auto"}, ClassKeys: []string{"class", "struct", "union", "enum", "namespace"}, Control: cControl})
	add(&Profile{ID: "Java", Name: "Java", Blocks: Braces, Semi: true, Params: TypeName, Self: "this", VarDecl: "var %s = %s", Unknown: "Object",
		Void: "void", DeclKeys: []string{"var", "final"}, ClassKeys: []string{"class", "interface", "enum", "record"}, Control: cControl})
	add(&Profile{ID: "C#", Name: "C#", Blocks: Braces, Semi: true, Params: TypeName, Self: "this", VarDecl: "var %s = %s", Unknown: "object",
		Void: "void", Tuple: "cstuple", DeclKeys: []string{"var"}, ClassKeys: []string{"class", "interface", "enum", "struct", "record", "namespace"}, Control: cControl})
	add(&Profile{ID: "Kotlin", Name: "Kotlin", Blocks: Braces, Params: NameColonType, Self: "this", VarDecl: "val %s = %s", Unknown: "Any",
		Tuple: "pair", FuncKeys: []string{"fun"}, DeclKeys: []string{"val", "var"}, ClassKeys: []string{"class", "interface", "object", "enum"}, Control: cControl})
	add(&Profile{ID: "Swift", Name: "Swift", Blocks: Braces, Params: NameColonType, Self: "self", VarDecl: "let %s = %s", Unknown: "Any",
		Tuple: "tuple", Labels: true, FuncKeys: []string{"func"}, DeclKeys: []string{"let", "var"},
		ClassKeys: []string{"class", "struct", "enum", "protocol", "extension", "actor"}, Control: cControl})
	add(&Profile{ID: "Scala", Name: "Scala", Blocks: Braces, Params: NameColonType, Self: "this", VarDecl: "val %s = %s", Unknown: "Any",
		Tuple: "tuple", FuncKeys: []string{"def"}, DeclKeys: []string{"val", "var"}, ClassKeys: []string{"class", "object", "trait"}, Control: cControl})
	add(&Profile{ID: "Dart", Name: "Dart", Blocks: Braces, Semi: true, Params: TypeName, Self: "this", VarDecl: "final %s = %s", Unknown: "dynamic", Loose: true, Extra: "$",
		Void: "void", Tuple: "record", DeclKeys: []string{"var", "final"}, ClassKeys: []string{"class", "mixin", "enum", "extension"}, Control: cControl})
	add(&Profile{ID: "PHP", Name: "PHP", Blocks: Braces, Semi: true, Params: NameOnly, Sigil: "$", Self: "$this", SelfCall: "$this->",
		VarDecl: "%s = %s", Tuple: "array", FuncKeys: []string{"function"}, ClassKeys: []string{"class", "interface", "trait", "enum"}, Control: cControl})
	add(&Profile{ID: "Groovy", Name: "Groovy", Blocks: Braces, Params: NameOnly, Self: "this", Extra: "$", VarDecl: "def %s = %s",
		FuncKeys: []string{"def"}, DeclKeys: []string{"def"}, ClassKeys: []string{"class", "interface", "enum", "trait"}, Control: cControl})
}

// ProfileFor returns the profile of the language with the syntax package's
// ID, or nil when there is none.
func ProfileFor(id string) *Profile { return profiles[id] }

// Supported reports whether text refactorings know the language.
func Supported(id string) bool { return profiles[id] != nil }

// SameLanguage reports whether files of languages a and b can call each
// other: JavaScript and TypeScript in any form, or the same language.
func SameLanguage(a, b string) bool {
	family := func(id string) string {
		switch id {
		case "JavaScript", "react", "TypeScript", "TSX":
			return "js"
		case "C", "C++":
			return "c"
		}
		return id
	}
	return family(a) == family(b)
}

func (p *Profile) has(list []string, w string) bool {
	for _, x := range list {
		if x == w {
			return true
		}
	}
	return false
}

// reserved reports whether w is a keyword rather than a name.
func (p *Profile) reserved(w string) bool {
	return p.has(p.Control, w) || p.has(p.FuncKeys, w) || p.has(p.DeclKeys, w) || p.has(p.ClassKeys, w) || p.has(p.Words, w)
}

// identStart reports whether b can start a name.
func (p *Profile) identStart(b byte) bool {
	return b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= 0x80 || strings.IndexByte(p.Sigil+p.Extra, b) >= 0
}

func (p *Profile) identPart(b byte) bool {
	return p.identStart(b) || b >= '0' && b <= '9'
}

// caseName writes words as the language names variables.
func (p *Profile) caseName(words []string) string {
	if len(words) == 0 {
		return ""
	}
	if p.Snake {
		return p.Sigil + strings.ToLower(strings.Join(words, "_"))
	}
	out := strings.ToLower(words[0])
	for _, w := range words[1:] {
		out += strings.ToUpper(w[:1]) + strings.ToLower(w[1:])
	}
	return p.Sigil + out
}

// splitWords splits a name into its words: "getHTTPClient" → get, HTTP, Client.
func splitWords(s string) []string {
	s = strings.TrimLeft(s, "$@_")
	var out []string
	cur := ""
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '_' || c == '-':
			if cur != "" {
				out = append(out, cur)
			}
			cur = ""
			continue
		case c >= 'A' && c <= 'Z':
			if cur != "" {
				last := cur[len(cur)-1]
				next := byte(0)
				if i+1 < len(s) {
					next = s[i+1]
				}
				if !(last >= 'A' && last <= 'Z') || next >= 'a' && next <= 'z' {
					out = append(out, cur)
					cur = ""
				}
			}
		}
		cur += string(c)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}
