package passes

import "github.com/omni-lang/omni/internal/mir"

// Control-flow and dead-code passes. Each is correct on its own; their
// correctness arguments are given per function and in docs/spec/mir.md.

// constCondition resolves a cbr condition to a constant if it is a literal
// true/false or a non-register value defined by `const.bool`.
func constCondition(op mir.Operand, consts map[mir.ValueID]cval) (bool, bool) {
	if op.Kind == mir.OperandLiteral {
		switch op.Literal {
		case "true":
			return true, true
		case "false":
			return false, true
		}
		return false, false
	}
	c, ok := consts[op.Value]
	if !ok || c.typ != "bool" {
		return false, false
	}
	return c.b, true
}

// FoldBranches rewrites `cbr c, T, F` into `br T` / `br F` when c is a
// constant, and `cbr c, X, X` into `br X`.
//
// Correctness: when c is a literal or a non-register const (its single
// dominating definition fixes its value, see constfold.go), the branch always
// goes the same way, so the rewrite preserves every execution. The dropped
// edge's phi inputs are removed from the target unless the target is still a
// successor. Evaluating c has no side effects (it is already computed), so
// nothing is lost by not reading it.
func FoldBranches(fn *mir.Function) bool {
	regs := registers(fn)
	consts := constantsOf(fn, regs)
	changed := false
	for _, b := range fn.Blocks {
		t := b.Terminator
		if t.Op != "cbr" || len(t.Operands) != 3 {
			continue
		}
		thenName, elseName := t.Operands[1].Literal, t.Operands[2].Literal
		var keep, drop string
		if thenName == elseName {
			keep = thenName
		} else if v, ok := constCondition(t.Operands[0], consts); ok {
			if v {
				keep, drop = thenName, elseName
			} else {
				keep, drop = elseName, thenName
			}
		} else {
			continue
		}
		b.Terminator = mir.Terminator{Op: "br", Operands: []mir.Operand{{Kind: mir.OperandLiteral, Literal: keep}}}
		if drop != "" {
			removePhiIncoming(fn, drop, b.Name)
		}
		changed = true
	}
	return changed
}

// removePhiIncoming deletes the incoming pair for predecessor pred from every
// phi in the block named target.
func removePhiIncoming(fn *mir.Function, target, pred string) {
	for _, b := range fn.Blocks {
		if b.Name != target {
			continue
		}
		for i := range b.Instructions {
			inst := &b.Instructions[i]
			if inst.Op != "phi" {
				continue
			}
			ops := inst.Operands[:0:0]
			for k := 0; k+1 < len(inst.Operands); k += 2 {
				if inst.Operands[k+1].Literal == pred {
					continue
				}
				ops = append(ops, inst.Operands[k], inst.Operands[k+1])
			}
			inst.Operands = ops
		}
	}
}

// RemoveUnreachableBlocks deletes blocks that cannot be reached from the
// entry block and drops phi inputs coming from them.
//
// Correctness: an unreachable block never executes, so removing it cannot
// change behaviour. Values it defines cannot be used by reachable code: the
// verifier requires every reachable use to be dominated by its definition and
// an unreachable block dominates nothing. A phi with no remaining inputs
// cannot occur because a reachable block has at least one reachable
// predecessor (or is the entry block, which may not have phis).
func RemoveUnreachableBlocks(fn *mir.Function) bool {
	g := buildCFG(fn)
	if len(g.rpo) == len(fn.Blocks) {
		return false
	}
	dead := make(map[string]bool)
	kept := fn.Blocks[:0:0]
	for i, b := range fn.Blocks {
		if g.reachable(i) {
			kept = append(kept, b)
		} else {
			dead[b.Name] = true
		}
	}
	fn.Blocks = kept
	for _, b := range fn.Blocks {
		for i := range b.Instructions {
			inst := &b.Instructions[i]
			if inst.Op != "phi" {
				continue
			}
			ops := inst.Operands[:0:0]
			for k := 0; k+1 < len(inst.Operands); k += 2 {
				if dead[inst.Operands[k+1].Literal] {
					continue
				}
				ops = append(ops, inst.Operands[k], inst.Operands[k+1])
			}
			inst.Operands = ops
		}
	}
	return true
}

