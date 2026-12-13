package passes

import (
	"fmt"
	"strings"

	"github.com/omni-lang/omni/internal/mir"
	"github.com/omni-lang/omni/internal/types"
)

// The MIR verifier. The rules enforced here are documented in
// docs/spec/mir.md ("Invariants"). In short, for every non-extern function:
//
//   - it has a name, at least one block, unique non-empty block names;
//   - every block ends in exactly one known terminator (ret/br/cbr) whose
//     branch targets exist; ret carries a value iff the function is non-void;
//   - every instruction uses a known op with the expected operand shape;
//   - every ValueID is defined exactly once (parameter or instruction result)
//     and every use refers to a defined value;
//   - in blocks reachable from entry, every use is dominated by its definition
//     (same block: defined earlier; otherwise the defining block dominates);
//   - phi nodes appear first in their block and list each predecessor exactly
//     once;
//   - globals have unique names and valid initialisers; global.load/store
//     name an existing global with its declared type, and stores only target
//     `var` globals.
//
// Mutable variables are "registers" overwritten by `assign`; the register's
// defining instruction must still dominate every read and every assign, so the
// dominance rule applies to them unchanged (see docs/spec/mir.md).

// opShape describes the operand shape of an instruction op.
type opShape struct {
	min, max int // operand count bounds; max < 0 means unbounded
	check    func(inst mir.Instruction) error
}

var opShapes = map[string]opShape{
	"const": {1, 1, func(inst mir.Instruction) error {
		if inst.Operands[0].Kind != mir.OperandLiteral {
			return fmt.Errorf("const operand must be a literal")
		}
		return nil
	}},
	"add": {2, 2, nil}, "sub": {2, 2, nil}, "mul": {2, 2, nil}, "div": {2, 2, nil}, "mod": {2, 2, nil},
	"bitand": {2, 2, nil}, "bitor": {2, 2, nil}, "bitxor": {2, 2, nil}, "lshift": {2, 2, nil}, "rshift": {2, 2, nil},
	"strcat": {2, 2, nil},
	"cmp.eq": {2, 2, nil}, "cmp.neq": {2, 2, nil}, "cmp.lt": {2, 2, nil}, "cmp.lte": {2, 2, nil}, "cmp.gt": {2, 2, nil}, "cmp.gte": {2, 2, nil},
	"and": {2, 2, nil}, "or": {2, 2, nil},
	"neg": {1, 1, nil}, "not": {1, 1, nil}, "bitnot": {1, 1, nil},
	"cast":  {1, 1, nil},
	"await": {1, 1, nil},
	"throw": {1, 1, nil},
	"assign": {2, 2, func(inst mir.Instruction) error {
		if inst.Operands[0].Kind != mir.OperandValue {
			return fmt.Errorf("assign target must be a value register")
		}
		return nil
	}},
	"index":         {2, 2, nil},
	"index.assign":  {3, 3, nil},
	"member":        {2, 2, literalAt(1, "member field name")},
	"member.assign": {3, 3, literalAt(1, "member.assign field name")},
	"struct.init": {1, -1, func(inst mir.Instruction) error {
		if inst.Operands[0].Kind != mir.OperandLiteral {
			return fmt.Errorf("struct.init type name must be a literal")
		}
		if len(inst.Operands)%2 != 1 {
			return fmt.Errorf("struct.init expects type name followed by (field, value) pairs")
		}
		for i := 1; i < len(inst.Operands); i += 2 {
			if inst.Operands[i].Kind != mir.OperandLiteral {
				return fmt.Errorf("struct.init field name must be a literal")
			}
		}
		return nil
	}},
	"array.init": {0, -1, nil},
	"map.init": {0, -1, func(inst mir.Instruction) error {
		if len(inst.Operands)%2 != 0 {
			return fmt.Errorf("map.init expects (key, value) pairs")
		}
		return nil
	}},
	"call":        {1, -1, literalAt(0, "call callee")},
	"call.int":    {1, -1, literalAt(0, "call callee")},
	"call.void":   {1, -1, literalAt(0, "call callee")},
	"call.string": {1, -1, literalAt(0, "call callee")},
	"call.bool":   {1, -1, literalAt(0, "call callee")},
	"func.ref":    {1, 1, literalAt(0, "func.ref function name")},
	"func.call": {1, -1, func(inst mir.Instruction) error {
		if inst.Operands[0].Kind != mir.OperandValue {
			return fmt.Errorf("func.call callee must be a value")
		}
		return nil
	}},
	"try.push":    {1, 1, literalAt(0, "try.push handler block")},
	"try.pop":     {0, 0, nil},
	"catch.value": {0, 0, nil},
	"global.load": {1, 1, literalAt(0, "global.load global name")},
	"global.addr": {1, 1, literalAt(0, "global.addr global name")},
	"ptr.load":    {1, 1, valueAt(0, "ptr.load address")},
	"ptr.store":   {2, 2, valueAt(0, "ptr.store address")},
	"ptr.add":     {2, 2, valueAt(0, "ptr.add pointer")},
	"ptr.field": {2, 2, func(inst mir.Instruction) error {
		if err := valueAt(0, "ptr.field pointer")(inst); err != nil {
			return err
		}
		return literalAt(1, "ptr.field field name")(inst)
	}},
	"sizeof":       {1, 1, literalAt(0, "sizeof type")},
	"global.store": {2, 2, literalAt(0, "global.store global name")},
	"phi": {2, -1, func(inst mir.Instruction) error {
		if len(inst.Operands)%2 != 0 {
			return fmt.Errorf("phi instruction expects even number of operands (value, block pairs), got %d", len(inst.Operands))
		}
		for i := 1; i < len(inst.Operands); i += 2 {
			if inst.Operands[i].Kind != mir.OperandLiteral || inst.Operands[i].Literal == "" {
				return fmt.Errorf("phi incoming block must be a literal block name")
			}
		}
		return nil
	}},
}

