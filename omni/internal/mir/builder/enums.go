package builder

import (
	"strconv"
	"strings"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/mir"
	"github.com/omni-lang/omni/internal/types"
)

// Enum values are int32 ordinals (docs/spec/semantics.md): an enum type is
// lowered as int and `E.Member` as a const.int of the member's position.

// collectEnums records the members of every enum declared in the module.
func (mb *moduleBuilder) collectEnums(mod *ast.Module) {
	for _, decl := range mod.Decls {
		e, ok := decl.(*ast.EnumDecl)
		if !ok {
			continue
		}
		if mb.enums == nil {
			mb.enums = make(map[string]map[string]int)
		}
		members := make(map[string]int, len(e.Variants))
		for _, v := range e.Variants {
			if _, dup := members[v.Name]; !dup {
				members[v.Name] = len(members)
			}
		}
		mb.enums[e.Name] = members
	}
}

// collectAliases records the module's type aliases.
func (mb *moduleBuilder) collectAliases(mod *ast.Module) {
	mb.aliases = make(map[string]mir.Struct)
	for _, decl := range mod.Decls {
		if a, ok := decl.(*ast.TypeAliasDecl); ok && a.Type != nil {
			mb.enter(a.Name)
			target := types.Rewrite(typeExprToString(a.Type), mb.resolveType)
			mb.aliases[a.Name] = mir.Struct{Name: a.Name, TypeParams: a.TypeParams, Fields: []mir.StructField{{Type: target}}}
		}
	}
}

// typeString renders a type expression for MIR (see mirType).
func (mb *moduleBuilder) typeString(t *ast.TypeExpr) string {
	return mb.mirType(typeExprToString(t))
}

// mirType converts a type as the program writes it to the type MIR uses: in
// canonical spelling, with type aliases expanded, and enum and optional types
// lowered to their representation (array<Color?> -> array<int>).
func (mb *moduleBuilder) mirType(typ string) string {
	// null cannot be stored in a T? yet (the checker says so), so it is
	// represented as a T.
	return strings.ReplaceAll(mb.expandType(typ, 0), "?", "")
}

func (mb *moduleBuilder) expandType(typ string, depth int) string {
	if depth > 32 {
		return typ // a recursive alias; the checker reports those
	}
	return types.Rewrite(typ, func(t string) string {
		t = mb.resolveType(t)
		if _, isEnum := mb.enums[t]; isEnum {
			return "int"
		}
		base, args, _ := types.Generic(t)
		if a, isAlias := mb.aliases[base]; isAlias && len(a.TypeParams) == len(args) {
			return mb.expandType(types.Substitute(a.Fields[0].Type, a.TypeParams, args), depth+1)
		}
		return t
	})
}

// resolveType is resolve for a type that may have type arguments.
func (mb *moduleBuilder) resolveType(t string) string {
	base, _, _ := types.Generic(t)
	return mb.resolve(base) + t[len(base):]
}

// enumMember resolves `E.Member` for a declared enum E that is not shadowed
// by a local variable.
func (fb *functionBuilder) enumMember(e *ast.MemberExpr) (int, bool) {
	ident, ok := e.Target.(*ast.IdentifierExpr)
	if !ok {
		return 0, false
	}
	members, isEnum := fb.mb.enums[fb.mb.resolve(ident.Name)]
	if !isEnum {
		return 0, false
	}
	if _, shadowed := fb.env[ident.Name]; shadowed {
		return 0, false
	}
	ordinal, ok := members[e.Member]
	return ordinal, ok
}

// emitEnumMember emits the ordinal of an enum member as a const.int.
func (fb *functionBuilder) emitEnumMember(ordinal int) mirValue {
	id := fb.fn.NextValue()
	lit := mir.Operand{Kind: mir.OperandLiteral, Literal: strconv.Itoa(ordinal), Type: "int"}
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID: id, Op: "const", Type: "int", Operands: []mir.Operand{lit},
	})
	return mirValue{ID: id, Type: "int"}
}
