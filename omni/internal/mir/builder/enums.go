package builder

import (
	"strconv"
	"strings"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/mir"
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

// typeString renders a type expression for MIR, with enum types lowered to
// their representation, int.
func (mb *moduleBuilder) typeString(t *ast.TypeExpr) string {
	return mb.eraseEnums(typeExprToString(t))
}

// eraseEnums replaces every enum type name in a type string by int
// (Color -> int, array<Color> -> array<int>).
func (mb *moduleBuilder) eraseEnums(typ string) string {
	if len(mb.enums) == 0 {
		return typ
	}
	var b strings.Builder
	start := -1
	flush := func(end int) {
		if start < 0 {
			return
		}
		word := typ[start:end]
		if _, isEnum := mb.enums[word]; isEnum {
			word = "int"
		}
		b.WriteString(word)
		start = -1
	}
	for i := 0; i < len(typ); i++ {
		c := typ[i]
		if c == '_' || c == '.' || c >= 0x80 || (c >= '0' && c <= '9') || (c|0x20 >= 'a' && c|0x20 <= 'z') {
			if start < 0 {
				start = i
			}
			continue
		}
		flush(i)
		b.WriteByte(c)
	}
	flush(len(typ))
	return b.String()
}

// enumMember resolves `E.Member` for a declared enum E that is not shadowed
// by a local variable.
func (fb *functionBuilder) enumMember(e *ast.MemberExpr) (int, bool) {
	ident, ok := e.Target.(*ast.IdentifierExpr)
	if !ok {
		return 0, false
	}
	members, isEnum := fb.mb.enums[ident.Name]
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
