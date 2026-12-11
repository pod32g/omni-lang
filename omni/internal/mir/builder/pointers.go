package builder

import (
	"fmt"
	"strings"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/mir"
)

// Typed pointers (docs/spec/mir.md section 5c). Pointer values have type
// "*T". The memory operations are:
//
//	%v = ptr.load.T %p          load a T from p
//	ptr.store.T %p, %v          store v to p (no result)
//	%q = ptr.add.*T %p, %n      p + n * sizeof(T) (n is int or long)
//	%q = ptr.field.*F %p, f     address of field f of the struct p points to
//	%q = global.addr.*T @g      address of the global g
//	%n = sizeof.long T          size of T in bytes
//
// Reads and writes through pointers are plain (not volatile) accesses.

func pointee(t string) (string, bool) {
	if strings.HasPrefix(t, "*") && len(t) > 1 {
		return t[1:], true
	}
	return "", false
}

func (fb *functionBuilder) emitPtrLoad(p mirValue) mirValue {
	t, _ := pointee(p.Type)
	id := fb.fn.NextValue()
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID: id, Op: "ptr.load", Type: t, Operands: []mir.Operand{valueOperand(p.ID, p.Type)},
	})
	return mirValue{ID: id, Type: t}
}

func (fb *functionBuilder) emitPtrStore(p, v mirValue) {
	t, _ := pointee(p.Type)
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID: mir.InvalidValue, Op: "ptr.store", Type: t,
		Operands: []mir.Operand{valueOperand(p.ID, p.Type), valueOperand(v.ID, v.Type)},
	})
}

func (fb *functionBuilder) emitPtrAdd(p, n mirValue) mirValue {
	id := fb.fn.NextValue()
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID: id, Op: "ptr.add", Type: p.Type,
		Operands: []mir.Operand{valueOperand(p.ID, p.Type), valueOperand(n.ID, n.Type)},
	})
	return mirValue{ID: id, Type: p.Type}
}

func (fb *functionBuilder) emitPtrField(p mirValue, field string) (mirValue, error) {
	st, _ := pointee(p.Type)
	ft, ok := fb.fieldType(st, field)
	if !ok {
		return mirValue{}, fmt.Errorf("mir builder: %s has no field %q", st, field)
	}
	id := fb.fn.NextValue()
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID: id, Op: "ptr.field", Type: "*" + ft,
		Operands: []mir.Operand{valueOperand(p.ID, p.Type), {Kind: mir.OperandLiteral, Literal: field}},
	})
	return mirValue{ID: id, Type: "*" + ft}, nil
}

// isStructPointer reports whether t is a pointer to a declared struct.
func (fb *functionBuilder) isStructPointer(t string) bool {
	pt, ok := pointee(t)
	return ok && fb.isStructType(pt)
}

// lvalue is a lowered assignable location: memory at addr (a pointer value)
// or a value held in a register/element with a write-back (see place).
type lvalue struct {
	addr      *mirValue
	value     mirValue
	writeBack func(mirValue)
}

// lowerLvalue lowers e as a location, evaluating every subexpression once.
// Locations reached through a pointer (*p, p[i], p.f, and fields of those)
// are memory addresses; everything else is a value with an optional
// write-back, as for place.
func (fb *functionBuilder) lowerLvalue(e ast.Expr) (lvalue, error) {
	switch x := e.(type) {
	case *ast.UnaryExpr:
		if x.Op == "*" {
			p, err := fb.lowerExpr(x.Expr)
			if err != nil {
				return lvalue{}, err
			}
			return lvalue{addr: &p}, nil
		}
	case *ast.IndexExpr:
		arr, err := fb.lowerExpr(x.Target)
		if err != nil {
			return lvalue{}, err
		}
		idx, err := fb.lowerExpr(x.Index)
		if err != nil {
			return lvalue{}, err
		}
		if _, isPtr := pointee(arr.Type); isPtr {
			a := fb.emitPtrAdd(arr, idx)
			return lvalue{addr: &a}, nil
		}
		elem := fb.emitIndex(arr, idx)
		if !fb.isStructType(elem.Type) {
			return lvalue{value: elem}, nil
		}
		return lvalue{value: elem, writeBack: func(updated mirValue) {
			fb.emitIndexAssign(arr, idx, updated)
		}}, nil
	case *ast.MemberExpr:
		if ident, ok := x.Target.(*ast.IdentifierExpr); ok {
			_, isVar := fb.env[ident.Name]
			if _, isGlobal := fb.mb.globals[ident.Name]; !isVar && !isGlobal {
				// A module path (math_utils.X), not a struct variable.
				v, err := fb.lowerExpr(e)
				return lvalue{value: v}, err
			}
		}
		parent, err := fb.lowerLvalue(x.Target)
		if err != nil {
			return lvalue{}, err
		}
		if a, ok, err := fb.fieldAddr(parent, x.Member); ok || err != nil {
			return lvalue{addr: &a}, err
		}
		v, err := fb.emitMemberRead(parent.value, x.Member)
		if err != nil {
			return lvalue{}, err
		}
		if !fb.isStructType(v.Type) {
			return lvalue{value: v}, nil
		}
		pv, pwb := parent.value, parent.writeBack
		return lvalue{value: v, writeBack: func(updated mirValue) {
			fb.emitMemberAssign(pv, x.Member, updated)
			if pwb != nil {
				pwb(pv)
			}
		}}, nil
	}
	// A variable (updated in place) or a temporary.
	v, err := fb.lowerExpr(e)
	return lvalue{value: v}, err
}