func valueAt(i int, what string) func(mir.Instruction) error {
	return func(inst mir.Instruction) error {
		if inst.Operands[i].Kind != mir.OperandValue {
			return fmt.Errorf("%s must be a value", what)
		}
		return nil
	}
}

func literalAt(i int, what string) func(mir.Instruction) error {
	return func(inst mir.Instruction) error {
		if inst.Operands[i].Kind != mir.OperandLiteral {
			return fmt.Errorf("%s must be a literal", what)
		}
		return nil
	}
}

// IsKnownOp reports whether op is an instruction op accepted by the verifier.
func IsKnownOp(op string) bool {
	_, ok := opShapes[op]
	return ok
}

// Verify ensures the module satisfies the structural and SSA invariants
// expected by passes and backends.
func Verify(mod *mir.Module) error {
	if mod == nil {
		return fmt.Errorf("mir verifier: nil module")
	}
	if err := verifyStructs(mod); err != nil {
		return err
	}
	globals, err := verifyGlobals(mod)
	if err != nil {
		return err
	}
	seen := make(map[string]bool, len(mod.Functions))
	for _, fn := range mod.Functions {
		if err := verifyFunctionIn(fn, globals); err != nil {
			return err
		}
		if err := verifyPointerOps(mod, fn); err != nil {
			return err
		}
		if seen[fn.Name] {
			return fmt.Errorf("mir verifier: duplicate function %q", fn.Name)
		}
		seen[fn.Name] = true
	}
	return nil
}

// verifyStructs checks struct declarations: unique struct names, and unique,
// non-empty field names with a type.
func verifyStructs(mod *mir.Module) error {
	seen := make(map[string]bool, len(mod.Structs))
	for _, st := range mod.Structs {
		if st.Name == "" {
			return fmt.Errorf("mir verifier: struct with empty name")
		}
		if seen[st.Name] {
			return fmt.Errorf("mir verifier: duplicate struct %q", st.Name)
		}
		seen[st.Name] = true
		fields := make(map[string]bool, len(st.Fields))
		for _, f := range st.Fields {
			if f.Name == "" || f.Type == "" {
				return fmt.Errorf("mir verifier: struct %s has a field with empty name or type", st.Name)
			}
			if fields[f.Name] {
				return fmt.Errorf("mir verifier: struct %s has duplicate field %q", st.Name, f.Name)
			}
			fields[f.Name] = true
		}
	}
	return nil
}

