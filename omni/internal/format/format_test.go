package format

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/lexer"
	"github.com/omni-lang/omni/internal/parser"
	"github.com/omni-lang/omni/internal/testutil/fuzzseeds"
)

// checkInvariants verifies the formatter's guarantees for one input:
// formatting is idempotent, keeps every token and comment, and (if the input
// parses) yields an identical AST.
func checkInvariants(t *testing.T, name, src string) {
	t.Helper()
	out, err := Source(src)
	if err != nil {
		if out != src {
			t.Fatalf("%s: unlexable input must be returned unchanged", name)
		}
		return
	}
	again, err := Source(out)
	if err != nil {
		t.Fatalf("%s: formatted output does not lex: %v\n%s", name, err, out)
	}
	if again != out {
		t.Fatalf("%s: not idempotent:\n--- once ---\n%s\n--- twice ---\n%s", name, out, again)
	}
	if a, b := tokenTexts(t, src), tokenTexts(t, out); !reflect.DeepEqual(a, b) {
		for i := range a {
			if i >= len(b) || a[i] != b[i] {
				t.Fatalf("%s: token %d changed: %q -> %q", name, i, a[i], at(b, i))
			}
		}
		t.Fatalf("%s: tokens added: %q", name, b[len(a):])
	}
	m1, err1 := parser.Parse("x.omni", src)
	m2, err2 := parser.Parse("x.omni", out)
	if (err1 == nil) != (err2 == nil) {
		t.Fatalf("%s: parse result changed: %v / %v", name, err1, err2)
	}
	if err1 == nil {
		if ast.Print(m1) != ast.Print(m2) {
			t.Fatalf("%s: AST changed", name)
		}
		if !equalIgnoringSpans(reflect.ValueOf(m1), reflect.ValueOf(m2)) {
			t.Fatalf("%s: AST changed (fields not shown by ast.Print)", name)
		}
	}
}

func at(s []string, i int) string {
	if i < len(s) {
		return s[i]
	}
	return "<missing>"
}

// tokenTexts returns kind and source text of every token, comments
// included, ignoring trailing whitespace inside comments.
func tokenTexts(t *testing.T, src string) []string {
	t.Helper()
	lx := lexer.NewWithComments("x.omni", src)
	var out []string
	for {
		tok, err := lx.NextToken()
		if err != nil {
			t.Fatalf("lex: %v", err)
		}
		if tok.Kind == lexer.TokenEOF {
			return out
		}
		text := lx.Input()[tok.Offset:tok.EndOffset]
		if tok.Kind == lexer.TokenLineComment || tok.Kind == lexer.TokenBlockComment {
			lines := strings.Split(text, "\n")
			for i := range lines {
				lines[i] = strings.TrimRight(lines[i], " \t\f\v")
			}
			text = strings.Join(lines, "\n")
		}
		out = append(out, tok.Kind.String()+" "+text)
	}
}

var spanType = reflect.TypeOf(lexer.Span{})

// equalIgnoringSpans compares two AST values field by field, skipping spans.
func equalIgnoringSpans(a, b reflect.Value) bool {
	if a.Kind() != b.Kind() {
		return false
	}
	if a.Type() == spanType {
		return true
	}
	switch a.Kind() {
	case reflect.Ptr, reflect.Interface:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() == b.IsNil()
		}
		if a.Elem().Type() != b.Elem().Type() {
			return false
		}
		return equalIgnoringSpans(a.Elem(), b.Elem())
	case reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			if !equalIgnoringSpans(a.Field(i), b.Field(i)) {
				return false
			}
		}
		return true
	case reflect.Slice:
		if a.Len() != b.Len() {
			return false
		}
		for i := 0; i < a.Len(); i++ {
			if !equalIgnoringSpans(a.Index(i), b.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Map:
		if a.Len() != b.Len() {
			return false
		}
		for _, k := range a.MapKeys() {
			if !equalIgnoringSpans(a.MapIndex(k), b.MapIndex(k)) {
				return false
			}
		}
		return true
	default:
		if a.CanInterface() {
			return reflect.DeepEqual(a.Interface(), b.Interface())
		}
		return true
	}
}

