package builder

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/mir"
	"github.com/omni-lang/omni/internal/types"
)

// collectGlobals lowers top-level `let` / `var` declarations to mir.Globals.
// Initialisers must be constant expressions (see constInitializer), so
// globals need no initialisation code and their order does not matter.
func (mb *moduleBuilder) collectGlobals(mod *ast.Module) error {
	mb.globals = make(map[string]mir.Global)
	for _, decl := range mod.Decls {
		var (
			name     string
			span     ast.Node
			typ      *ast.TypeExpr
			value    ast.Expr
			mutable  bool
			declKind string
		)
		switch d := decl.(type) {
		case *ast.LetDecl:
			name, span, typ, value, declKind = d.Name, d, d.Type, d.Value, "let"
		case *ast.VarDecl:
			name, span, typ, value, mutable, declKind = d.Name, d, d.Type, d.Value, true, "var"
		default:
			continue
		}
		if _, dup := mb.globals[name]; dup {
			return fmt.Errorf("mir builder: global %q declared more than once", name)
		}
		declared := ""
		if typ != nil {
			declared = mb.typeString(typ)
		}
		g := mir.Global{Name: name, Mutable: mutable}
		if value == nil {
			if declared == "" {
				return fmt.Errorf("mir builder: global %s %s needs a type or an initializer", declKind, name)
			}
			if !isGlobalType(declared) {
				return unsupported(span.Span(), "globals must have type int, long, byte, char, bool, float, double or string", "global %s %s cannot have type %s", declKind, name, declared)
			}
			g.Type = declared
		} else {
			t, lit, err := constInitializer(value, declared)
			if err != nil {
				return unsupported(span.Span(), "", "initializer of global %s %s: %v", declKind, name, err)
			}
			g.Type, g.Init = t, lit
		}
		mb.globals[name] = g
		mb.module.Globals = append(mb.module.Globals, g)
	}
	return nil
}

func isGlobalType(t string) bool {
	switch t {
	case "int", "long", "byte", "char", "bool", "float", "double", "string":
		return true
	}
	_, isPtr := pointee(t)
	return isPtr
}

var errNotConstant = fmt.Errorf("must be a constant expression (a literal, a negated numeric literal, or a cast of one)")

// constInitializer evaluates a global initialiser and returns its type and
// its value as a const literal of that type. Accepted forms: int/long/byte,
// bool, float and string literals; unary minus applied to a numeric literal;
// a cast of such an expression to a numeric type. want is the declared type
// ("" if none).
func constInitializer(expr ast.Expr, want string) (string, string, error) {
	typ, lit, err := constValue(expr, want)
	if err != nil {
		return "", "", err
	}
	if want != "" && want != typ {
		// The only implicit conversion: an integer literal for a float.
		if (want == "float" || want == "double") && isIntTypeName(typ) {
			return want, lit + ".0", nil
		}
		if !(isFloatTypeName(want) && isFloatTypeName(typ)) {
			return "", "", fmt.Errorf("value of type %s cannot initialize a global of type %s", typ, want)
		}
		typ = want
	}
	if !isGlobalType(typ) {
		return "", "", fmt.Errorf("globals must have type int, long, byte, char, bool, float, double, string or a pointer, got %s", typ)
	}
	return typ, lit, nil
}

// constValue evaluates expr; want is the type the context expects, used to
// give integer literals their width.
func constValue(expr ast.Expr, want string) (string, string, error) {
	switch e := expr.(type) {
	case *ast.LiteralExpr:
		return literalValue(e, want, false)
	case *ast.UnaryExpr:
		lit, ok := e.Expr.(*ast.LiteralExpr)
		if e.Op != "-" || !ok {
			return "", "", errNotConstant
		}
		return literalValue(lit, want, true)
	case *ast.CastExpr:
		target := typeExprToString(e.Type)
		if _, isPtr := pointee(target); isPtr {
			// (*T)n: an address, kept as its integer value.
			t, lit, err := constValue(e.Expr, "long")
			if err != nil {
				return "", "", err
			}
			if t != "long" && t != "int" {
				return "", "", fmt.Errorf("cast from %s to %s is not allowed in a constant initializer", t, target)
			}
			return target, lit, nil
		}
		inner := ""
		if isIntTypeName(target) || isFloatTypeName(target) {
			inner = target
		}
		t, lit, err := constValue(e.Expr, inner)
		if err != nil {
			return "", "", err
		}
		switch {
		case t == target:
			return t, lit, nil
		case isFloatTypeName(target) && isIntTypeName(t):
			return target, lit + ".0", nil
		case isFloatTypeName(target) && isFloatTypeName(t):
			return target, lit, nil
		}
		return "", "", fmt.Errorf("cast from %s to %s is not allowed in a constant initializer", t, target)
	}
	return "", "", errNotConstant
}

func literalValue(lit *ast.LiteralExpr, want string, negate bool) (string, string, error) {
	switch lit.Kind {
	case ast.LiteralInt, ast.LiteralHex, ast.LiteralBinary:
		typ := "int"
		if isIntTypeName(want) {
			typ = want
		}
		v, err := types.IntLiteralValue(lit.Value, typ, negate)
		if err != nil {
			return "", "", err
		}
		return typ, strconv.FormatInt(v, 10), nil
	case ast.LiteralFloat:
		typ := "float"
		if isFloatTypeName(want) {
			typ = want
		}
		if _, err := strconv.ParseFloat(lit.Value, 64); err != nil {
			return "", "", fmt.Errorf("invalid float literal %s", lit.Value)
		}
		if negate {
			return typ, "-" + lit.Value, nil
		}
		return typ, lit.Value, nil
	case ast.LiteralBool:
		if !negate {
			return "bool", lit.Value, nil
		}
	case ast.LiteralChar:
		return "char", lit.Value, nil
	case ast.LiteralString:
		if !negate && strings.HasPrefix(lit.Value, `"`) {
			return "string", lit.Value, nil
		}
	}
	return "", "", errNotConstant
}

func isIntTypeName(t string) bool   { return t == "int" || t == "long" || t == "byte" }
func isFloatTypeName(t string) bool { return t == "float" || t == "double" }