// verifyGlobals checks module-level variables and returns them by name.
func verifyGlobals(mod *mir.Module) (map[string]mir.Global, error) {
	globals := make(map[string]mir.Global, len(mod.Globals))
	for _, g := range mod.Globals {
		if g.Name == "" || g.Type == "" {
			return nil, fmt.Errorf("mir verifier: global with empty name or type")
		}
		if _, dup := globals[g.Name]; dup {
			return nil, fmt.Errorf("mir verifier: duplicate global %q", g.Name)
		}
		if g.Init != "" && !validInit(g.Type, g.Init) {
			return nil, fmt.Errorf("mir verifier: global %s has invalid initializer %q for type %s", g.Name, g.Init, g.Type)
		}
		globals[g.Name] = g
	}
	return globals, nil
}

func validInit(typ, lit string) bool {
	if strings.HasPrefix(typ, "*") {
		typ = "long" // an address
	}
	if typ == "string" {
		return len(lit) >= 2 && strings.HasPrefix(lit, `"`) && strings.HasSuffix(lit, `"`)
	}
	if typ == "char" {
		_, err := types.DecodeChar(lit)
		return err == nil
	}
	_, ok := parseConst(typ, lit)
	return ok
}

// globalsOf indexes a module's globals by name without checking them.
func globalsOf(mod *mir.Module) map[string]mir.Global {
	globals := make(map[string]mir.Global, len(mod.Globals))
	for _, g := range mod.Globals {
		globals[g.Name] = g
	}
	return globals
}

// verifyGlobalAccess checks a global.load / global.store against the module.
func verifyGlobalAccess(inst mir.Instruction, globals map[string]mir.Global) error {
	name := inst.Operands[0].Literal
	g, ok := globals[name]
	if !ok {
		return fmt.Errorf("%s of undeclared global %q", inst.Op, name)
	}
	want := g.Type
	if inst.Op == "global.addr" {
		want = "*" + g.Type
		if !g.Mutable {
			return fmt.Errorf("global.addr of immutable global %s", name)
		}
	}
	if inst.Type != want {
		return fmt.Errorf("%s of global %s with type %s, declared %s", inst.Op, name, inst.Type, want)
	}
	if inst.Op == "global.store" && !g.Mutable {
		return fmt.Errorf("global.store to immutable global %s", name)
	}
	return nil
}

// verifyFunction verifies fn in a module without globals.
func verifyFunction(fn *mir.Function) error {
	return verifyFunctionIn(fn, nil)
}

