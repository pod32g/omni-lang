package checker_test

import (
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/parser"
	"github.com/omni-lang/omni/internal/types/checker"
)

func TestIntegerLiteralContextualTyping(t *testing.T) {
	ok := []string{
		"var x: long = 0",
		"let b: byte = 200",
		"let b: byte = 0xFF",
		"let x: long = 3000000000",
		"let x: long = -9223372036854775808",
		"var x: long = 0\n  x = 5000000000",
		"var x: long = 0\n  let y = x + 1",
		"var x: long = 0\n  let y = 1 + x",
		"var x: long = 0\n  let y = x > 3000000000",
		"var x: long = 0\n  let y = x * 2 - 1",
		"let b: byte = 1\n  let c = b == 255",
		"let n = addl(0, 5000000000)",
		"let p = Acc{total: 5000000000, count: 7}",
		"var p = Acc{total: 1, count: 1}\n  p.total = 6000000000",
		"let a: []long = [1, 5000000000, -3]",
		"let f: float = 1",
		"var g: float = 3\n  g = g + 1",
		"let h = half(5)",
		"type Big = long\n  let q: Big = 4000000000",
	}
	bad := map[string]string{
		"let b: byte = 256":                               "integer literal 256 overflows byte",
		"let b: byte = -1":                                "integer literal -1 overflows byte",
		"let x: long = 9223372036854775808":               "overflows long",
		"var x: long = 0\n  x = x + 99999999999999999999": "overflows long",
		"let b: byte = 1\n  let c = b == 1000":            "integer literal 1000 overflows byte",
		"let n = addl(0, 99999999999999999999)":           "overflows long",
		"let x = 3000000000":                              "overflows int",
	}
	wrap := func(body string) string {
		body = strings.Replace(body, "type Big = long\n  ", "", 1)
		prefix := "struct Acc { total: long count: byte }\ntype Big = long\n" +
			"func addl(a: long, b: long): long { return a + b }\n" +
			"func half(x: float): float { return x / 2.0 }\n" +
			"func ret(): long { return 4000000000 }\n"
		return prefix + "func main(): int {\n  " + body + "\n  return 0\n}\n"
	}
	for _, body := range ok {
		if err := checkSource(t, wrap(body)); err != nil {
			t.Errorf("%q: unexpected error: %v", body, err)
		}
	}
	for body, want := range bad {
		err := checkSource(t, wrap(body))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: expected error containing %q, got %v", body, want, err)
		}
	}
}

// The checker rewrites contextually typed literals so the MIR builder sees an
// explicitly typed value: long/byte/double become casts of the literal (lowered
// to typed constants), float a float literal.
func TestContextualLiteralRewritesAST(t *testing.T) {
	src := `func main(): int {
  var x: long = 0
  let b: byte = -0
  let y = x + 1
  let f: float = -2
  let i = 7
  return 0
}
`
	mod, err := parser.Parse("rw.omni", src)
	if err != nil {
		t.Fatal(err)
	}
	if err := checker.Check("rw.omni", src, mod); err != nil {
		t.Fatal(err)
	}
	stmts := mod.Decls[0].(*ast.FuncDecl).Body.Statements
	value := func(i int) ast.Expr { return stmts[i].(*ast.BindingStmt).Value }
	castTo := func(e ast.Expr) string {
		if c, ok := e.(*ast.CastExpr); ok {
			if _, _, isLit := ast.CastIntLiteral(c); isLit {
				return c.Type.Name
			}
		}
		return ""
	}
	if got := castTo(value(0)); got != "long" {
		t.Errorf("var x: long = 0: expected cast to long, got %T", value(0))
	}
	if got := castTo(value(1)); got != "byte" {
		t.Errorf("let b: byte = -0: expected cast to byte, got %T", value(1))
	}
	if got := castTo(value(2).(*ast.BinaryExpr).Right); got != "long" {
		t.Errorf("x + 1: expected right operand cast to long")
	}
	neg, ok := value(3).(*ast.UnaryExpr)
	if !ok || neg.Expr.(*ast.LiteralExpr).Kind != ast.LiteralFloat || neg.Expr.(*ast.LiteralExpr).Value != "2.0" {
		t.Errorf("let f: float = -2: expected -(2.0), got %#v", value(3))
	}
	if lit, ok := value(4).(*ast.LiteralExpr); !ok || lit.Kind != ast.LiteralInt {
		t.Errorf("let i = 7: untyped literal must stay an int literal, got %T", value(4))
	}
}

// Implicit int -> float widening of non-literal values is made explicit with a
// cast so the MIR converts the value.
func TestIntToFloatWideningIsExplicit(t *testing.T) {
	src := `func half(x: float): float { return x / 2.0 }
func asf(n: int): float { return n }
func main(): int {
  let i = 7
  let f: float = i
  var g: float = 0.5
  g = i
  let h = half(i)
  return 0
}
`
	mod, err := parser.Parse("w.omni", src)
	if err != nil {
		t.Fatal(err)
	}
	if err := checker.Check("w.omni", src, mod); err != nil {
		t.Fatal(err)
	}
	isFloatCastOfI := func(e ast.Expr) bool {
		c, ok := e.(*ast.CastExpr)
		if !ok || c.Type.Name != "float" {
			return false
		}
		id, ok := c.Expr.(*ast.IdentifierExpr)
		return ok && id.Name == "i"
	}
	ret := mod.Decls[1].(*ast.FuncDecl).Body.Statements[0].(*ast.ReturnStmt)
	if c, ok := ret.Value.(*ast.CastExpr); !ok || c.Type.Name != "float" {
		t.Errorf("return n: expected cast to float, got %T", ret.Value)
	}
	body := mod.Decls[2].(*ast.FuncDecl).Body.Statements
	if v := body[1].(*ast.BindingStmt).Value; !isFloatCastOfI(v) {
		t.Errorf("let f: float = i: got %T", v)
	}
	assign := body[3].(*ast.ExprStmt).Expr.(*ast.AssignmentExpr)
	if !isFloatCastOfI(assign.Right) {
		t.Errorf("g = i: got %T", assign.Right)
	}
	call := body[4].(*ast.BindingStmt).Value.(*ast.CallExpr)
	if !isFloatCastOfI(call.Args[0]) {
		t.Errorf("half(i): got %T", call.Args[0])
	}
}

func TestCharIntCasts(t *testing.T) {
	ok := "func main(): int {\n  let c: char = 'a'\n  let n: int = (int)c\n  let d: char = (char)(n + 1)\n  let l: long = (long)c\n  let b: byte = (byte)c\n  let e: char = (char)b\n  return 0\n}\n"
	if err := checkSource(t, ok); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, bad := range []string{"(float)'a'", "(char)1.5", "(char)\"a\"", "(bool)'a'"} {
		src := "func main(): int {\n  let x = " + bad + "\n  return 0\n}\n"
		if err := checkSource(t, src); err == nil || !strings.Contains(err.Error(), "cannot cast") {
			t.Errorf("%s: expected a cast error, got %v", bad, err)
		}
	}
}
