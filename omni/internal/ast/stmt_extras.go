package ast

import "github.com/omni-lang/omni/internal/lexer"

// ShortVarDeclStmt captures `name:Type = expr` used in for init clauses.
type ShortVarDeclStmt struct {
	SpanInfo lexer.Span
	Name     string
	Type     *TypeExpr
	Value    Expr
}

func (s *ShortVarDeclStmt) Span() lexer.Span { return s.SpanInfo }
func (s *ShortVarDeclStmt) node()            {}
func (s *ShortVarDeclStmt) stmt()            {}

// BindingStmt models `let`/`var` declarations inside blocks.
type BindingStmt struct {
	SpanInfo lexer.Span
	Mutable  bool
	Name     string
	Type     *TypeExpr
	Value    Expr
}

func (s *BindingStmt) Span() lexer.Span { return s.SpanInfo }
func (s *BindingStmt) node()            {}
func (s *BindingStmt) stmt()            {}

// AssignmentStmt wraps an assignment expression as a statement.
type AssignmentStmt struct {
	SpanInfo lexer.Span
	Left     Expr
	Right    Expr
}

func (s *AssignmentStmt) Span() lexer.Span { return s.SpanInfo }
func (s *AssignmentStmt) node()            {}
func (s *AssignmentStmt) stmt()            {}

// IncrementStmt represents postfix increments/decrements as statements.
type IncrementStmt struct {
	SpanInfo lexer.Span
	Target   Expr
	Op       string
}

func (s *IncrementStmt) Span() lexer.Span { return s.SpanInfo }
func (s *IncrementStmt) node()            {}
func (s *IncrementStmt) stmt()            {}

// CastIntLiteral reports whether a cast's operand is an integer literal,
// optionally negated (`(long)5`, `(long)-5`, `(int)0xFF`). Such literals take
// the cast's target type instead of defaulting to int.
func CastIntLiteral(e *CastExpr) (lit *LiteralExpr, negated bool, ok bool) {
	expr := e.Expr
	if u, isUnary := expr.(*UnaryExpr); isUnary && u.Op == "-" {
		negated = true
		expr = u.Expr
	}
	l, isLit := expr.(*LiteralExpr)
	if !isLit {
		return nil, false, false
	}
	switch l.Kind {
	case LiteralInt, LiteralHex, LiteralBinary:
		return l, negated, true
	}
	return nil, false, false
}