// fieldAddr returns the address of field member of the struct at parent
// when that struct is in memory: parent is memory holding the struct, or
// holds (in memory or a register) a pointer to it. It reports false when
// the struct is a value.
func (fb *functionBuilder) fieldAddr(parent lvalue, member string) (mirValue, bool, error) {
	var base mirValue
	switch {
	case parent.addr != nil:
		base = *parent.addr
		if t, _ := pointee(base.Type); fb.isStructPointer(t) {
			base = fb.emitPtrLoad(base) // the field holds a pointer
		}
	case fb.isStructPointer(parent.value.Type):
		base = parent.value
	default:
		return mirValue{}, false, nil
	}
	a, err := fb.emitPtrField(base, member)
	return a, true, err
}

func (fb *functionBuilder) emitIndexAssign(arr, idx, v mirValue) {
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID: fb.fn.NextValue(), Op: "index.assign", Type: v.Type,
		Operands: []mir.Operand{valueOperand(arr.ID, arr.Type), valueOperand(idx.ID, idx.Type), valueOperand(v.ID, v.Type)},
	})
}

// lowerAddressOf lowers &e: the address of a global, of memory reached
// through a pointer, or of a field of either.
func (fb *functionBuilder) lowerAddressOf(e ast.Expr) (mirValue, error) {
	switch x := e.(type) {
	case *ast.IdentifierExpr:
		if _, isLocal := fb.env[x.Name]; !isLocal {
			if g, isGlobal := fb.mb.globals[x.Name]; isGlobal {
				id := fb.fn.NextValue()
				fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
					ID: id, Op: "global.addr", Type: "*" + g.Type,
					Operands: []mir.Operand{{Kind: mir.OperandLiteral, Literal: g.Name}},
				})
				return mirValue{ID: id, Type: "*" + g.Type}, nil
			}
		}
	case *ast.UnaryExpr:
		if x.Op == "*" {
			return fb.lowerExpr(x.Expr)
		}
	case *ast.IndexExpr:
		if t, ok := fb.staticType(x.Target); ok && strings.HasPrefix(t, "*") {
			p, err := fb.lowerExpr(x.Target)
			if err != nil {
				return mirValue{}, err
			}
			n, err := fb.lowerExpr(x.Index)
			if err != nil {
				return mirValue{}, err
			}
			return fb.emitPtrAdd(p, n), nil
		}
	case *ast.MemberExpr:
		var base mirValue
		var err error
		if t, ok := fb.staticType(x.Target); ok && fb.isStructPointer(t) {
			base, err = fb.lowerExpr(x.Target)
		} else {
			base, err = fb.lowerAddressOf(x.Target)
		}
		if err != nil {
			return mirValue{}, err
		}
		return fb.emitPtrField(base, x.Member)
	}
	pos := e.Span().Start
	return mirValue{}, fmt.Errorf("mir builder: %d:%d: cannot take the address of this expression: only globals and memory reached through pointers have addresses", pos.Line, pos.Column)
}

