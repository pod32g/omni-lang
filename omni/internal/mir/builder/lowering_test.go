package builder

import (
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/mir"
	"github.com/omni-lang/omni/internal/mir/printer"
	"github.com/omni-lang/omni/internal/parser"
	"github.com/omni-lang/omni/internal/types/checker"
)

// lower parses, type checks and lowers src.
func lower(t *testing.T, src string) (*mir.Module, error) {
	t.Helper()
	mod, err := parser.Parse("test.omni", src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := checker.Check("test.omni", src, mod); err != nil {
		t.Fatalf("check: %v", err)
	}
	return BuildModule(mod)
}

func mustLower(t *testing.T, src string) *mir.Module {
	t.Helper()
	m, err := lower(t, src)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	return m
}

func findFunc(m *mir.Module, name string) *mir.Function {
	for _, fn := range m.Functions {
		if fn.Name == name {
			return fn
		}
	}
	return nil
}

// blockOf returns the name of the block containing a call to callee.
func blockOf(fn *mir.Function, callee string) string {
	for _, b := range fn.Blocks {
		for _, inst := range b.Instructions {
			if inst.Op == "call" && len(inst.Operands) > 0 && inst.Operands[0].Literal == callee {
				return b.Name
			}
		}
	}
	return ""
}

func TestShortCircuitLowering(t *testing.T) {
	m := mustLower(t, `
func f():bool => true
func g(a:bool):bool {
    let x:bool = a && f()
    let y:bool = a || f()
    return x
}
`)
	fn := findFunc(m, "g")
	text := printer.Format(&mir.Module{Functions: []*mir.Function{fn}})
	for _, inst := range fn.Blocks[0].Instructions {
		if inst.Op == "and" || inst.Op == "or" || inst.Op == "call" {
			t.Fatalf("entry block evaluates the right operand eagerly:\n%s", text)
		}
	}
	// a && f(): the call sits in and_rhs_*, reached only when a is true.
	if b := blockOf(fn, "f"); !strings.HasPrefix(b, "and_rhs_") {
		t.Fatalf("first call to f in block %q, want and_rhs_*:\n%s", b, text)
	}
	if !strings.Contains(text, "cbr %0, and_rhs_") || !strings.Contains(text, ", or_end_") {
		t.Fatalf("unexpected branch structure:\n%s", text)
	}
}