func verifyFunctionIn(fn *mir.Function, globals map[string]mir.Global) error {
	if fn == nil {
		return fmt.Errorf("mir verifier: nil function")
	}
	if fn.Name == "" {
		return fmt.Errorf("mir verifier: function with empty name")
	}
	if fn.Extern {
		if len(fn.Blocks) != 0 {
			return fmt.Errorf("mir verifier: extern function %s must not have basic blocks", fn.Name)
		}
		return nil
	}
	if len(fn.Blocks) == 0 {
		return fmt.Errorf("mir verifier: function %s has no basic blocks", fn.Name)
	}
	blockNames := make(map[string]struct{}, len(fn.Blocks))
	for _, block := range fn.Blocks {
		if block == nil {
			return fmt.Errorf("mir verifier: function %s has nil block", fn.Name)
		}
		if block.Name == "" {
			return fmt.Errorf("mir verifier: function %s has block with empty name", fn.Name)
		}
		if _, exists := blockNames[block.Name]; exists {
			return fmt.Errorf("mir verifier: function %s has duplicate block name %q", fn.Name, block.Name)
		}
		blockNames[block.Name] = struct{}{}
	}

	// Local shape checks.
	for _, block := range fn.Blocks {
		for i, inst := range block.Instructions {
			err := verifyInstruction(inst)
			if err == nil && strings.HasPrefix(inst.Op, "global.") {
				err = verifyGlobalAccess(inst, globals)
			}
			if err != nil {
				return fmt.Errorf("mir verifier: block %s in function %s, instruction %d: %w", block.Name, fn.Name, i, err)
			}
		}
		if block.Terminator.Op == "" {
			return fmt.Errorf("mir verifier: block %s in function %s missing terminator", block.Name, fn.Name)
		}
		if err := verifyTerminator(block.Terminator, blockNames); err != nil {
			return fmt.Errorf("mir verifier: block %s in function %s: %w", block.Name, fn.Name, err)
		}
		if err := verifyReturn(fn, block.Terminator); err != nil {
			return fmt.Errorf("mir verifier: block %s in function %s: %w", block.Name, fn.Name, err)
		}
	}

	// Definitions: every ValueID defined exactly once.
	type defSite struct{ block, index int } // index -1 = parameter
	defs := make(map[mir.ValueID]defSite)
	for _, p := range fn.Params {
		if p.ID == mir.InvalidValue {
			return fmt.Errorf("mir verifier: function %s parameter %s has invalid id", fn.Name, p.Name)
		}
		if _, dup := defs[p.ID]; dup {
			return fmt.Errorf("mir verifier: function %s defines %s more than once", fn.Name, p.ID)
		}
		defs[p.ID] = defSite{-1, -1}
	}
	for bi, block := range fn.Blocks {
		for ii, inst := range block.Instructions {
			if inst.ID == mir.InvalidValue {
				continue
			}
			if _, dup := defs[inst.ID]; dup {
				return fmt.Errorf("mir verifier: function %s defines %s more than once (block %s)", fn.Name, inst.ID, block.Name)
			}
			defs[inst.ID] = defSite{bi, ii}
		}
	}

	if err := verifyHandlers(fn, blockNames); err != nil {
		return err
	}

	g := buildCFG(fn)
	if err := verifyHandlerDepth(fn, g); err != nil {
		return err
	}

	// dominatesUse reports whether def dominates a use at (block, index);
	// index == len(instructions) denotes the terminator.
	dominatesUse := func(d defSite, block, index int) bool {
		if d.block == -1 {
			return true
		}
		if d.block == block {
			return d.index < index
		}
		return g.dominates(d.block, block)
	}
	checkUse := func(op mir.Operand, block, index int, where string) error {
		if op.Kind != mir.OperandValue {
			return nil
		}
		d, ok := defs[op.Value]
		if !ok {
			return fmt.Errorf("mir verifier: function %s block %s %s uses undefined value %s", fn.Name, fn.Blocks[block].Name, where, op.Value)
		}
		if !g.reachable(block) {
			// Dominance is meaningless in unreachable code (the backends
			// never execute it); definedness is still required.
			return nil
		}
		if !dominatesUse(d, block, index) {
			return fmt.Errorf("mir verifier: function %s block %s %s uses %s which does not dominate the use", fn.Name, fn.Blocks[block].Name, where, op.Value)
		}
		return nil
	}

	for bi, block := range fn.Blocks {
		seenNonPhi := false
		for ii, inst := range block.Instructions {
			where := fmt.Sprintf("instruction %d (%s)", ii, inst.Op)
			if inst.Op == "phi" {
				if seenNonPhi {
					return fmt.Errorf("mir verifier: function %s block %s: phi after non-phi instruction", fn.Name, block.Name)
				}
				if err := verifyPhi(fn, g, bi, inst); err != nil {
					return err
				}
				for k := 0; k < len(inst.Operands); k += 2 {
					op := inst.Operands[k]
					if op.Kind != mir.OperandValue {
						continue
					}
					d, ok := defs[op.Value]
					if !ok {
						return fmt.Errorf("mir verifier: function %s block %s phi uses undefined value %s", fn.Name, block.Name, op.Value)
					}
					pred := g.index[inst.Operands[k+1].Literal]
					if g.reachable(pred) && !dominatesUse(d, pred, len(fn.Blocks[pred].Instructions)) {
						return fmt.Errorf("mir verifier: function %s block %s phi incoming %s from %s is not dominated by its definition", fn.Name, block.Name, op.Value, fn.Blocks[pred].Name)
					}
				}
				continue
			}
			seenNonPhi = true
			for _, op := range inst.Operands {
				if err := checkUse(op, bi, ii, where); err != nil {
					return err
				}
			}
		}
		for _, op := range block.Terminator.Operands {
			if err := checkUse(op, bi, len(block.Instructions), "terminator"); err != nil {
				return err
			}
		}
	}
	return nil
}

