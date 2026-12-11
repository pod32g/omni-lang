package vm

import (
	"testing"

	"github.com/omni-lang/omni/internal/mir"
)

// Globals are module-level storage shared by every call of one Execute.
func TestGlobalsShareStorageAcrossCalls(t *testing.T) {
	lit := func(s, typ string) mir.Operand { return mir.Operand{Kind: mir.OperandLiteral, Literal: s, Type: typ} }
	val := func(id mir.ValueID) mir.Operand { return mir.Operand{Kind: mir.OperandValue, Value: id} }
	name := func(n string) mir.Operand { return mir.Operand{Kind: mir.OperandLiteral, Literal: n} }
	bump := &mir.Function{Name: "bump", ReturnType: "void", Blocks: []*mir.BasicBlock{{
		Name: "entry",
		Instructions: []mir.Instruction{
			{ID: 0, Op: "global.load", Type: "int", Operands: []mir.Operand{name("n")}},
			{ID: 1, Op: "global.load", Type: "int", Operands: []mir.Operand{name("step")}},
			{ID: 2, Op: "add", Type: "int", Operands: []mir.Operand{val(0), val(1)}},
			{ID: mir.InvalidValue, Op: "global.store", Type: "int", Operands: []mir.Operand{name("n"), val(2)}},
		},
		Terminator: mir.Terminator{Op: "ret"},
	}}}
	main := &mir.Function{Name: "main", ReturnType: "int", Blocks: []*mir.BasicBlock{{
		Name: "entry",
		Instructions: []mir.Instruction{
			{ID: 0, Op: "call", Type: "void", Operands: []mir.Operand{lit("bump", "")}},
			{ID: 1, Op: "call", Type: "void", Operands: []mir.Operand{lit("bump", "")}},
			{ID: 2, Op: "global.load", Type: "int", Operands: []mir.Operand{name("n")}},
		},
		Terminator: mir.Terminator{Op: "ret", Operands: []mir.Operand{val(2)}},
	}}}
	mod := &mir.Module{
		Globals:   []mir.Global{{Name: "n", Type: "int", Mutable: true}, {Name: "step", Type: "int", Init: "21"}},
		Functions: []*mir.Function{bump, main},
	}
	for run := 0; run < 2; run++ { // each Execute starts from the initialisers
		res, err := Execute(mod, "main")
		if err != nil {
			t.Fatal(err)
		}
		if res.Value != 42 {
			t.Fatalf("run %d: got %v, want 42", run, res.Value)
		}
	}
}
