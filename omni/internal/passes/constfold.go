package passes

import (
	"math"
	"strconv"
	"strings"

	"github.com/omni-lang/omni/internal/mir"
)

// Constant folding.
//
// Correctness argument (see also docs/spec/mir.md):
//
//   - MIR values are SSA except for *registers*: values that are the target
//     (operand 0) of an `assign`. A register's contents change over time, so a
//     register is never treated as a constant, even when its defining
//     instruction is a `const` (this was the "loop variable" miscompile of the
//     old folder: `var i = 0` loop counters were folded to 0).
//   - Every other value is defined by exactly one instruction and the verifier
//     guarantees that definition dominates every use, so a use always observes
//     the value computed by the dominating definition. If that definition is
//     `const c`, every use observes c.
//   - An instruction whose operands are all constants is replaced *in place*
//     by `const` with the same ValueID and type. Uses are not rewritten, so the
//     transformation is local: it is correct iff evalOp computes exactly what
//     the operation computes at run time. Folding a register's defining
//     instruction in place is also correct (it still initialises the register
//     to the same value at the same point); such results are just not
//     propagated further.
//   - evalOp implements the language semantics exactly: int is 32-bit and
//     long 64-bit two's complement with wrapping; byte is 8-bit unsigned;
//     `/` and `%` truncate toward zero; INT_MIN / -1 == INT_MIN and
//     INT_MIN % -1 == 0; division or modulo by zero is never folded (it is a
//     run-time panic); shifts are folded only for counts in [0, width).
//     Float (binary64) add/sub/mul/div/neg and comparisons are folded only when
//     the result is finite; Go float64 operations are IEEE-754 round-to-nearest
//     like C double, and each fold is a single operation, so no fused
//     multiply-add can occur.
//   - Only results of type int, float, double and bool are materialised as
//     `const`, because those are the const types both backends implement
//     (the C backend has no const case for long or byte).

// cval is a typed compile-time constant.
type cval struct {
	typ string // int, long, byte, float, double, bool
	i   int64  // int/long/byte value (already normalised to its width)
	f   float64
	b   bool
}

func isIntType(t string) bool   { return t == "int" || t == "long" || t == "byte" }
func isFloatType(t string) bool { return t == "float" || t == "double" }

// wrap normalises an integer to the width of typ (two's complement for int and
// long, unsigned 8-bit for byte).
func wrap(typ string, v int64) int64 {
	switch typ {
	case "int":
		return int64(int32(v))
	case "byte":
		return int64(uint8(v))
	default:
		return v
	}
}

func intWidth(typ string) int64 {
	switch typ {
	case "int":
		return 32
	case "byte":
		return 8
	default:
		return 64
	}
}

// parseIntLiteral parses decimal, 0x hex and 0b binary integer literals with
// an optional leading minus sign. Anything else (e.g. digit separators) is
// rejected so we never guess at a literal's meaning.
func parseIntLiteral(lit string) (int64, bool) {
	s := lit
	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	base := 10
	switch {
	case strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X"):
		base, s = 16, s[2:]
	case strings.HasPrefix(s, "0b") || strings.HasPrefix(s, "0B"):
		base, s = 2, s[2:]
	}
	if s == "" || strings.ContainsAny(s, "_+-") {
		return 0, false
	}
	u, err := strconv.ParseUint(s, base, 64)
	if err != nil {
		return 0, false
	}
	if neg {
		if u > 1<<63 {
			return 0, false
		}
		return -int64(u), true
	}
	if u > math.MaxInt64 {
		return 0, false
	}
	return int64(u), true
}

// parseConst interprets a literal of the given type. Integers must be in range
// for their type: an out-of-range literal is left for the backend to handle.
func parseConst(typ, lit string) (cval, bool) {
	switch {
	case isIntType(typ):
		v, ok := parseIntLiteral(lit)
		if !ok || wrap(typ, v) != v {
			return cval{}, false
		}
		return cval{typ: typ, i: v}, true
	case isFloatType(typ):
		if strings.ContainsAny(lit, "_xXpP") {
			return cval{}, false
		}
		f, err := strconv.ParseFloat(lit, 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			return cval{}, false
		}
		return cval{typ: typ, f: f}, true
	case typ == "bool":
		switch lit {
		case "true":
			return cval{typ: typ, b: true}, true
		case "false":
			return cval{typ: typ, b: false}, true
		}
	}
	return cval{}, false
}