// TestFormatRepositoryFiles checks the invariants on every .omni file in
// examples/, tests/ and std/.
func TestFormatRepositoryFiles(t *testing.T) {
	n := 0
	for _, dir := range []string{"../../examples", "../../tests", "../../std"} {
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".omni") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			n++
			checkInvariants(t, path, string(src))
			return nil
		})
	}
	if n < 100 {
		t.Fatalf("only %d files found", n)
	}
}

func TestFormatMalformedSeeds(t *testing.T) {
	for i, src := range fuzzseeds.Malformed() {
		checkInvariants(t, "seed "+string(rune('0'+i%10)), src)
	}
}

func TestFormatExamples(t *testing.T) {
	cases := []struct{ in, want string }{
		{
			"func main():int{\nlet x=1+2*3\n  if x>2{\n\t\treturn x\n}\n\n\n   return 0\n}",
			"func main():int{\n    let x = 1 + 2*3\n    if x>2{\n        return x\n    }\n\n    return 0\n}\n",
		},
		{ // type colons tight, literal colons spaced
			"struct P<T> { x : T\n y: int }\nfunc f(a: int, b :P<int>) : int {\nlet m = {\"a\":1}\nvar p:P<int> = P<int>{x:1, y : 2}\nfor i : int = 0; i < 2; i++ { }\nlet g: (int) -> int = h\nreturn a\n}",
			"struct P<T> { x:T\n    y:int }\nfunc f(a:int, b:P<int>):int {\n    let m = {\"a\": 1}\n    var p:P<int> = P<int>{x: 1, y: 2}\n    for i:int = 0; i < 2; i++ { }\n    let g:(int) -> int = h\n    return a\n}\n",
		},
		{ // comments are kept, trailing whitespace removed
			"// header   \nfunc f() {   // trailing\n  /* block\n     comment */ let a=[1,2,3]\n}\n",
			"// header\nfunc f() { // trailing\n    /* block\n     comment */ let a = [1, 2, 3]\n}\n",
		},
		{ // unary minus, casts, member access, calls, postfix
			"func f() {\nlet a = - x\nlet b=(long) -5\nlet c = p . q(1 , 2)\ni ++\nlet d = x - -1\n}",
			"func f() {\n    let a = -x\n    let b = (long) -5\n    let c = p.q(1, 2)\n    i++\n    let d = x - -1\n}\n",
		},
		{ // brackets opened on one line indent once; continuation lines
			"func f() {\nlet a = g(h(\n1,\n2))\nlet s = 1 +\n2\n}",
			"func f() {\n    let a = g(h(\n        1,\n        2))\n    let s = 1 +\n        2\n}\n",
		},
		{ // keywords after } and before {, else-if
			"func f() {\nif a {\n}else if b{\n}else{\n}\n}",
			"func f() {\n    if a {\n    } else if b{\n    } else {\n    }\n}\n",
		},
		{ // multi-line strings are copied verbatim
			"func f() {\nlet s = \"\"\"\n  keep   \n\tthis\"\"\"\n}",
			"func f() {\n    let s = \"\"\"\n  keep   \n\tthis\"\"\"\n}\n",
		},
		{"\n\n\nlet x = 1\n\n\n", "let x = 1\n"},
	}
	for _, tc := range cases {
		got, err := Source(tc.in)
		if err != nil {
			t.Fatalf("%q: %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("format(%q):\n%s\nwant:\n%s", tc.in, got, tc.want)
		}
		checkInvariants(t, tc.in, tc.in)
	}
	// Unlexable input is returned unchanged with an error.
	if out, err := Source("let s = \"abc"); err == nil || out != "let s = \"abc" {
		t.Errorf("unterminated string: got %q, %v", out, err)
	}
}

func FuzzFormat(f *testing.F) {
	for _, s := range fuzzseeds.OmniSources() {
		f.Add(s)
	}
	for _, s := range fuzzseeds.Malformed() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 16<<10 {
			t.Skip("input too long")
		}
		checkInvariants(t, "fuzz", src)
	})
}
