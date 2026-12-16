package textref

import "strings"

// An expression is read as items (separated by delimiters such as "," and
// "="), each a run of units joined by binary operators; a unit is an
// operand with its member accesses, calls and indexes: a.b(c)[0].

type unit struct {
	pre   int // its first token, with prefix operators such as "!" or "-"
	first int // its first token without them ("new" stays)
	last  int
	stops []int // tokens it can end at and still be an expression
}

type item struct{ units []unit }

func (it item) first() int { return it.units[0].pre }
func (it item) last() int  { return it.units[len(it.units)-1].last }

var binOps = map[string]bool{"+": true, "-": true, "*": true, "/": true, "%": true, "**": true, "==": true, "!=": true,
	"===": true, "!==": true, "<": true, ">": true, "<=": true, ">=": true, "&&": true, "||": true, "??": true,
	"&": true, "|": true, "^": true, "<<": true, ">>": true, "..": true, "<=>": true, "//": true, "..<": true}

var binWords = map[string]bool{"and": true, "or": true, "instanceof": true, "in": true, "is": true, "as": true, "not": true}

var prefixOps = map[string]bool{"!": true, "-": true, "+": true, "~": true, "not": true, "await": true, "typeof": true,
	"*": true, "&": true, "...": true, "++": true, "--": true, "void": true, "delete": true}

var literals = map[string]bool{"true": true, "false": true, "null": true, "nil": true, "None": true, "True": true,
	"False": true, "undefined": true, "this": true, "self": true, "super": true, "Self": true, "$this": true}

var connectors = map[string]bool{".": true, "?.": true, "->": true, "::": true, "!.": true}

var assignOps = map[string]bool{"=": true, "+=": true, "-=": true, "*=": true, "/=": true, "%=": true, "&=": true,
	"|=": true, "^=": true, "<<=": true, ">>=": true, "**=": true, "//=": true, ":=": true, "??=": true, "||=": true, "&&=": true, ">>>=": true}

// primary reports whether token i can start an operand.
func (f *File) primary(i int) bool {
	if i < 0 || i >= len(f.toks) {
		return false
	}
	switch f.toks[i].k {
	case tNum, tStr:
		return true
	case tIdent:
		s := f.t(i)
		return !f.P.reserved(s) || literals[s] || s == "new" || s == "$this"
	}
	s := f.t(i)
	return s == "(" || s == "[" || s == "{" && f.opens[i] == nil
}

// items reads tokens lo to hi as items.
func (f *File) items(lo, hi int) []item {
	var out []item
	var cur item
	flush := func() {
		if len(cur.units) > 0 {
			out = append(out, cur)
		}
		cur = item{}
	}
	expecting := true
	for k := lo; k <= hi; {
		s := f.t(k)
		if !expecting {
			if f.toks[k].k == tPunct && binOps[s] || f.toks[k].k == tIdent && binWords[s] {
				expecting = true
				k++
				continue
			}
			flush()
			expecting = true
			if !f.primary(k) {
				k++
			}
			continue
		}
		pre := k
		for k <= hi && (f.toks[k].k == tPunct && prefixOps[s] || f.toks[k].k == tIdent && prefixOps[s]) {
			k++
			s = f.t(k)
		}
		if k > hi || !f.primary(k) {
			flush()
			k++
			continue
		}
		u := unit{pre: pre, first: k}
		if f.is(k, "new") {
			k++
			for k <= hi && (f.ident(k) || connectors[f.t(k)]) && !f.is(k+1, "(") {
				k++
			}
		}
		if b := f.t(k); b == "(" || b == "[" || b == "{" {
			if m := f.match(k); m > k {
				k = m
			}
		}
		u.stops = append(u.stops, k)
		for {
			n := k + 1
			if n > hi {
				break
			}
			ns := f.t(n)
			switch {
			case connectors[ns] && (f.ident(n+1) || f.is(n+1, "(")) && n+1 <= hi:
				k = n + 1
				if f.is(k, "(") {
					k = f.match(k)
				}
			case (ns == "(" || ns == "[") && !f.toks[n].nl:
				m := f.match(n)
				if m < 0 || m > hi {
					k = hi
				} else {
					k = m
				}
			case ns == "{" && f.opens[n] == nil && f.toks[k].k == tIdent && !f.toks[n].nl && f.P.ID != "Python":
				k = f.match(n)
			case ns == "!" && (f.is(n+1, "(", "[", "{") || f.P.ID == "Kotlin" && f.is(n+1, "!")):
				k = n
				if f.is(n+1, "!") {
					k = n + 1
				}
				continue
			case ns == "?" && f.P.ID == "Rust":
				k = n
			default:
				goto done
			}
			if k < 0 {
				k = hi
				goto done
			}
			if !f.is(k+1, "(") || f.toks[k].k != tIdent {
				u.stops = append(u.stops, k)
			}
		}
	done:
		if len(u.stops) == 0 || u.stops[len(u.stops)-1] != k {
			u.stops = append(u.stops, k)
		}
		u.last = k
		cur.units = append(cur.units, u)
		expecting = false
		k++
	}
	flush()
	return out
}

