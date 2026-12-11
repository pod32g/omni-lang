package builder

import (
	"fmt"
	"reflect"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/mir"
)

// Exceptions (docs/spec/semantics.md section 7, docs/spec/mir.md section 5a).
//
// MIR uses a dynamic handler stack:
//   try.push H     registers block H as the handler of the current activation
//   try.pop        unregisters the innermost handler
//   throw %v       terminator: unwinds to the innermost registered handler (in
//                  this function or a caller), popping it, or aborts with an
//                  uncaught-exception panic when there is none
//   %e = catch.value  first instruction of every handler block: the message
//
// try { B } catch (e) { C } finally { F } lowers to
//
//	  try.push H1
//	  B; try.pop; F; br end          (normal completion of B)
//	H1: %e = catch.value
//	  try.push H2                    (only with a finally block)
//	  C; try.pop; F; br end          (normal completion of C)
//	H2: %e2 = catch.value; F; throw %e2   (C threw: run F, propagate)
//	end:
//
// Without a catch clause, H1 runs F and rethrows. return, break and continue
// inside B or C pop the handlers and run the finally blocks of every try
// statement they leave (innermost first) before jumping (unwindTry), so F
// runs on every exit path. Finally blocks are duplicated per exit path.

// tryContext is one enclosing try statement region.
type tryContext struct {
	handlerActive bool           // a try.push of this statement is active
	finally       *ast.BlockStmt // nil if none
}

// unwindTry pops handlers and runs finally blocks for the try regions above
// depth (innermost first), as done before return/break/continue. Finally
// blocks run with only the outer regions active.
func (fb *functionBuilder) unwindTry(depth int) error {
	saved := fb.tryStack
	defer func() { fb.tryStack = saved }()
	for i := len(saved) - 1; i >= depth && fb.open(); i-- {
		ctx := saved[i]
		fb.tryStack = saved[:i]
		if ctx.handlerActive {
			fb.emitTryPop()
		}
		if ctx.finally != nil {
			if err := fb.lowerScopedBlock(ctx.finally); err != nil {
				return err
			}
		}
	}
	return nil
}

// emitTryPush registers handler and continues in a new block: try.push is
// always the last instruction of its block, so everything that dominates the
// push also dominates the handler (the verifier relies on this).
func (fb *functionBuilder) emitTryPush(handler *mir.BasicBlock) {
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID: mir.InvalidValue, Op: "try.push",
		Operands: []mir.Operand{blockOperand(handler)},
	})
	body := fb.newBlock("try_body")
	fb.block.Terminator = mir.Terminator{Op: "br", Operands: []mir.Operand{blockOperand(body)}}
	fb.block = body
}

func (fb *functionBuilder) emitTryPop() {
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{ID: mir.InvalidValue, Op: "try.pop"})
}

func (fb *functionBuilder) emitCatchValue() mirValue {
	id := fb.fn.NextValue()
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{ID: id, Op: "catch.value", Type: "string"})
	return mirValue{ID: id, Type: "string"}
}

func (fb *functionBuilder) emitThrow(v mirValue) {
	// Like ret, this ends the block; statements after it are not lowered.
	fb.block.Terminator = mir.Terminator{Op: "throw", Operands: []mir.Operand{valueOperand(v.ID, v.Type)}}
}

// lowerScopedBlock lowers a block in its own variable scope.
func (fb *functionBuilder) lowerScopedBlock(b *ast.BlockStmt) error {
	outer := fb.copyEnv()
	err := fb.lowerBlock(b)
	fb.env = outer
	return err
}

func (fb *functionBuilder) lowerThrowStmt(stmt *ast.ThrowStmt) error {
	v, err := fb.lowerExpr(stmt.Expr)
	if err != nil {
		return err
	}
	if !fb.open() {
		return nil
	}
	if v.Type != "string" {
		return fmt.Errorf("mir builder: %d:%d: throw requires a string, got %s (exceptions carry a string message)", stmt.SpanInfo.Start.Line, stmt.SpanInfo.Start.Column, v.Type)
	}
	fb.emitThrow(v)
	return nil
}

