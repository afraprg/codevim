package complete

import "strings"

// keywords lists, per language (by lexer name, lower case), the reserved
// words and the most common built-in names. Identifiers from the text cover
// everything else.
var keywords = map[string]string{
	"go": `break case chan const continue default defer else fallthrough for func go goto if
		import interface map package range return select struct switch type var`,
	"python": `False None True and as assert async await break class continue def del elif else
		except finally for from global if import in is lambda nonlocal not or pass raise return
		try while with yield self print len range enumerate isinstance super dict list set tuple
		str int float bool`,
	"javascript": `async await break case catch class const continue debugger default delete do else
		export extends false finally for function if import in instanceof let new null return
		static super switch this throw true try typeof undefined var void while yield of
		console document window Promise Array Object String Number JSON`,
	"typescript": `abstract any as async await boolean break case catch class const constructor continue
		declare default delete do else enum export extends false finally for from function if
		implements import in infer instanceof interface keyof let module namespace never new null
		number object private protected public readonly return static string super switch symbol
		this throw true try type typeof undefined unknown var void while yield Promise Array Record`,
	"rust": `as async await break const continue crate dyn else enum extern false fn for if impl in
		let loop match mod move mut pub ref return self Self static struct super trait true type
		unsafe use where while Some None Ok Err Option Result String Vec Box println format`,
	"java": `abstract assert boolean break byte case catch char class const continue default do
		double else enum extends final finally float for if implements import instanceof int
		interface long native new null package private protected public return short static super
		switch synchronized this throw throws transient try void volatile while true false var
		record String Integer List Map Override`,
	"c": `auto break case char const continue default do double else enum extern float for goto if
		inline int long register restrict return short signed sizeof static struct switch typedef
		union unsigned void volatile while bool true false NULL size_t include define ifdef ifndef
		endif printf malloc free`,
	"c++": `alignas auto bool break case catch char class const constexpr continue decltype default
		delete do double else enum explicit extern false float for friend if inline int long
		mutable namespace new noexcept nullptr operator override private protected public return
		short signed sizeof static static_cast struct switch template this throw true try typedef
		typename union unsigned using virtual void volatile while std string vector include define`,
	"c#": `abstract as async await base bool break byte case catch char class const continue decimal
		default delegate do double else enum event explicit extern false finally float for foreach
		get if implicit in int interface internal is lock long namespace new null object operator
		out override params private protected public readonly record ref return sealed set short
		static string struct switch this throw true try typeof uint ulong using var virtual void
		while yield`,
	"ruby": `BEGIN END alias and begin break case class def defined do else elsif end ensure false for
		if in module next nil not or redo rescue retry return self super then true undef unless
		until when while yield require attr_accessor attr_reader puts`,
	"php": `abstract and array as break callable case catch class clone const continue declare
		default do echo else elseif empty endforeach endif extends false final finally fn for
		foreach function global if implements include instanceof insteadof interface isset list
		match namespace new null or print private protected public readonly require require_once
		return static switch this throw trait true try unset use var while yield`,
	"kotlin": `as break class continue do else false for fun if in interface is null object package
		return super this throw true try typealias typeof val var when while by companion data
		enum init override private public internal lateinit open sealed suspend`,
	"swift": `associatedtype class deinit enum extension fileprivate func import init inout internal
		let open operator private protocol public static struct subscript typealias var break case
		continue default defer do else fallthrough for guard if in repeat return switch where while
		as false is nil self Self super throw throws true try async await`,
	"bash": `if then else elif fi case esac for select while until do done in function time
		return exit export local readonly declare echo printf read source`,
	"sql": `SELECT FROM WHERE INSERT INTO VALUES UPDATE SET DELETE CREATE TABLE ALTER DROP INDEX
		JOIN LEFT RIGHT INNER OUTER ON GROUP BY ORDER HAVING LIMIT OFFSET AS AND OR NOT NULL IS
		IN LIKE BETWEEN DISTINCT COUNT SUM AVG MIN MAX PRIMARY KEY FOREIGN REFERENCES DEFAULT
		UNIQUE CASE WHEN THEN ELSE END UNION ALL EXISTS`,
	"lua": `and break do else elseif end false for function goto if in local nil not or repeat
		return then true until while require print pairs ipairs`,
	"dart": `abstract as assert async await break case catch class const continue default do
		dynamic else enum export extends extension factory false final finally for get if
		implements import in is late library mixin new null on operator part required rethrow
		return set static super switch this throw true try typedef var void while with yield`,
}

// aliases maps other lexer names to a keyword list.
var aliases = map[string]string{
	"tsx": "typescript", "jsx": "javascript", "react": "javascript", "python 2": "python",
	"python3": "python", "objective-c": "c", "zsh": "bash", "sh": "bash", "shell": "bash",
	"bash session": "bash", "mysql": "sql", "postgresql sql dialect": "sql", "sqlite3con": "sql",
	"plpgsql": "sql", "transact-sql": "sql", "cuda": "c++", "arduino": "c++",
}

// Keywords returns the keywords of a language, by lexer name ("Go",
// "Python"); nil when there is no list for it.
func Keywords(lang string) []string {
	l := strings.ToLower(lang)
	if a, ok := aliases[l]; ok {
		l = a
	}
	if k, ok := keywords[l]; ok {
		return strings.Fields(k)
	}
	return nil
}
