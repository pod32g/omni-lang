package lexer_test

import (
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/lexer"
)

func TestMultiLineStringLiteral(t *testing.T) {
	cases := []struct {
		src    string
		kind   lexer.Kind
		lexeme string
	}{
		{`"""a` + "\n" + `b"""`, lexer.TokenStringLiteral, `"a\nb"`},
		{`"""` + "\n" + `x"""`, lexer.TokenStringLiteral, `"x"`},
		{`"""say "hi"\t"""`, lexer.TokenStringLiteral, `"say \"hi\"\t"`},
		{`"""n=${n}` + "\n" + `!"""`, lexer.TokenStringInterpolation, `"n=${n}\n!"`},
		{`""""""`, lexer.TokenStringLiteral, `""`},
	}
	for _, tc := range cases {
		toks, err := lexer.LexAll("m.omni", tc.src)
		if err != nil {
			t.Errorf("%q: %v", tc.src, err)
			continue
		}
		if toks[0].Kind != tc.kind || toks[0].Lexeme != tc.lexeme {
			t.Errorf("%q: got %s %q, want %s %q", tc.src, toks[0].Kind, toks[0].Lexeme, tc.kind, tc.lexeme)
		}
	}
	// Positions after a multi-line literal account for its lines.
	toks, err := lexer.LexAll("m.omni", "\"\"\"a\nb\nc\"\"\" x")
	if err != nil {
		t.Fatal(err)
	}
	if p := toks[1].Span.Start; p.Line != 3 || p.Column != 6 {
		t.Errorf("token after literal at %d:%d, want 3:6", p.Line, p.Column)
	}
	// An ordinary empty string is still "".
	if toks, err := lexer.LexAll("m.omni", `"" + x`); err != nil || toks[0].Lexeme != `""` || toks[1].Kind != lexer.TokenPlus {
		t.Errorf(`"" + x: %v %v`, toks, err)
	}
	for src, want := range map[string]string{
		`"""abc`:               "unterminated multi-line string literal",
		`"""a\q"""`:            "unknown escape sequence",
		`"""${a` + "\n}\"\"\"": "unterminated string interpolation",
	} {
		if _, err := lexer.LexAll("m.omni", src); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: expected %q, got %v", src, want, err)
		}
	}
}
