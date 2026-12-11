package checker

import (
	"fmt"
	"strings"

	"github.com/omni-lang/omni/internal/ast"
)

// Typed pointers (docs/spec/semantics.md section 5b): `*T` values, `*p`,
// `&g` / `&p[i]` / `&p.f`, `p[i]`, `p + n`, `p - n`, `p.f` through a
// pointer to a struct, `==` / `!=`, casts to and from integers, sizeof(T).

// pointeeType returns T for a pointer type *T.
func pointeeType(t string) (string, bool) {
	if strings.HasPrefix(t, "*") && len(t) > 1 {
		return t[1:], true
	}
	return "", false
}

func isPointerType(t string) bool {
	_, ok := pointeeType(t)
	return ok
}

// isOffsetType reports whether t can be added to a pointer.
func isOffsetType(t string) bool { return t == "int" || t == "long" }

// checkDeref types `*e`.
func (c *Checker) checkDeref(e *ast.UnaryExpr, operand string) string {
	if operand == typeError {
		return typeError
	}
	t, ok := pointeeType(operand)
	if !ok {
		c.report(e.Span(), fmt.Sprintf("cannot dereference %s: only pointers (*T) can be dereferenced", operand), "dereference a value of pointer type")
		return typeError
	}
	if t == "void" {
		c.report(e.Span(), "cannot dereference *void", "cast it to a typed pointer first")
		return typeError
	}
	return t
}

// checkAddressOf types `&e`. Only storage with an address may be used:
// mutable globals, memory reached through a pointer (*p, p[i], p.f) and
// fields of those. Locals and parameters live in registers and have no
// address.
func (c *Checker) checkAddressOf(e *ast.UnaryExpr) string {
	if ident, ok := e.Expr.(*ast.IdentifierExpr); ok {
		sym, global, found := c.lookupSymbolScope(ident.Name)
		if found && !global {
			c.report(e.Span(), fmt.Sprintf("cannot take the address of local variable %q", ident.Name),
				"locals and parameters have no memory address; use a global var, or memory reached through a pointer")
			return typeError
		}
		if found && !sym.Mutable {
			c.report(e.Span(), fmt.Sprintf("cannot take the address of immutable global %q", ident.Name), "declare it with var")
			return typeError
		}
	}
	t := c.checkExpr(e.Expr)
	if t == typeError {
		return typeError
	}
	if !c.addressable(e.Expr) {
		c.report(e.Span(), "cannot take the address of this expression",
			"& applies to a global var, *p, p[i] or p.field (p a pointer), and fields of those")
		return typeError
	}
	return "*" + t
}

// addressable reports whether e denotes storage with an address. e has
// already been checked, so its subexpressions have types.
func (c *Checker) addressable(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.IdentifierExpr:
		sym, global, ok := c.lookupSymbolScope(x.Name)
		return ok && global && sym.Mutable && !strings.HasPrefix(sym.Type, "func")
	case *ast.UnaryExpr:
		return x.Op == "*"
	case *ast.IndexExpr:
		return isPointerType(c.checkExpr(x.Target))
	case *ast.MemberExpr:
		t := c.checkExpr(x.Target)
		if pt, ok := pointeeType(t); ok {
			return c.isStructTypeName(pt)
		}
		return c.isStructTypeName(t) && c.addressable(x.Target)
	}
	return false
}

// lookupSymbolScope is lookupSymbol that also reports whether the symbol is
// declared at the top level (scope 0).
func (c *Checker) lookupSymbolScope(name string) (Symbol, bool, bool) {
	for i := len(c.scopes) - 1; i >= 0; i-- {
		if sym, ok := c.scopes[i][name]; ok {
			return sym, i == 0, true
		}
	}
	return Symbol{}, false, false
}

// checkPointerBinary types binary operators with a pointer operand. It
// reports false when neither operand is a pointer.
func (c *Checker) checkPointerBinary(expr *ast.BinaryExpr, left, right string) (string, bool) {
	lp, rp := isPointerType(left), isPointerType(right)
	if !lp && !rp {
		return "", false
	}
	switch expr.Op {
	case "+", "-":
		if lp && isOffsetType(right) {
			return left, true
		}
		if expr.Op == "+" && rp && isOffsetType(left) {
			c.report(expr.Span(), "pointer arithmetic is written pointer + offset", "put the pointer on the left")
			return typeError, true
		}
		c.report(expr.Span(), fmt.Sprintf("operator %s is not defined on %s and %s", expr.Op, left, right),
			"pointer arithmetic is pointer + int/long or pointer - int/long; convert with (long)p to subtract addresses")
		return typeError, true
	case "==", "!=":
		if left == right {
			return "bool", true
		}
		c.report(expr.Span(), fmt.Sprintf("cannot compare %s with %s", left, right), "compare pointers of the same type (cast with (*T)p)")
		return typeError, true
	}
	c.report(expr.Span(), fmt.Sprintf("operator %s is not defined on pointers", expr.Op), "pointers support +, - (with an int/long offset), == and !=")
	return typeError, true
}

// sizeofTypeName reads the type argument of sizeof(T): a type name, or *T.
func sizeofTypeName(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.IdentifierExpr:
		return x.Name, true
	case *ast.UnaryExpr:
		if x.Op == "*" {
			if inner, ok := sizeofTypeName(x.Expr); ok {
				return "*" + inner, true
			}
		}
	}
	return "", false
}

// checkSizeof types sizeof(T) (a long). It reports false when the call is
// not the sizeof builtin (a user function named sizeof wins).
func (c *Checker) checkSizeof(call *ast.CallExpr) (string, bool) {
	callee, ok := call.Callee.(*ast.IdentifierExpr)
	if !ok || callee.Name != "sizeof" {
		return "", false
	}
	if _, userFunc := c.functions["sizeof"]; userFunc {
		return "", false
	}
	if len(call.Args) != 1 {
		c.report(call.Span(), "sizeof expects exactly one type argument", "write sizeof(T)")
		return typeError, true
	}
	name, ok := sizeofTypeName(call.Args[0])
	if !ok {
		c.report(call.Args[0].Span(), "sizeof expects a type", "write sizeof(T) with a type name or a pointer type")
		return typeError, true
	}
	base := strings.TrimLeft(name, "*")
	switch {
	case base == "int" || base == "long" || base == "byte" || base == "bool" || base == "char" || base == "float" || base == "double":
	case c.isStructTypeName(base):
	case strings.HasPrefix(name, "*"):
	default:
		c.report(call.Args[0].Span(), fmt.Sprintf("sizeof(%s) is not supported", name), "use a primitive, pointer or struct type")
		return typeError, true
	}
	return "long", true
}

func (c *Checker) isStructTypeName(name string) bool {
	_, ok := c.structFields[name]
	return ok
}