// literal renders a constant in the form both backends parse identically.
func (c cval) literal() string {
	switch {
	case isIntType(c.typ):
		return strconv.FormatInt(c.i, 10)
	case isFloatType(c.typ):
		s := strconv.FormatFloat(c.f, 'g', -1, 64)
		if !strings.ContainsAny(s, ".eEnN") {
			s += ".0" // keep it a floating literal in C (and -0 -> -0.0)
		}
		return s
	default:
		return strconv.FormatBool(c.b)
	}
}

// materializable reports whether a constant of this type may be emitted as a
// `const` instruction (see the package comment above).
func materializable(typ string) bool {
	return typ == "int" || typ == "bool" || isFloatType(typ)
}

func boolC(b bool) cval { return cval{typ: "bool", b: b} }

// evalOp evaluates op over constant operands with OmniLang semantics. It
// reports false when the operation must not be folded.
func evalOp(op string, args []cval) (cval, bool) {
	switch len(args) {
	case 1:
		return evalUnary(op, args[0])
	case 2:
		if args[0].typ != args[1].typ {
			return cval{}, false
		}
		return evalBinary(op, args[0], args[1])
	}
	return cval{}, false
}

func evalUnary(op string, a cval) (cval, bool) {
	switch {
	case isIntType(a.typ):
		switch op {
		case "neg":
			return cval{typ: a.typ, i: wrap(a.typ, -a.i)}, true
		case "bitnot":
			return cval{typ: a.typ, i: wrap(a.typ, ^a.i)}, true
		}
	case isFloatType(a.typ):
		if op == "neg" {
			return cval{typ: a.typ, f: -a.f}, true
		}
	case a.typ == "bool":
		if op == "not" {
			return boolC(!a.b), true
		}
	}
	return cval{}, false
}

func evalBinary(op string, a, b cval) (cval, bool) {
	t := a.typ
	switch {
	case isIntType(t):
		x, y := a.i, b.i
		switch op {
		case "add":
			return cval{typ: t, i: wrap(t, x+y)}, true
		case "sub":
			return cval{typ: t, i: wrap(t, x-y)}, true
		case "mul":
			// For long, Go's int64 multiplication wraps like two's complement.
			return cval{typ: t, i: wrap(t, x*y)}, true
		case "div", "mod":
			if y == 0 {
				return cval{}, false // run-time panic: never fold
			}
			if y == -1 {
				// x / -1 == -x (wrapping: MIN / -1 == MIN); x % -1 == 0.
				// Handled explicitly because Go's MinInt64 / -1 is MinInt64
				// but we do not want to rely on that for clarity.
				if op == "div" {
					return cval{typ: t, i: wrap(t, -x)}, true
				}
				return cval{typ: t, i: 0}, true
			}
			if op == "div" {
				return cval{typ: t, i: wrap(t, x/y)}, true // Go truncates toward zero
			}
			return cval{typ: t, i: wrap(t, x%y)}, true // sign of the dividend, like C
		case "bitand":
			return cval{typ: t, i: wrap(t, x&y)}, true
		case "bitor":
			return cval{typ: t, i: wrap(t, x|y)}, true
		case "bitxor":
			return cval{typ: t, i: wrap(t, x^y)}, true
		case "lshift":
			if y < 0 || y >= intWidth(t) {
				return cval{}, false
			}
			return cval{typ: t, i: wrap(t, int64(uint64(x)<<uint(y)))}, true
		case "rshift":
			if y < 0 || y >= intWidth(t) {
				return cval{}, false
			}
			// int/long: arithmetic shift; byte values are non-negative, so
			// this is a logical shift for byte.
			return cval{typ: t, i: wrap(t, x>>uint(y))}, true
		case "cmp.eq":
			return boolC(x == y), true
		case "cmp.neq":
			return boolC(x != y), true
		case "cmp.lt":
			return boolC(x < y), true
		case "cmp.lte":
			return boolC(x <= y), true
		case "cmp.gt":
			return boolC(x > y), true
		case "cmp.gte":
			return boolC(x >= y), true
		}
	case isFloatType(t):
		x, y := a.f, b.f
		var r float64
		switch op {
		case "add":
			r = x + y
		case "sub":
			r = x - y
		case "mul":
			r = x * y
		case "div":
			if y == 0 {
				return cval{}, false
			}
			r = x / y
		case "cmp.eq":
			return boolC(x == y), true
		case "cmp.neq":
			return boolC(x != y), true
		case "cmp.lt":
			return boolC(x < y), true
		case "cmp.lte":
			return boolC(x <= y), true
		case "cmp.gt":
			return boolC(x > y), true
		case "cmp.gte":
			return boolC(x >= y), true
		default:
			return cval{}, false
		}
		r = float64(r) // explicit rounding to binary64 (forbids fusion)
		if math.IsInf(r, 0) || math.IsNaN(r) {
			return cval{}, false
		}
		return cval{typ: t, f: r}, true
	case t == "bool":
		x, y := a.b, b.b
		switch op {
		case "and":
			return boolC(x && y), true
		case "or":
			return boolC(x || y), true
		case "cmp.eq":
			return boolC(x == y), true
		case "cmp.neq":
			return boolC(x != y), true
		}
	}
	return cval{}, false
}