func (fb *functionBuilder) lowerTryStmt(stmt *ast.TryStmt) error {
	pos := stmt.SpanInfo.Start
	if len(stmt.CatchClauses) > 1 {
		return fmt.Errorf("mir builder: %d:%d: only one catch clause is supported (exceptions are untyped strings, so a second clause could never run)", pos.Line, pos.Column)
	}
	var catch *ast.CatchClause
	if len(stmt.CatchClauses) == 1 {
		catch = stmt.CatchClauses[0]
		if catch.ExceptionType != "" && catch.ExceptionType != "string" {
			return fmt.Errorf("mir builder: %d:%d: catch clause type %s is not supported: exceptions are strings", pos.Line, pos.Column, catch.ExceptionType)
		}
	}
	finally := stmt.FinallyBlock
	if finally != nil {
		if err := checkFinallyExits(finally); err != nil {
			return err
		}
	}

	var end *mir.BasicBlock
	toEnd := func() {
		if !fb.open() {
			return
		}
		if end == nil {
			end = fb.newBlock("try_end")
		}
		fb.block.Terminator = mir.Terminator{Op: "br", Operands: []mir.Operand{blockOperand(end)}}
	}
	// runFinally lowers the finally block (if any) on the current path.
	runFinally := func() error {
		if finally == nil || !fb.open() {
			return nil
		}
		return fb.lowerScopedBlock(finally)
	}

	// Try body.
	handler := fb.newBlock("catch")
	fb.emitTryPush(handler)
	fb.tryStack = append(fb.tryStack, tryContext{handlerActive: true, finally: finally})
	err := fb.lowerScopedBlock(stmt.TryBlock)
	fb.tryStack = fb.tryStack[:len(fb.tryStack)-1]
	if err != nil {
		return err
	}
	if fb.open() {
		fb.emitTryPop()
		if err := runFinally(); err != nil {
			return err
		}
		toEnd()
	}

	// Handler: the try body threw.
	fb.block = handler
	exc := fb.emitCatchValue()
	if catch == nil {
		// try/finally: run the finally block and propagate.
		if err := runFinally(); err != nil {
			return err
		}
		if fb.open() {
			fb.emitThrow(exc)
		}
	} else {
		outer := fb.copyEnv()
		if catch.ExceptionVar != "" {
			fb.env[catch.ExceptionVar] = symbol{Value: exc.ID, Type: "string"}
		}
		var rethrow *mir.BasicBlock
		if finally != nil {
			// An exception escaping the catch block must still run finally.
			rethrow = fb.newBlock("finally_rethrow")
			fb.emitTryPush(rethrow)
			fb.tryStack = append(fb.tryStack, tryContext{handlerActive: true, finally: finally})
		}
		err := fb.lowerBlock(catch.Block)
		if finally != nil {
			fb.tryStack = fb.tryStack[:len(fb.tryStack)-1]
		}
		fb.env = outer
		if err != nil {
			return err
		}
		if fb.open() {
			if finally != nil {
				fb.emitTryPop()
			}
			if err := runFinally(); err != nil {
				return err
			}
			toEnd()
		}
		if rethrow != nil {
			fb.block = rethrow
			exc2 := fb.emitCatchValue()
			if err := runFinally(); err != nil {
				return err
			}
			if fb.open() {
				fb.emitThrow(exc2)
			}
		}
	}

	if end == nil {
		// No path completes normally (every path returns or throws).
		fb.block = nil
		return nil
	}
	fb.block = end
	return nil
}

// checkFinallyExits rejects return, and break/continue that would leave the
// finally block: they would silently discard an exception being propagated.
func checkFinallyExits(finally *ast.BlockStmt) error {
	var err error
	var visit func(v reflect.Value, loops int)
	visit = func(v reflect.Value, loops int) {
		if err != nil {
			return
		}
		switch v.Kind() {
		case reflect.Interface:
			if !v.IsNil() {
				visit(v.Elem(), loops)
			}
			return
		case reflect.Ptr:
			if v.IsNil() {
				return
			}
			switch n := v.Interface().(type) {
			case *ast.ReturnStmt:
				p := n.SpanInfo.Start
				err = fmt.Errorf("mir builder: %d:%d: return inside a finally block is not supported", p.Line, p.Column)
				return
			case *ast.BreakStmt:
				if loops == 0 {
					p := n.SpanInfo.Start
					err = fmt.Errorf("mir builder: %d:%d: break out of a finally block is not supported", p.Line, p.Column)
				}
				return
			case *ast.ContinueStmt:
				if loops == 0 {
					p := n.SpanInfo.Start
					err = fmt.Errorf("mir builder: %d:%d: continue out of a finally block is not supported", p.Line, p.Column)
				}
				return
			case *ast.ForStmt, *ast.WhileStmt:
				loops++
			case *ast.LambdaExpr:
				return
			}
			visit(v.Elem(), loops)
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				if v.Type().Field(i).IsExported() {
					visit(v.Field(i), loops)
				}
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				visit(v.Index(i), loops)
			}
		}
	}
	visit(reflect.ValueOf(finally), 0)
	return err
}

// copyAssignedParamsForTry gives parameters that are assigned in a function
// containing try statements a local register: the C backend keeps locals of
// such functions volatile across setjmp/longjmp, but parameters are declared
// by the function signature.
func copyAssignedParamsForTry(fn *mir.Function) {
	hasTry := false
	assigned := map[mir.ValueID]bool{}
	for _, b := range fn.Blocks {
		for _, inst := range b.Instructions {
			if inst.Op == "try.push" {
				hasTry = true
			}
			if inst.Op == "assign" && len(inst.Operands) > 0 && inst.Operands[0].Kind == mir.OperandValue {
				assigned[inst.Operands[0].Value] = true
			}
		}
	}
	if !hasTry || len(fn.Blocks) == 0 {
		return
	}
	replace := map[mir.ValueID]mir.ValueID{}
	var copies []mir.Instruction
	for _, p := range fn.Params {
		if !assigned[p.ID] || !isScalarType(p.Type) {
			continue
		}
		id := fn.NextValue()
		replace[p.ID] = id
		copies = append(copies, mir.Instruction{ID: id, Op: "cast", Type: p.Type, Operands: []mir.Operand{valueOperand(p.ID, p.Type)}})
	}
	if len(copies) == 0 {
		return
	}
	rewrite := func(ops []mir.Operand) {
		for i := range ops {
			if ops[i].Kind == mir.OperandValue {
				if r, ok := replace[ops[i].Value]; ok {
					ops[i].Value = r
				}
			}
		}
	}
	for _, b := range fn.Blocks {
		for i := range b.Instructions {
			rewrite(b.Instructions[i].Operands)
		}
		rewrite(b.Terminator.Operands)
	}
	entry := fn.Blocks[0]
	entry.Instructions = append(copies, entry.Instructions...)
}
