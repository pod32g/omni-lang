package parser

import (
	"fmt"
	"strings"
	"testing"
)

// Regression: unbounded recursion in the recursive-descent parser. Deeply
// nested input overflowed the goroutine stack (a fatal, unrecoverable error)
// or, for parentheses, map literals and string interpolation, took quadratic
// time. Nesting beyond maxNestingDepth must yield a diagnostic.
func TestParseDeepNestingReportsDiagnostic(t *testing.T) {
	const n = 100000
	r := strings.Repeat
	cases := map[string]string{
		"parens":        "func main() { let x = " + r("(", n) + "1" + r(")", n) + " }",
		"unclosed":      "func main() { let x = " + r("(", n),
		"blocks":        "func main() " + r("{", n) + r("}", n),
		"if":            "func main() { " + r("if true { ", n) + r("} ", n) + "}",
		"else_if":       "func main() { if true { }" + r(" else if true { }", n) + " }",
		"unary":         "func main() { let x = " + r("- ", n) + "1 }",
		"await":         "async func f() { let x = " + r("await ", n) + "1 }",
		"casts":         "func main() { let x = " + r("(int) ", n) + "1 }",
		"arrays":        "func main() { let x = " + r("[", n) + r("]", n) + " }",
		"maps":          "func main() { let x = " + r("{1: ", n) + "1" + r("}", n) + " }",
		"lambdas":       "func main() { let f = " + r("|x| ", n) + "1 }",
		"assign":        "func main() { x" + r(" = x", n) + " }",
		"generic_types": "let x: " + r("array<", n) + "int" + r(">", n) + " = 1",
		"array_types":   "let x: " + r("[]", n) + "int = 1",
		"pointer_types": "let x: " + r("*", n) + "int = 1",
		"func_types":    "let x: " + r("() -> ", n) + "int = 1",
		"struct_lits":   "func main() { let a = " + r("A{x: ", n) + "1" + r("}", n) + " }",
		"binary_chain":  "func main() { let x = 1" + r(" + 1", n) + " }",
		"member_chain":  "func main() { let x = a" + r(".b", n) + " }",
		"call_chain":    "func main() { let x = f" + r("(1)", n) + " }",
		"index_chain":   "func main() { let x = a" + r("[0]", n) + " }",
		"interpolation": "func main() { let x = " + r(`"${`, n) + "1" + r(`}"`, n) + " }",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse("deep.omni", src)
			if err == nil {
				t.Fatalf("expected a nesting diagnostic")
			}
			if !strings.Contains(err.Error(), "nested too deeply") {
				t.Fatalf("expected a nesting diagnostic, got: %.300s", err)
			}
			if !strings.Contains(err.Error(), "deep.omni:1:") {
				t.Fatalf("diagnostic lacks a position: %.300s", err)
			}
		})
	}
}

func TestParseNestingWithinLimitAccepted(t *testing.T) {
	r := strings.Repeat
	ok := []string{
		"func main() { let x = " + r("(", 900) + "1" + r(")", 900) + " }",
		"func main() " + r("{", 900) + r("}", 900),
		"func main() { let x = 1" + r(" + 1", 5000) + " }",
		"func main() { let x = a" + r(".b", 5000) + " }",
		"let x: " + r("array<", 200) + "int" + r(">", 200) + " = 1",
		"func main() { let x = " + r(`"${`, 8) + "1" + r(`}"`, 8) + " }",
	}
	for i, src := range ok {
		if _, err := Parse("ok.omni", src); err != nil {
			t.Errorf("case %d: unexpected error: %.300s", i, err)
		}
	}
}

// Regression: every `<` after an identifier scanned to the end of the file
// looking for the end of struct-literal type arguments (quadratic time).
func TestParseLessThanChainIsLinear(t *testing.T) {
	line := "let x = a" + strings.Repeat(" < a", 500) + "\n"
	src := "func main() {\n" + strings.Repeat(line, 200) + "}"
	if _, err := Parse("lt.omni", src); err != nil {
		t.Fatalf("unexpected error: %.300s", err)
	}
	// Struct literal type arguments still parse.
	if _, err := Parse("lt.omni", "func main() { let b = Box<int>{value: 1} }"); err != nil {
		t.Fatalf("generic struct literal: %v", err)
	}
}

// Unexpected EOF in every construct must yield a diagnostic, not a panic.
func TestParseTruncatedInputs(t *testing.T) {
	full := `import std.io as io
struct Box<T> { value: T next: *Box<T> }
enum Color { Red Green }
type Pair<A, B> = map<A, B> | int?
async func fetch(x: int, f: (int) -> string): Promise<int> {
	let s: []int = [1, 2,]
	var m: map<string, int> = {"a": 1}
	for i in s { continue }
	for var j = 0; j < 3; j++ { break }
	while x > 0 { x = x - 1 }
	try { throw "e" } catch (e: string) { } finally { }
	let g = |a, b| a + b
	let c = (long) -x
	let b = Box<int>{value: 1, next: null}
	if x == 1 { return await f2() } else if x == 2 { delete b } else { b.value++ }
	return "${s[0]} and ${m["a"]}" + io.read()
}
func h() => 1
`
	for i := 0; i <= len(full); i++ {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("panic on prefix %d %q: %v", i, full[:i], r)
				}
			}()
			_, _ = Parse("trunc.omni", full[:i])
		}()
	}
	if _, err := Parse("trunc.omni", full); err != nil {
		t.Fatalf("full program should parse: %v", err)
	}
}

func ExampleParse_nestingLimit() {
	_, err := Parse("deep.omni", "let x = "+strings.Repeat("(", 2000)+"1"+strings.Repeat(")", 2000))
	fmt.Println(strings.Contains(err.Error(), "maximum nesting depth is 1000"))
	// Output: true
}
