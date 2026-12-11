package parser

import (
	"fmt"
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/ast"
)

// sexpr renders an expression as an S-expression for compact assertions.
func sexpr(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.IdentifierExpr:
		return x.Name
	case *ast.LiteralExpr:
		return x.Value
	case *ast.BinaryExpr:
		return fmt.Sprintf("(%s %s %s)", x.Op, sexpr(x.Left), sexpr(x.Right))
	case *ast.UnaryExpr:
		return fmt.Sprintf("(%s %s)", x.Op, sexpr(x.Expr))
	case *ast.CastExpr:
		return fmt.Sprintf("(cast %s %s)", typeExprString(x.Type), sexpr(x.Expr))
	case *ast.CallExpr:
		args := make([]string, len(x.Args))
		for i, a := range x.Args {
			args[i] = sexpr(a)
		}
		return fmt.Sprintf("(call %s %s)", sexpr(x.Callee), strings.Join(args, " "))
	case *ast.IndexExpr:
		return fmt.Sprintf("(index %s %s)", sexpr(x.Target), sexpr(x.Index))
	case *ast.MemberExpr:
		return fmt.Sprintf("(. %s %s)", sexpr(x.Target), x.Member)
	case *ast.StructLiteralExpr:
		return fmt.Sprintf("(struct %s %d)", x.TypeName, len(x.TypeArgs))
	case *ast.MapLiteralExpr:
		return fmt.Sprintf("(map %d)", len(x.Entries))
	case *ast.ArrayLiteralExpr:
		return fmt.Sprintf("(array %d)", len(x.Elements))
	case *ast.AssignmentExpr:
		return fmt.Sprintf("(= %s %s)", sexpr(x.Left), sexpr(x.Right))
	default:
		return fmt.Sprintf("%T", e)
	}
}

func typeExprString(t *ast.TypeExpr) string {
	p := &Parser{}
	return p.typeExprToString(t)
}

// parseLetValue parses `let v = <expr>` inside a function and renders <expr>.
func parseLetValue(t *testing.T, decls, expr string) string {
	t.Helper()
	src := decls + "\nfunc main() {\n  let v = " + expr + "\n}\n"
	mod, err := Parse("cast.omni", src)
	if err != nil {
		t.Fatalf("%s: %v", expr, err)
	}
	fn := mod.Decls[len(mod.Decls)-1].(*ast.FuncDecl)
	if len(fn.Body.Statements) != 1 {
		t.Fatalf("%s: expected 1 statement, got %d", expr, len(fn.Body.Statements))
	}
	return sexpr(fn.Body.Statements[0].(*ast.BindingStmt).Value)
}

func TestParenthesizedIdentifierVersusCast(t *testing.T) {
	decls := "struct Point { x: int }\ntype Meters = long\nenum Color { Red }"
	cases := []struct{ expr, want string }{
		// Parenthesized expressions.
		{"(a) * 2", "(* a 2)"},
		{"(a) - 1", "(- a 1)"},
		{"-(a) + 1", "(+ (- a) 1)"},
		{"(a | b)", "(| a b)"},
		{"(a)", "a"},
		{"f((a), 1)", "(call f a 1)"},
		{"(a)[0]", "(index a 0)"},
		{"(a).b", "(. a b)"},
		{"(p.x) + 1", "(+ (. p x) 1)"},
		{"(a) == (b)", "(== a b)"},
		{"(a < b)", "(< a b)"},
		{"(a) < (b)", "(< a b)"},
		{"(a) && b", "(&& a b)"},
		// Casts: primitive, declared and syntactic types.
		{"(int)(b) + 1", "(+ (cast int b) 1)"},
		{"(int) x", "(cast int x)"},
		{"(long)0", "(cast long 0)"},
		{"(long) -5", "(cast long (- 5))"},
		{"(long)(i + 1)", "(cast long (+ i 1))"},
		{"(float)(int)x", "(cast float (cast int x))"},
		{"(byte)250", "(cast byte 250)"},
		{"(Meters) -x", "(cast Meters (- x))"},
		{"(Point) -x", "(cast Point (- x))"},
		{"(*int) p", "(cast *int p)"},
		{"([]int) a", "(cast []int a)"},
		{"(array<int>) a", "(cast array<int> a)"},
		{"(int?) a", "(cast int? a)"},
		// Undeclared plain name followed by an operand: cast.
		{"(T) x", "(cast T x)"},
		{"(T) 5", "(cast T 5)"},
		{"(T)(x)", "(cast T x)"},
	}
	for _, tc := range cases {
		if got := parseLetValue(t, decls, tc.expr); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.expr, got, tc.want)
		}
	}
}

func TestParenthesizedConditions(t *testing.T) {
	src := `func main() {
  var x = true
  var n = 0
  if (x) { n = 1 }
  while (x) { x = false }
  if (x) { } else { n = 2 }
  if (n) == 1 { n = 3 }
}
`
	mod, err := Parse("cond.omni", src)
	if err != nil {
		t.Fatal(err)
	}
	stmts := mod.Decls[0].(*ast.FuncDecl).Body.Statements
	if len(stmts) != 6 {
		t.Fatalf("expected 6 statements, got %d", len(stmts))
	}
	if c := sexpr(stmts[2].(*ast.IfStmt).Cond); c != "x" {
		t.Errorf("if (x): cond %s", c)
	}
	if n := len(stmts[2].(*ast.IfStmt).Then.Statements); n != 1 {
		t.Errorf("if (x): then has %d statements", n)
	}
	if c := sexpr(stmts[5].(*ast.IfStmt).Cond); c != "(== n 1)" {
		t.Errorf("if (n) == 1: cond %s", c)
	}
}

// In if/while/for headers `{` after an identifier starts the body, never a
// struct literal (as in Go); struct literals must be parenthesized there.
func TestNoStructLiteralInStatementHeaders(t *testing.T) {
	src := `struct P { x: int }
func eq(a: P, b: P): bool { return true }
func main() {
  let x = true
  let ok = false
  let xs = [1]
  if x { }
  while ok { }
  for v in xs { }
  for var i = 0; i < 3; i++ { }
  if x { ok = x }
  let p = P{x: 1}
  if eq(p, P{x: 2}) { }
  if p == (P{x: 1}) { let q = P{x: 3} }
  for v in [P{x: 1}] { }
}
`
	mod, err := Parse("hdr.omni", src)
	if err != nil {
		t.Fatal(err)
	}
	stmts := mod.Decls[len(mod.Decls)-1].(*ast.FuncDecl).Body.Statements
	want := []string{"x", "ok", "xs", "", "x", "(call eq p (struct P 0))", "(== p (struct P 0))", "(array 1)"}
	idx := []int{3, 4, 5, 6, 7, 9, 10, 11}
	for i, si := range idx {
		var got string
		switch s := stmts[si].(type) {
		case *ast.IfStmt:
			got = sexpr(s.Cond)
		case *ast.WhileStmt:
			got = sexpr(s.Cond)
		case *ast.ForStmt:
			if s.IsRange {
				got = sexpr(s.Iterable)
			}
		default:
			got = fmt.Sprintf("%T", s)
		}
		if got != want[i] {
			t.Errorf("statement %d: got %s, want %s", si, got, want[i])
		}
	}
}
