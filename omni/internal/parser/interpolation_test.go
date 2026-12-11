package parser

import (
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/ast"
)

// Regression: the character right after each `${...}` was dropped
// ("x=${x} b=${b}" lost the space, "${a}${b}" lost the second '$'), and
// literal parts were rebuilt byte by byte as runes, corrupting UTF-8.
func TestStringInterpolationKeepsLiteralText(t *testing.T) {
	cases := map[string]string{
		`"x=${x} b=${b} end"`: `"x=" {x} " b=" {b} " end"`,
		`"${a}${b}"`:          `{a} {b}`,
		`"é ${x}ü"`:           `"é " {x} "ü"`,
		`"${f(1, "}")} !"`:    `{call} " !"`,
		`" ${x} "`:            `" " {x} " "`,
	}
	for src, want := range cases {
		mod, err := Parse("i.omni", "func main() { let s = "+src+" }")
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		si := mod.Decls[0].(*ast.FuncDecl).Body.Statements[0].(*ast.BindingStmt).Value.(*ast.StringInterpolationExpr)
		var got []string
		for _, p := range si.Parts {
			switch {
			case p.IsLiteral:
				got = append(got, `"`+p.Literal+`"`)
			case sexpr(p.Expr) == "x" || sexpr(p.Expr) == "a" || sexpr(p.Expr) == "b":
				got = append(got, "{"+sexpr(p.Expr)+"}")
			default:
				got = append(got, "{call}")
			}
		}
		if g := strings.Join(got, " "); g != want {
			t.Errorf("%s: got %s, want %s", src, g, want)
		}
	}
}
