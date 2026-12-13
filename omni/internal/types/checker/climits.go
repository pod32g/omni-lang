package checker

import (
	"fmt"
	"strings"

	"github.com/omni-lang/omni/internal/lexer"
	"github.com/omni-lang/omni/internal/types"
)

// Target says what will run a program.
type Target struct {
	// C: the C backend, hosted or freestanding. It gives every value the C
	// type of its static type, so it has no code for values whose type is
	// only known at run time, nor for a function body shared by several
	// types. The VM runs both.
	C bool
	// StdNames are the namespaces std modules are imported under, such as
	// "io" after `import std.io as io`.
	StdNames map[string]string
}

// stdName returns the qualified name of a std function (std.io.println for
// io.println), or "" if fn is not one.
func (t Target) stdName(fn string) string {
	if strings.HasPrefix(fn, "std.") {
		return fn
	}
	if i := strings.LastIndex(fn, "."); i > 0 && t.StdNames[fn[:i]] != "" {
		return t.StdNames[fn[:i]] + fn[i:]
	}
	return ""
}

// needsVM reports a use of a feature that only the VM has, if the program is
// compiled to C.
func (c *Checker) needsVM(span lexer.Span, what, hint string) {
	// The body of an imported function is not in this file; its calls are
	// reported where they are made.
	if ctx := c.currentFunctionContext(); !c.target.C || ctx != nil && strings.Contains(ctx.Name, ".") {
		return
	}
	c.report(span, what+" is not supported by the C backend", hint)
}

// isDynamic reports whether values of type t have a type of their own: t is
// any or a union, or holds one. (A function type that mentions one is a plain
// function; the limits apply to its calls.)
func (c *Checker) isDynamic(t string) bool {
	if types.IsFunc(t) {
		return false
	}
	if t == "any" || len(types.UnionMembers(t)) > 1 {
		return true
	}
	_, args, _ := types.Generic(strings.TrimSuffix(t, "?"))
	for _, arg := range args {
		if c.isDynamic(arg) {
			return true
		}
	}
	return false
}

const dynamicHint = "use a type with one representation, or run the program with omnir"

// checkStorable reports a variable or field of type t that the C backend
// cannot represent. An immutable variable is represented as its initialiser,
// and a map<K, any> tags its values, so those are fine.
func (c *Checker) checkStorable(span lexer.Span, t string, mutable bool) {
	if !c.isDynamic(t) {
		return
	}
	if _, v, ok := types.MapOf(t); ok && v == "any" {
		return
	}
	_, isArray := arrayElementType(t)
	_, _, isMap := mapTypes(t)
	if mutable || isArray || isMap {
		c.needsVM(span, fmt.Sprintf("storing values of type %s", t), dynamicHint)
	}
}

// checkCallable reports a call of a non-std function whose parameters or
// result the C backend cannot represent.
func (c *Checker) checkCallable(span lexer.Span, name string, params []string, result string) {
	if c.target.stdName(name) != "" {
		return
	}
	for _, t := range append([]string{result}, params...) {
		if _, v, ok := types.MapOf(t); c.isDynamic(t) && !(ok && v == "any") {
			c.needsVM(span, fmt.Sprintf("a function with a parameter or result of type %s", t), dynamicHint)
			return
		}
	}
}