// SimplifyJumps performs two trivial CFG simplifications:
//
//  1. Jump threading: a non-entry block B that contains no instructions and
//     ends in `br C` (C != B) is bypassed: every branch to B is redirected to
//     C. Requires that C has no phis (so no incoming values need rewiring).
//     Correct because executing B has no effect other than jumping to C.
//     B becomes unreachable and is removed by RemoveUnreachableBlocks.
//  2. Block merging: if A ends in `br B`, B != A, B is not the entry block,
//     A is B's only predecessor, B has no phis, and B comes after A in block
//     order, then B's instructions and terminator are appended to A and B is
//     deleted. Correct because every execution of A is followed immediately by
//     B and B is entered from nowhere else; definitions in B still dominate
//     all their uses (A dominates B). The block-order condition keeps every
//     definition at or before its old textual position, which the C backend
//     relies on for type inference.
func SimplifyJumps(fn *mir.Function) bool {
	changed := false
	hasPhi := func(b *mir.BasicBlock) bool {
		return len(b.Instructions) > 0 && b.Instructions[0].Op == "phi"
	}
	byName := make(map[string]*mir.BasicBlock, len(fn.Blocks))
	for _, b := range fn.Blocks {
		byName[b.Name] = b
	}

	// 1. Thread empty forwarding blocks.
	forward := make(map[string]string)
	for i, b := range fn.Blocks {
		if i == 0 || len(b.Instructions) != 0 || b.Terminator.Op != "br" {
			continue
		}
		target := b.Terminator.Operands[0].Literal
		if target == b.Name || hasPhi(byName[target]) {
			continue
		}
		forward[b.Name] = target
	}
	resolve := func(name string) string {
		// Follow chains of forwarding blocks, guarding against cycles of
		// empty blocks (an infinite loop, which must be preserved).
		seen := map[string]bool{}
		for {
			next, ok := forward[name]
			if !ok || seen[name] {
				return name
			}
			seen[name] = true
			name = next
		}
	}
	for _, b := range fn.Blocks {
		t := &b.Terminator
		var targets []int
		switch t.Op {
		case "br":
			targets = []int{0}
		case "cbr":
			targets = []int{1, 2}
		}
		for _, k := range targets {
			old := t.Operands[k].Literal
			if old == b.Name {
				continue
			}
			// Redirecting a block into itself would be correct too, but is
			// skipped to keep the rewrite obviously terminating.
			if nw := resolve(old); nw != old && nw != b.Name {
				t.Operands[k] = mir.Operand{Kind: mir.OperandLiteral, Literal: nw}
				changed = true
			}
		}
	}
	if changed {
		RemoveUnreachableBlocks(fn)
	}

	// 2. Merge straight-line block pairs.
	for {
		g := buildCFG(fn)
		merged := false
		for ai, a := range fn.Blocks {
			if a.Terminator.Op != "br" || !g.reachable(ai) {
				continue
			}
			bi, ok := g.index[a.Terminator.Operands[0].Literal]
			if !ok || bi == 0 || bi <= ai || len(g.preds[bi]) != 1 {
				continue
			}
			b := fn.Blocks[bi]
			if hasPhi(b) || endsWithTryPush(a) {
				continue
			}
			a.Instructions = append(a.Instructions, b.Instructions...)
			a.Terminator = b.Terminator
			// Phis in B's successors named B as predecessor; rename to A.
			for _, s := range g.succs[bi] {
				renamePhiIncoming(fn.Blocks[s], b.Name, a.Name)
			}
			fn.Blocks = append(fn.Blocks[:bi], fn.Blocks[bi+1:]...)
			merged = true
			changed = true
			break
		}
		if !merged {
			break
		}
	}
	return changed
}

