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

func TestGlobalsLowering(t *testing.T) {
	m := mustLower(t, `
let LIMIT:int = 0x10
let NEG:long = (long)-7
let RATIO:float = 2
let NAME:string = "omni"
var counter:int = -1
var on:bool = true

func step():int {
    counter = counter + LIMIT
    counter++
    on = false
    return counter
}

func shadow():int {
    let counter:int = 3
    return counter
}
`)
	want := []mir.Global{
		{Name: "LIMIT", Type: "int", Init: "16"},
		{Name: "NEG", Type: "long", Init: "-7"},
		{Name: "RATIO", Type: "float", Init: "2.0"},
		{Name: "NAME", Type: "string", Init: `"omni"`},
		{Name: "counter", Type: "int", Mutable: true, Init: "-1"},
		{Name: "on", Type: "bool", Mutable: true, Init: "true"},
	}
	if len(m.Globals) != len(want) {
		t.Fatalf("globals = %+v", m.Globals)
	}
	for i, g := range want {
		if m.Globals[i] != g {
			t.Errorf("global %d = %+v, want %+v", i, m.Globals[i], g)
		}
	}
	text := printer.Format(m)
	for _, s := range []string{
		"global let @LIMIT:int = 16",
		"%0 = global.load.int @counter",
		"%1 = global.load.int @LIMIT",
		"global.store.int @counter, %2",
		"global.store.bool @on, %",
	} {
		if !strings.Contains(text, s) {
			t.Errorf("MIR lacks %q:\n%s", s, text)
		}
	}
	// A local shadows the global: no global access in shadow().
	for _, b := range findFunc(m, "shadow").Blocks {
		for _, inst := range b.Instructions {
			if strings.HasPrefix(inst.Op, "global.") {
				t.Errorf("shadowed global accessed: %+v", inst)
			}
		}
	}
}

func TestGlobalInitializerMustBeConstant(t *testing.T) {
	for _, src := range []string{
		"func f():int => 3\nlet X:int = f()",
		"let X:int = 1 + 2",
		"var A:int = 1\nlet B:int = A",
		"let S:string = \"a\" + \"b\"",
	} {
		_, err := lower(t, src)
		if err == nil || !strings.Contains(err.Error(), "must be a constant expression") {
			t.Errorf("%q: got %v", src, err)
		}
	}
}

// Ranging over an array whose literal is not in the current block reads the
// length at run time instead of assuming one element.
func TestRangeForLength(t *testing.T) {
	m := mustLower(t, `
func sum(xs:array<int>):int {
    var s:int = 0
    for x in xs {
        s = s + x
    }
    return s
}
func lit():int {
    var s:int = 0
    for x in [1, 2, 3] {
        s = s + x
    }
    return s
}
`)
	text := printer.Format(&mir.Module{Functions: []*mir.Function{findFunc(m, "sum")}})
	if !strings.Contains(text, "= call.int len, %0") {
		t.Errorf("range over a parameter must use len:\n%s", text)
	}
	text = printer.Format(&mir.Module{Functions: []*mir.Function{findFunc(m, "lit")}})
	if strings.Contains(text, "call.int len") || !strings.Contains(text, "const.int 3:int") {
		t.Errorf("range over a literal should use its constant length:\n%s", text)
	}
}
