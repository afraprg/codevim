package app

import (
	"context"

	"codevim/internal/syntax"
)

type syntaxSpan = syntax.Span

func syntaxTokenize(ds *docState) ([][]syntax.Span, error) {
	return syntax.Tokenize(context.Background(), ds.lang.Lexer, ds.doc.Text())
}