func verifyPhi(fn *mir.Function, g *cfg, bi int, inst mir.Instruction) error {
	block := fn.Blocks[bi]
	seen := make(map[int]bool)
	for k := 1; k < len(inst.Operands); k += 2 {
		name := inst.Operands[k].Literal
		pi, ok := g.index[name]
		if !ok {
			return fmt.Errorf("mir verifier: function %s block %s phi references unknown block %q", fn.Name, block.Name, name)
		}
		if !containsInt(g.preds[bi], pi) {
			return fmt.Errorf("mir verifier: function %s block %s phi incoming block %q is not a predecessor", fn.Name, block.Name, name)
		}
		if seen[pi] {
			return fmt.Errorf("mir verifier: function %s block %s phi lists predecessor %q twice", fn.Name, block.Name, name)
		}
		seen[pi] = true
	}
	if len(seen) != len(g.preds[bi]) {
		return fmt.Errorf("mir verifier: function %s block %s phi has %d incoming values for %d predecessors", fn.Name, block.Name, len(seen), len(g.preds[bi]))
	}
	return nil
}

// verifyInstruction checks the op name and operand shape of one instruction.
func verifyInstruction(inst mir.Instruction) error {
	shape, ok := opShapes[inst.Op]
	if !ok {
		return fmt.Errorf("unsupported instruction %q", inst.Op)
	}
	n := len(inst.Operands)
	if n < shape.min || (shape.max >= 0 && n > shape.max) {
		if shape.min == shape.max {
			return fmt.Errorf("%s expects %d operands, got %d", inst.Op, shape.min, n)
		}
		return fmt.Errorf("%s expects at least %d operands, got %d", inst.Op, shape.min, n)
	}
	if shape.check != nil {
		return shape.check(inst)
	}
	return nil
}

func verifyReturn(fn *mir.Function, term mir.Terminator) error {
	if term.Op != "ret" {
		return nil
	}
	if fn.ReturnType == "void" {
		if len(term.Operands) != 0 {
			return fmt.Errorf("ret with a value in void function")
		}
		return nil
	}
	if len(term.Operands) != 1 {
		return fmt.Errorf("ret in function returning %s must carry exactly one value, got %d", fn.ReturnType, len(term.Operands))
	}
	return nil
}

func verifyTerminator(term mir.Terminator, blocks map[string]struct{}) error {
	switch term.Op {
	case "ret":
		if len(term.Operands) > 1 {
			return fmt.Errorf("ret expects at most 1 operand, got %d", len(term.Operands))
		}
		return nil
	case "br":
		if len(term.Operands) != 1 {
			return fmt.Errorf("branch expects 1 operand, got %d", len(term.Operands))
		}
		return verifyBlockOperand(term.Operands[0], blocks)
	case "throw":
		if len(term.Operands) != 1 {
			return fmt.Errorf("throw expects 1 operand, got %d", len(term.Operands))
		}
		return nil
	case "cbr":
		if len(term.Operands) != 3 {
			return fmt.Errorf("conditional branch expects 3 operands, got %d", len(term.Operands))
		}
		cond := term.Operands[0]
		if cond.Kind == mir.OperandLiteral && cond.Literal != "true" && cond.Literal != "false" {
			return fmt.Errorf("conditional branch literal condition must be true or false, got %q", cond.Literal)
		}
		if err := verifyBlockOperand(term.Operands[1], blocks); err != nil {
			return err
		}
		return verifyBlockOperand(term.Operands[2], blocks)
	default:
		return fmt.Errorf("unsupported terminator %q", term.Op)
	}
}