// lowerMemoryIncrement lowers x++ / x-- where x is memory reached through a
// pointer (*p, p[i], p.f): load, add or subtract one, store.
func (fb *functionBuilder) lowerMemoryIncrement(stmt *ast.IncrementStmt) error {
	lv, err := fb.lowerLvalue(stmt.Target)
	if err != nil {
		return err
	}
	if lv.addr == nil {
		return fmt.Errorf("mir builder: increment target must be a variable or memory reached through a pointer")
	}
	old := fb.emitPtrLoad(*lv.addr)
	var next mirValue
	if _, isPtr := pointee(old.Type); isPtr {
		next = fb.emitPtrStep(old, stmt.Op)
	} else {
		if old.Type != "int" && old.Type != "long" && old.Type != "byte" {
			return fmt.Errorf("mir builder: cannot increment a %s", old.Type)
		}
		one := fb.emitConst(old.Type, "1")
		op := map[string]string{"++": "add", "--": "sub"}[stmt.Op]
		id := fb.fn.NextValue()
		fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
			ID: id, Op: op, Type: old.Type,
			Operands: []mir.Operand{valueOperand(old.ID, old.Type), valueOperand(one.ID, one.Type)},
		})
		next = mirValue{ID: id, Type: old.Type}
	}
	fb.emitPtrStore(*lv.addr, next)
	return nil
}

// emitPtrStep returns p + 1 (op "++") or p - 1 (op "--").
func (fb *functionBuilder) emitPtrStep(p mirValue, op string) mirValue {
	lit := "1"
	if op == "--" {
		lit = "-1"
	}
	return fb.emitPtrAdd(p, fb.emitConst("long", lit))
}

func (fb *functionBuilder) emitConst(typ, lit string) mirValue {
	id := fb.fn.NextValue()
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID: id, Op: "const", Type: typ, Operands: []mir.Operand{{Kind: mir.OperandLiteral, Literal: lit, Type: typ}},
	})
	return mirValue{ID: id, Type: typ}
}

// emitSizeof lowers sizeof(T); it reports false when call is not the
// builtin (a user function named sizeof takes precedence).
func (fb *functionBuilder) emitSizeof(call *ast.CallExpr) (mirValue, bool, error) {
	callee, ok := call.Callee.(*ast.IdentifierExpr)
	if !ok || callee.Name != "sizeof" || len(call.Args) != 1 {
		return mirValue{}, false, nil
	}
	if _, user := fb.sigs["sizeof"]; user {
		return mirValue{}, false, nil
	}
	name, ok := sizeofType(call.Args[0])
	if !ok {
		return mirValue{}, true, fmt.Errorf("mir builder: sizeof expects a type")
	}
	return fb.emitSizeofType(name), true, nil
}

func (fb *functionBuilder) emitSizeofType(name string) mirValue {
	if def, isStruct := fb.resolveStruct(name); isStruct {
		name = def.Name
	}
	id := fb.fn.NextValue()
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID: id, Op: "sizeof", Type: "long", Operands: []mir.Operand{{Kind: mir.OperandLiteral, Literal: name}},
	})
	return mirValue{ID: id, Type: "long"}
}

func sizeofType(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.IdentifierExpr:
		return x.Name, true
	case *ast.UnaryExpr:
		if x.Op == "*" {
			if inner, ok := sizeofType(x.Expr); ok {
				return "*" + inner, true
			}
		}
	}
	return "", false
}

// staticType gives the type of simple expressions (variables, globals,
// derefs, index and member chains, casts) without lowering them.
func (fb *functionBuilder) staticType(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.IdentifierExpr:
		if sym, ok := fb.env[x.Name]; ok {
			return sym.Type, true
		}
		if g, ok := fb.mb.globals[x.Name]; ok {
			return g.Type, true
		}
	case *ast.UnaryExpr:
		if x.Op == "*" {
			if t, ok := fb.staticType(x.Expr); ok {
				return pointee(t)
			}
		}
	case *ast.IndexExpr:
		if t, ok := fb.staticType(x.Target); ok {
			if pt, isPtr := pointee(t); isPtr {
				return pt, true
			}
			if strings.HasPrefix(t, "array<") && strings.HasSuffix(t, ">") {
				return strings.TrimSpace(t[len("array<") : len(t)-1]), true
			}
		}
	case *ast.MemberExpr:
		if t, ok := fb.staticType(x.Target); ok {
			if pt, isPtr := pointee(t); isPtr {
				t = pt
			}
			return fb.fieldType(t, x.Member)
		}
	case *ast.CastExpr:
		return typeExprToString(x.Type), true
	}
	return "", false
}