// group is the innermost bracket pair within lo..hi around token i: its
// tokens, or lo-1 and hi+1 when there is none.
func (f *File) group(lo, hi, i int) (int, int) {
	var stack []int
	for k := lo; k < i && k <= hi; k++ {
		if b := f.opens[k]; b != nil {
			if b.close < i {
				k = b.close
				continue
			}
			stack = stack[:0]
			continue
		}
		switch f.t(k) {
		case "(", "[", "{":
			stack = append(stack, k)
		case ")", "]", "}":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	if len(stack) == 0 {
		return lo - 1, hi + 1
	}
	o := stack[len(stack)-1]
	c := f.match(o)
	if c < 0 || c > hi {
		c = hi + 1
	}
	return o, c
}

// exprSpan is an expression: tokens first to last.
type exprSpan struct{ first, last int }

// expressions lists the expressions around token i of statement s,
// innermost first.
func (f *File) expressions(s stmt, i int) []exprSpan {
	var out []exprSpan
	seen := map[exprSpan]bool{}
	addSpan := func(a, b int) {
		e := exprSpan{a, b}
		if a > b || seen[e] || f.partial(a) || f.partial(b) || f.lhs(a, b) || f.condParens(a, b) || f.callParens(a, b) || f.declaresIn(a, b) || a == b && f.toks[a].k == tIdent && f.P.reserved(f.t(a)) && !literals[f.t(a)] {
			return
		}
		if a == b && (f.is(a, "this", "self", "$this", "super")) {
			return
		}
		seen[e] = true
		out = append(out, e)
	}
	lo, hi := s.first, s.last
	need := i
	for {
		o, c := f.group(lo, hi, i)
		for _, it := range f.items(o+1, c-1) {
			if it.first() > need || it.last() < need {
				continue
			}
			for _, u := range it.units {
				if u.pre > need || u.last < need {
					continue
				}
				for _, st := range u.stops {
					if st >= need {
						addSpan(u.first, st)
					}
				}
				if u.pre < u.first {
					addSpan(u.pre, u.last)
				}
			}
			if len(it.units) > 1 {
				addSpan(it.first(), it.last())
			}
		}
		if o < lo {
			break
		}
		i, need = o, c
		if need > hi {
			need = hi
		}
	}
	return out
}

var condWords = map[string]bool{"if": true, "while": true, "for": true, "switch": true, "catch": true, "with": true,
	"elif": true, "foreach": true, "using": true, "lock": true, "synchronized": true, "when": true, "until": true, "unless": true}

// condParens reports whether tokens a..b are the parentheses of a
// statement's condition: (x) in if (x).
func (f *File) condParens(a, b int) bool {
	return f.is(a, "(") && f.match(a) == b && condWords[f.t(a-1)]
}

// partial reports whether token k is a piece of a string or a heredoc's
// marker rather than a whole value: "#{ of "#{name}!".
func (f *File) partial(k int) bool {
	t := f.t(k)
	switch {
	case f.toks[k].k == tStr:
		if strings.HasSuffix(t, "#{") || strings.HasSuffix(t, "${") || strings.HasPrefix(t, "}") {
			return true
		}
		q := t[0]
		if q == '"' || q == '\'' || q == '`' {
			return len(t) < 2 || t[len(t)-1] != q
		}
	case f.P.ID == "Ruby" && f.is(k-1, "<<") && (f.is(k, "~", "-") || f.ident(k) && strings.ToUpper(t) == t):
		return true
	case f.P.ID == "Ruby" && f.is(k, "~", "-") && f.is(k-1, "<<"):
		return true
	}
	return false
}

// callParens reports whether tokens a..b are a call's argument list: (x, y)
// of f(x, y).
func (f *File) callParens(a, b int) bool {
	if !f.is(a, "(") || f.match(a) != b || f.toks[a].nl {
		return false
	}
	return f.ident(a-1) && !f.P.reserved(f.t(a-1)) || f.is(a-1, ")", "]", ">")
}

// declaresIn reports whether tokens a..b declare a name: the i in of a
// for loop's i in list, or a destructured { a, b } = value.
func (f *File) declaresIn(a, b int) bool {
	for k := a; k <= b; k++ {
		if f.name(k) && (f.forVar(k) || f.patternDecl(k)) {
			return true
		}
	}
	return false
}

// patternDecl reports whether the name at k is declared by a pattern:
// const { name } = value or let [name] = list.
func (f *File) patternDecl(k int) bool {
	depth := 0
	for j := k - 1; j >= 0 && j >= k-64; j-- {
		switch f.t(j) {
		case "}", "]", ")":
			depth++
		case "{", "[", "(":
			if depth == 0 {
				return f.t(j) != "(" && f.P.has(f.P.DeclKeys, f.t(j-1))
			}
			depth--
		case ";":
			return false
		}
	}
	return false
}

// lhs reports whether tokens a to b are what an assignment or declaration
// assigns to.
func (f *File) lhs(a, b int) bool {
	n := f.t(b + 1)
	if assignOps[n] && !f.inArgs(a) || n == "++" || n == "--" {
		return true
	}
	if a == b && f.toks[a].k == tIdent && f.declaredAt(a) {
		return true
	}
	return false
}

// inArgs reports whether token i is in parentheses within its statement
// (where "=" may be a named argument or a default).
func (f *File) inArgs(i int) bool {
	depth := 0
	for k := i - 1; k >= 0; k-- {
		switch f.t(k) {
		case ")", "]":
			depth++
		case "(", "[":
			if depth == 0 {
				return true
			}
			depth--
		case ";", "{", "}":
			if depth == 0 {
				return false
			}
		}
		if f.toks[k].nl && depth == 0 {
			return false
		}
	}
	return false
}

// declaredAt reports whether identifier token i is being declared there.
func (f *File) declaredAt(i int) bool {
	p := f.P
	prev := f.t(i - 1)
	if p.has(p.DeclKeys, prev) || prev == "mut" || p.has(p.FuncKeys, prev) || p.has(p.ClassKeys, prev) {
		return true
	}
	// "Type name =" in typed languages.
	if p.Params == TypeName && f.ident(i-1) && !p.reserved(prev) && f.is(i+1, "=", ";", ",", ":", ")") {
		return true
	}
	if p.Params == TypeName && f.is(i-1, ">", "]", "*", "&", "?") && f.is(i+1, "=", ";") {
		return true
	}
	return false
}

// exprText is tokens a to b as written.
func (f *File) exprText(a, b int) string { return f.Src[f.toks[a].s:f.toks[b].e] }

// sameTokens reports whether tokens a..b and c..d read the same.
func (f *File) sameTokens(a, b int, g *File, c, d int) bool {
	if b-a != d-c {
		return false
	}
	for k := 0; k <= b-a; k++ {
		if f.t(a+k) != g.t(c+k) {
			return false
		}
	}
	return true
}

// isExpr reports whether tokens a to b are one whole expression.
func (f *File) isExpr(a, b int) bool {
	if f.condParens(a, b) || f.callParens(a, b) || f.declaresIn(a, b) {
		return false
	}
	its := f.items(a, b)
	if len(its) != 1 || its[0].first() != a || its[0].last() != b {
		return false
	}
	if f.toks[b].k == tIdent && f.is(b+1, "(") && !f.toks[b+1].nl {
		return false
	}
	return !connectors[f.t(a-1)] || f.toks[a].k != tIdent
}

// suggest proposes a variable name for tokens a to b.
func (f *File) suggest(a, b int) string {
	p := f.P
	word := ""
	k := b
	if f.is(k, ")") {
		if m := f.matchBack(k); m > a && f.toks[m-1].k == tIdent {
			k = m - 1
		}
	}
	if f.is(k, "]") {
		if m := f.matchBack(k); m > a && f.toks[m-1].k == tIdent {
			word = singular(f.t(m - 1))
		}
	}
	if word == "" && f.toks[k].k == tIdent && !p.reserved(f.t(k)) {
		word = f.t(k)
	}
	if f.is(a, "new") && f.ident(a+1) {
		word = f.t(a + 1)
	}
	if word == "" && f.toks[b].k == tStr {
		word = "text"
	}
	ws := splitWords(word)
	if len(ws) > 1 && (strings.EqualFold(ws[0], "get") || strings.EqualFold(ws[0], "to") || strings.EqualFold(ws[0], "as")) {
		ws = ws[1:]
	}
	if len(ws) == 0 {
		ws = []string{"value"}
	}
	name := p.caseName(ws)
	if p.reserved(strings.TrimPrefix(name, p.Sigil)) {
		name = p.caseName(append(ws, "value"))
	}
	return name
}

func singular(s string) string {
	switch {
	case strings.HasSuffix(s, "ies") && len(s) > 4:
		return s[:len(s)-3] + "y"
	case strings.HasSuffix(s, "s") && !strings.HasSuffix(s, "ss") && len(s) > 3:
		return s[:len(s)-1]
	}
	return s
}

// names lists the identifiers used in tokens a to b (not member names).
func (f *File) names(a, b int) map[string]bool {
	out := map[string]bool{}
	for k := a; k <= b; k++ {
		if f.name(k) && !connectors[f.t(k-1)] {
			out[f.t(k)] = true
		}
	}
	return out
}

// assigns reports whether token i (a name) is assigned to there.
func (f *File) assigns(i int) bool {
	if connectors[f.t(i-1)] {
		return false
	}
	n := f.t(i + 1)
	return assignOps[n] && !(n == "=" && f.inArgs(i)) && !f.declaredAt(i) || n == "++" || n == "--" || f.is(i-1, "++", "--")
}

// unique makes name unused in tokens lo to hi by adding a number.
func (f *File) unique(name string, lo, hi int) string {
	used := map[string]bool{}
	for k := lo; k <= hi && k < len(f.toks); k++ {
		if f.toks[k].k == tIdent && !connectors[f.t(k-1)] {
			used[f.t(k)] = true
		}
	}
	if !used[name] {
		return name
	}
	for n := 2; ; n++ {
		c := name + itoa(n)
		if !used[c] {
			return c
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}