func renamePhiIncoming(b *mir.BasicBlock, from, to string) {
	for i := range b.Instructions {
		inst := &b.Instructions[i]
		if inst.Op != "phi" {
			continue
		}
		for k := 1; k < len(inst.Operands); k += 2 {
			if inst.Operands[k].Literal == from {
				inst.Operands[k].Literal = to
			}
		}
	}
}

// pureOps is the explicit allow-list of side-effect-free ops that dead code
// elimination may delete when their result is unused. Calls, stores
// (assign, index.assign, member.assign), throw, await and anything that can
// fail at run time (index, member, cast, string conversions, aggregates
// whose allocation the backends track) are deliberately absent.
var pureOps = map[string]bool{
	"const": true, "func.ref": true, "phi": true,
	// address computations and sizes never access memory
	"ptr.add": true, "ptr.field": true, "global.addr": true, "sizeof": true,
	"add": true, "sub": true, "mul": true,
	"bitand": true, "bitor": true, "bitxor": true,
	"cmp.eq": true, "cmp.neq": true, "cmp.lt": true, "cmp.lte": true, "cmp.gt": true, "cmp.gte": true,
	"and": true, "or": true, "not": true, "neg": true, "bitnot": true,
}

// isPure reports whether inst has no side effects and cannot fail.
// div and mod panic on a zero divisor, so they are pure only when the divisor
// is a known non-zero constant; shifts (a negative count aborts the VM) only
// when the count is a constant in [0, width). Casts are never removed: MIR types are not
// fully reliable and a failing conversion is a run-time error.
func isPure(inst mir.Instruction, consts map[mir.ValueID]cval) bool {
	if pureOps[inst.Op] {
		return true
	}
	switch inst.Op {
	case "div", "mod":
		if len(inst.Operands) != 2 {
			return false
		}
		c, ok := operandConst(inst.Operands[1], consts)
		return ok && isIntType(c.typ) && c.i != 0 || ok && isFloatType(c.typ) && c.f != 0
	case "lshift", "rshift":
		if len(inst.Operands) != 2 {
			return false
		}
		c, ok := operandConst(inst.Operands[1], consts)
		return ok && isIntType(c.typ) && isIntType(inst.Type) && c.i >= 0 && c.i < intWidth(inst.Type)
	}
	return false
}

// EliminateDeadCode deletes pure instructions whose result is never used,
// iterating until no more can be removed.
//
// Correctness: a pure instruction (see isPure) has no observable effect other
// than producing its value; if no instruction, phi or terminator reads that
// value, removing it cannot change behaviour. Registers are read by the
// `assign`s that overwrite them, so a register's definition is never removed
// while a store to it remains; stores themselves are never removed.
func EliminateDeadCode(fn *mir.Function) bool {
	consts := constantsOf(fn, registers(fn))
	changed := false
	for {
		used := make(map[mir.ValueID]bool)
		for _, b := range fn.Blocks {
			for _, inst := range b.Instructions {
				for _, op := range inst.Operands {
					if op.Kind == mir.OperandValue {
						used[op.Value] = true
					}
				}
			}
			for _, op := range b.Terminator.Operands {
				if op.Kind == mir.OperandValue {
					used[op.Value] = true
				}
			}
		}
		removed := false
		for _, b := range fn.Blocks {
			kept := b.Instructions[:0]
			for _, inst := range b.Instructions {
				if inst.ID != mir.InvalidValue && !used[inst.ID] && isPure(inst, consts) {
					removed = true
					continue
				}
				kept = append(kept, inst)
			}
			b.Instructions = kept
		}
		if !removed {
			return changed
		}
		changed = true
	}
}

// endsWithTryPush reports whether b's last instruction is a try.push, which
// must stay last in its block (see the verifier).
func endsWithTryPush(b *mir.BasicBlock) bool {
	n := len(b.Instructions)
	return n > 0 && b.Instructions[n-1].Op == "try.push"
}
