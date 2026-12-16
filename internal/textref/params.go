package textref

import "strings"

// param is a parameter as declared.
type param struct {
	name     string
	nameTok  int
	label    string // Swift's argument label, when it differs; "_" for none
	typ      string
	def      string // its default value
	first    int    // its tokens
	last     int
	variadic bool
	self     bool // Rust's self, or Python's self or cls in a method
	pattern  bool // a destructuring pattern rather than a name
}

// split cuts tokens lo..hi at the commas outside brackets.
func (f *File) split(lo, hi int) [][2]int {
	var out [][2]int
	if lo > hi {
		return out
	}
	depth, start := 0, lo
	for k := lo; k <= hi; k++ {
		switch f.t(k) {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case "<":
			if f.P.Params != NameOnly && f.ident(k-1) {
				depth++
			}
		case ">":
			if f.P.Params != NameOnly && depth > 0 {
				depth--
			}
		case ",":
			if depth == 0 {
				out = append(out, [2]int{start, k - 1})
				start = k + 1
			}
		}
	}
	if start <= hi {
		out = append(out, [2]int{start, hi})
	}
	return out
}

// find returns the first token of lo..hi with text s outside brackets, or -1.
func (f *File) find(lo, hi int, s string) int {
	depth := 0
	for k := lo; k <= hi; k++ {
		switch f.t(k) {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case s:
			if depth == 0 {
				return k
			}
		}
	}
	return -1
}

// params reads the parameter list of a function block.
func (f *File) params(b *block) []param {
	if b.lp < 0 {
		return nil
	}
	lo, hi := b.lp+1, b.rp-1
	if !f.is(b.lp, "(") { // Ruby: def name a, b
		lo, hi = b.lp+1, b.rp-1
	}
	var out []param
	inClass := f.classOf(b) != nil
	for n, r := range f.split(lo, hi) {
		p := param{first: r[0], last: r[1], nameTok: -1}
		head := r[1]
		if eq := f.find(r[0], r[1], "="); eq >= 0 {
			p.def = f.span(eq+1, r[1])
			head = eq - 1
		}
		for k := r[0]; k <= head; k++ {
			if f.is(k, "...", "vararg", "params") || (f.is(k, "*", "**", "&") && k == r[0] && f.P.Params == NameOnly) {
				p.variadic = true
			}
			if f.is(k, "{", "[") || f.is(k, "(") && f.P.Params == NameOnly {
				p.pattern = true
			}
		}
		colon := f.find(r[0], head, ":")
		switch {
		case f.P.ID == "Rust" && f.find(r[0], head, "self") >= 0 && n == 0:
			p.self, p.name = true, "self"
		case colon >= 0 && (f.P.Params == NameColonType || f.P.ID == "Python"):
			var ids []int
			for k := r[0]; k < colon; k++ {
				if f.ident(k) && !f.is(k, "mut", "inout", "var", "val", "let") || f.is(k, "_") {
					ids = append(ids, k)
				}
			}
			if len(ids) > 0 {
				p.nameTok = ids[len(ids)-1]
				if len(ids) > 1 {
					p.label = f.t(ids[0])
				}
			}
			p.typ = strings.TrimSpace(f.span(colon+1, head))
		case f.P.Params == TypeName && f.P.ID != "PHP":
			last := -1
			for k := r[0]; k <= head; k++ {
				if f.ident(k) && !f.is(k-1, "@") {
					last = k
				}
			}
			if last >= 0 {
				p.nameTok = last
				t := strings.TrimSpace(f.Src[f.toks[r[0]].s:f.toks[last].s])
				if last < head {
					t += f.span(last+1, head)
				}
				p.typ = strings.TrimSpace(t)
			}
		default:
			for k := r[0]; k <= head; k++ {
				if f.ident(k) && (f.P.Sigil == "" || strings.HasPrefix(f.t(k), f.P.Sigil)) {
					p.nameTok = k
					if f.P.ID == "PHP" && k > r[0] {
						p.typ = strings.TrimSpace(f.Src[f.toks[r[0]].s:f.toks[k].s])
					}
					break
				}
			}
			if f.P.ID == "Ruby" && p.nameTok >= 0 && f.is(p.nameTok+1, ":") {
				p.label = f.t(p.nameTok) // a keyword argument
				if p.nameTok+1 < r[1] {
					p.def = f.span(p.nameTok+2, r[1])
				}
			}
		}
		if p.nameTok >= 0 {
			p.name = f.t(p.nameTok)
		}
		if n == 0 && inClass && (f.P.ID == "Python") && (p.name == "self" || p.name == "cls") {
			p.self = true
		}
		out = append(out, p)
	}
	return out
}

// arg is an argument of a call.
type arg struct {
	first, last int // its tokens, the label's included
	label       string
	value       [2]int // the value's tokens
}

// args reads the arguments between parentheses lp and rp.
func (f *File) args(lp, rp int) []arg {
	var out []arg
	for _, r := range f.split(lp+1, rp-1) {
		a := arg{first: r[0], last: r[1], value: r}
		if f.ident(r[0]) && r[0] < r[1] {
			switch {
			case f.is(r[0]+1, ":") && f.P.ID != "Python" && f.P.ID != "TypeScript":
				a.label, a.value = f.t(r[0]), [2]int{r[0] + 2, r[1]}
			case f.is(r[0]+1, "=") && (f.P.ID == "Python" || f.P.ID == "Kotlin" || f.P.ID == "Scala"):
				a.label, a.value = f.t(r[0]), [2]int{r[0] + 2, r[1]}
			}
		}
		out = append(out, a)
	}
	return out
}

func (f *File) argText(a arg) string {
	if a.value[0] > a.value[1] {
		return ""
	}
	return f.span(a.value[0], a.value[1])
}