func verifyBlockOperand(op mir.Operand, blocks map[string]struct{}) error {
	if op.Kind != mir.OperandLiteral {
		return fmt.Errorf("branch target must be literal block name")
	}
	if op.Literal == "" {
		return fmt.Errorf("branch target literal cannot be empty")
	}
	if _, ok := blocks[op.Literal]; !ok {
		return fmt.Errorf("branch target %q not found", op.Literal)
	}
	return nil
}

// verifyHandlers checks the exception handler structure: try.push is the last
// instruction of its block and names an existing block whose first
// instruction is catch.value, and catch.value appears only there.
func verifyHandlers(fn *mir.Function, blocks map[string]struct{}) error {
	handlers := map[string]bool{}
	for _, b := range fn.Blocks {
		for i, inst := range b.Instructions {
			if inst.Op == "try.push" {
				// Last in its block, so the handler's dominators are exactly
				// the push's (the CFG gives the block an edge to the handler).
				if i != len(b.Instructions)-1 {
					return fmt.Errorf("mir verifier: function %s block %s: try.push must be the last instruction of its block", fn.Name, b.Name)
				}
				if err := verifyBlockOperand(inst.Operands[0], blocks); err != nil {
					return fmt.Errorf("mir verifier: function %s block %s: try.push: %w", fn.Name, b.Name, err)
				}
				handlers[inst.Operands[0].Literal] = true
			}
		}
	}
	for _, b := range fn.Blocks {
		for i, inst := range b.Instructions {
			if inst.Op != "catch.value" {
				continue
			}
			if i != 0 || !handlers[b.Name] {
				return fmt.Errorf("mir verifier: function %s block %s: catch.value must be the first instruction of a try.push handler block", fn.Name, b.Name)
			}
		}
		if handlers[b.Name] && (len(b.Instructions) == 0 || b.Instructions[0].Op != "catch.value") {
			return fmt.Errorf("mir verifier: function %s block %s: handler block must start with catch.value", fn.Name, b.Name)
		}
	}
	return nil
}

// verifyHandlerDepth checks that the number of active handlers is the same on
// every path into a block, never negative, and zero at every ret. A handler
// block is entered with the depth before its try.push (the runtime pops the
// handler when it transfers control to it).
func verifyHandlerDepth(fn *mir.Function, g *cfg) error {
	depth := make([]int, len(fn.Blocks))
	for i := range depth {
		depth[i] = -1
	}
	if len(fn.Blocks) == 0 {
		return nil
	}
	depth[0] = 0
	work := []int{0}
	enter := func(b, d int, from string) error {
		switch depth[b] {
		case -1:
			depth[b] = d
			work = append(work, b)
		case d:
		default:
			return fmt.Errorf("mir verifier: function %s: block %s entered with %d active handlers from %s but %d elsewhere", fn.Name, fn.Blocks[b].Name, d, from, depth[b])
		}
		return nil
	}
	for len(work) > 0 {
		bi := work[len(work)-1]
		work = work[:len(work)-1]
		b := fn.Blocks[bi]
		d := depth[bi]
		for _, inst := range b.Instructions {
			switch inst.Op {
			case "try.push":
				if err := enter(g.index[inst.Operands[0].Literal], d, b.Name); err != nil {
					return err
				}
				d++
			case "try.pop":
				d--
				if d < 0 {
					return fmt.Errorf("mir verifier: function %s block %s: try.pop without an active handler", fn.Name, b.Name)
				}
			}
		}
		if b.Terminator.Op == "ret" && d != 0 {
			return fmt.Errorf("mir verifier: function %s block %s: ret with %d active handlers", fn.Name, b.Name, d)
		}
		for _, name := range successorNames(b.Terminator) {
			if err := enter(g.index[name], d, b.Name); err != nil {
				return err
			}
		}
	}
	return nil
}
