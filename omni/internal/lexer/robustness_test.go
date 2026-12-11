package lexer_test

import (
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/lexer"
)

// Regression: a non-ASCII Unicode digit made scanNumber consume nothing, so
// LexAll emitted "<empty>" int tokens forever (hang + unbounded memory).
// Corpus entry: internal/parser/testdata/fuzz/FuzzLexer/unicode_digit.
func TestLexAllUnicodeDigitTerminates(t *testing.T) {
	for _, src := range []string{"let x = ٣", "٣", "1_٣", "x٣ + ٣"} {
		tokens, err := lexer.LexAll("t.omni", src)
		if err == nil {
			t.Errorf("%q: expected an unexpected-character error, got %d tokens", src, len(tokens))
			continue
		}
		if len(tokens) > len(src)+1 {
			t.Errorf("%q: produced %d tokens for %d bytes", src, len(tokens), len(src))
		}
	}
	// Unicode digits are still allowed inside identifiers.
	tokens, err := lexer.LexAll("t.omni", "x٣")
	if err != nil || tokens[0].Kind != lexer.TokenIdentifier || tokens[0].Lexeme != "x٣" {
		t.Fatalf("x٣ should lex as an identifier, got %v, %v", tokens, err)
	}
}

func TestLexerEscapeDiagnostics(t *testing.T) {
	cases := []struct {
		src  string
		want string
	}{
		{`"\xZZ"`, `invalid hex escape sequence \xZZ`},
		{`"\x4"`, `invalid hex escape sequence \x4`},
		{`'\u12'`, `invalid unicode escape sequence \u12`},
		{`"\uD800"`, `surrogate`},
		{`'\udfff'`, `surrogate`},
		{`"\q"`, `unknown escape sequence: \q`},
		{`'\`, `unterminated escape sequence`},
		{`"abc`, `unterminated string literal`},
		{`'ab'`, `exactly one character`},
		{`/* never closed`, `unterminated block comment`},
	}
	for _, tc := range cases {
		_, err := lexer.LexAll("t.omni", tc.src)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: expected error containing %q, got %v", tc.src, tc.want, err)
			continue
		}
		if !strings.Contains(err.Error(), "t.omni:1:") {
			t.Errorf("%s: diagnostic lacks file:line:col: %v", tc.src, err)
		}
	}
	for _, ok := range []string{`"\x41\u00e9\uFFFF\0\n\t\r\\\"\'"`, `'\u00e9'`, `'\x7f'`} {
		if _, err := lexer.LexAll("t.omni", ok); err != nil {
			t.Errorf("%s: unexpected error %v", ok, err)
		}
	}
}
