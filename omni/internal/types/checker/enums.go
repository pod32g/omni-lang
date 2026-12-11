package checker

import (
	"sort"
	"strconv"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/lexer"
)

// enumNameFunc is the generated function returning the name of a member of
// enum typ.
func enumNameFunc(typ string) string {
	return "__enum_name_" + typ
}

// enumToString rewrites *expr, a value of enum type typ printed or
// concatenated as a string, into a call of the generated function returning
// the member's name.
func (c *Checker) enumToString(expr *ast.Expr, typ string) string {
	if c.enumNamesUsed == nil {
		c.enumNamesUsed = make(map[string]bool)
	}
	c.enumNamesUsed[typ] = true
	span := (*expr).Span()
	*expr = &ast.CallExpr{
		SpanInfo:   span,
		Callee:     &ast.IdentifierExpr{SpanInfo: span, Name: enumNameFunc(typ)},
		Args:       []ast.Expr{*expr},
		ResultType: "string",
	}
	return "string"
}

// addEnumNameFuncs appends, for every enum whose values are converted to
// strings, `func __enum_name_E(v: E): string` returning the member name:
//
//	if v == E.A { return "A" } ... return "?"
func (c *Checker) addEnumNameFuncs(mod *ast.Module) {
	names := make([]string, 0, len(c.enumNamesUsed))
	for name := range c.enumNamesUsed {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		var span lexer.Span
		for _, d := range mod.Decls {
			if e, ok := d.(*ast.EnumDecl); ok && e.Name == name {
				span = e.SpanInfo
			}
		}
		str := func(s string) ast.Expr {
			return &ast.LiteralExpr{SpanInfo: span, Kind: ast.LiteralString, Value: strconv.Quote(s)}
		}
		body := &ast.BlockStmt{SpanInfo: span}
		for _, member := range c.enums[name] {
			body.Statements = append(body.Statements, &ast.IfStmt{
				SpanInfo: span,
				Cond: &ast.BinaryExpr{
					SpanInfo: span,
					Left:     &ast.IdentifierExpr{SpanInfo: span, Name: "v"},
					Op:       "==",
					Right:    &ast.MemberExpr{SpanInfo: span, Target: &ast.IdentifierExpr{SpanInfo: span, Name: name}, Member: member},
				},
				Then: &ast.BlockStmt{SpanInfo: span, Statements: []ast.Stmt{&ast.ReturnStmt{SpanInfo: span, Value: str(member)}}},
			})
		}
		body.Statements = append(body.Statements, &ast.ReturnStmt{SpanInfo: span, Value: str("?")})
		mod.Decls = append(mod.Decls, &ast.FuncDecl{
			SpanInfo: span,
			Name:     enumNameFunc(name),
			Params:   []ast.Param{{Name: "v", Type: &ast.TypeExpr{SpanInfo: span, Name: name}, Span: span}},
			Return:   &ast.TypeExpr{SpanInfo: span, Name: "string"},
			Body:     body,
		})
	}
}