// foldableOps lists the ops constant folding may evaluate.
var foldableOps = map[string]bool{
	"add": true, "sub": true, "mul": true, "div": true, "mod": true,
	"bitand": true, "bitor": true, "bitxor": true, "lshift": true, "rshift": true,
	"cmp.eq": true, "cmp.neq": true, "cmp.lt": true, "cmp.lte": true, "cmp.gt": true, "cmp.gte": true,
	"and": true, "or": true, "neg": true, "not": true, "bitnot": true,
}

// registers returns the set of values that are assign targets.
func registers(fn *mir.Function) map[mir.ValueID]bool {
	regs := make(map[mir.ValueID]bool)
	for _, b := range fn.Blocks {
		for _, inst := range b.Instructions {
			if inst.Op == "assign" && len(inst.Operands) > 0 && inst.Operands[0].Kind == mir.OperandValue {
				regs[inst.Operands[0].Value] = true
			}
		}
	}
	return regs
}

// constantsOf returns the non-register values defined by a literal `const`.
func constantsOf(fn *mir.Function, regs map[mir.ValueID]bool) map[mir.ValueID]cval {
	consts := make(map[mir.ValueID]cval)
	for _, b := range fn.Blocks {
		for _, inst := range b.Instructions {
			if inst.Op != "const" || inst.ID == mir.InvalidValue || regs[inst.ID] || len(inst.Operands) != 1 {
				continue
			}
			if c, ok := parseConst(inst.Type, inst.Operands[0].Literal); ok && inst.Operands[0].Kind == mir.OperandLiteral {
				consts[inst.ID] = c
			}
		}
	}
	return consts
}

// operandConst resolves an operand to a constant if it is a typed literal or
// a non-register value defined by a const.
func operandConst(op mir.Operand, consts map[mir.ValueID]cval) (cval, bool) {
	switch op.Kind {
	case mir.OperandLiteral:
		return parseConst(op.Type, op.Literal)
	case mir.OperandValue:
		c, ok := consts[op.Value]
		return c, ok
	}
	return cval{}, false
}

// resultType checks the instruction's declared type against the folded value
// and returns it; mismatches (e.g. builder type inference gaps) are not folded.
func resultTypeOK(inst mir.Instruction, r cval) bool {
	if inst.Type == r.typ {
		return true
	}
	// float and double are the same binary64 type.
	return isFloatType(inst.Type) && isFloatType(r.typ)
}

// ConstFoldFunction folds pure instructions with constant operands into
// `const` instructions. Blocks are visited in reverse post-order so chains of
// constants fold in one invocation.
func ConstFoldFunction(fn *mir.Function) bool {
	regs := registers(fn)
	consts := constantsOf(fn, regs)
	g := buildCFG(fn)
	changed := false
	for _, bi := range g.rpo {
		block := fn.Blocks[bi]
		for i := range block.Instructions {
			inst := &block.Instructions[i]
			if !foldableOps[inst.Op] || inst.ID == mir.InvalidValue {
				continue
			}
			args := make([]cval, 0, len(inst.Operands))
			ok := true
			for _, op := range inst.Operands {
				c, isConst := operandConst(op, consts)
				if !isConst {
					ok = false
					break
				}
				args = append(args, c)
			}
			if !ok {
				continue
			}
			r, ok := evalOp(inst.Op, args)
			if !ok || !materializable(r.typ) || !resultTypeOK(*inst, r) {
				continue
			}
			r.typ = inst.Type
			*inst = mir.Instruction{
				ID:       inst.ID,
				Op:       "const",
				Type:     inst.Type,
				Operands: []mir.Operand{{Kind: mir.OperandLiteral, Literal: r.literal(), Type: inst.Type}},
			}
			if !regs[inst.ID] {
				consts[inst.ID] = r
			}
			changed = true
		}
	}
	return changed
}

// ConstFold runs constant folding over every function of the module.
func ConstFold(mod *mir.Module) {
	if mod == nil {
		return
	}
	for _, fn := range mod.Functions {
		if fn != nil && !fn.Extern && len(fn.Blocks) > 0 {
			ConstFoldFunction(fn)
		}
	}
}
