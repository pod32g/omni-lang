package parser

import (
	"testing"

	"github.com/omni-lang/omni/internal/lexer"
	"github.com/omni-lang/omni/internal/testutil/fuzzseeds"
)

// maxFuzzInput bounds the size of fuzz inputs so a single iteration stays fast.
const maxFuzzInput = 64 << 10

func addFuzzSeeds(f *testing.F) {
	f.Add("func main() { println(\"hello\") }")
	f.Add("let x:int = 5")
	f.Add("if x > 0 { return x }")
	f.Add("import std.io as io")
	f.Add("func add(a:int, b:int) { return a + b }")
	for _, s := range fuzzseeds.OmniSources() {
		f.Add(s)
	}
	for _, s := range fuzzseeds.Malformed() {
		f.Add(s)
	}
}

// FuzzParse checks that the parser never panics or hangs; syntax errors must
// be reported as diagnostics. The full frontend (checker, MIR builder and
// verifier) is fuzzed by FuzzFrontend in internal/compiler.
func FuzzParse(f *testing.F) {
	addFuzzSeeds(f)
	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > maxFuzzInput {
			t.Skip("input too long")
		}
		mod, err := Parse("fuzz.omni", input)
		if err == nil && mod == nil {
			t.Fatalf("Parse returned neither a module nor an error")
		}
	})
}

// FuzzLexer tokenizes the whole input and checks that the lexer always makes
// progress (no zero-width tokens, no unbounded token streams).
func FuzzLexer(f *testing.F) {
	addFuzzSeeds(f)
	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > maxFuzzInput {
			t.Skip("input too long")
		}
		lex := lexer.New("fuzz.omni", input)
		for n := 0; ; n++ {
			if n > len(input)+1 {
				t.Fatalf("lexer produced more tokens (%d) than input bytes (%d)", n, len(input))
			}
			tok, err := lex.NextToken()
			if err != nil {
				if err.Error() == "" {
					t.Fatalf("empty lexer diagnostic")
				}
				break
			}
			if tok.Kind == lexer.TokenEOF {
				break
			}
			if tok.Span.End == tok.Span.Start {
				t.Fatalf("zero-width token %s %q at %d:%d", tok.Kind, tok.Lexeme, tok.Span.Start.Line, tok.Span.Start.Column)
			}
		}
	})
}
