package builder

import (
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/ast"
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

func memberTypes(fn *mir.Function) []string {
	var out []string
	for _, b := range fn.Blocks {
		for _, inst := range b.Instructions {
			if inst.Op == "member" || inst.Op == "member.assign" {
				out = append(out, inst.Op+"."+inst.Type+" "+inst.Operands[1].Literal)
			}
		}
	}
	return out
}

func TestMemberOpsCarryDeclaredFieldTypes(t *testing.T) {
	m := mustLower(t, `
struct Inner {
    name:string
    flag:bool
}
struct Outer {
    inner:Inner
    count:long
}
struct Box<T> {
    value:T
}
func f(o:Outer, b:Box<string>):string {
    o.inner.name = "x"
    let c:long = o.count
    return b.value + o.inner.name
}
`)
	if len(m.Structs) != 3 || m.Structs[1].Name != "Outer" || m.Structs[1].Fields[0] != (mir.StructField{Name: "inner", Type: "Inner"}) || m.Structs[2].TypeParams[0] != "T" {
		t.Fatalf("struct declarations: %+v", m.Structs)
	}
	got := strings.Join(memberTypes(findFunc(m, "f")), "; ")
	want := "member.Inner inner; member.assign.string name; member.assign.Inner inner; member.long count; member.string value; member.Inner inner; member.string name"
	if got != want {
		t.Fatalf("member ops:\n got  %s\n want %s", got, want)
	}
}

// Structs inside imported modules are registered under qualified names but
// referred to unqualified by the module's own functions.
func TestMemberTypesInsideModules(t *testing.T) {
	// Simulate import merging: qualify the declarations.
	mod, err := parser.Parse("t.omni", "struct Duration {\n seconds:int\n label:string\n}\nfunc use(d:Duration):string => d.label\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range mod.Decls {
		switch decl := d.(type) {
		case *ast.StructDecl:
			decl.Name = "std.time." + decl.Name
		case *ast.FuncDecl:
			decl.Name = "std.time." + decl.Name
		}
	}
	built, err := BuildModule(mod)
	if err != nil {
		t.Fatal(err)
	}
	if got := memberTypes(findFunc(built, "std.time.use")); len(got) != 1 || got[0] != "member.string label" {
		t.Fatalf("got %v", got)
	}
}

// Struct values are copied on binding so `var q = p; q.a = ...` and
// `let r = p; p.a = ...` cannot affect each other (ADR-004 value semantics).
func TestStructBindingCopies(t *testing.T) {
	m := mustLower(t, `
struct P {
    a:int
}
func f(p:P):int {
    var q:P = p
    let r:P = q
    q.a = 1
    return r.a
}
`)
	casts := 0
	for _, inst := range findFunc(m, "f").Blocks[0].Instructions {
		if inst.Op == "cast" && inst.Type == "P" {
			casts++
		}
	}
	if casts != 2 {
		t.Fatalf("expected 2 struct copies, got %d:\n%s", casts, printer.Format(m))
	}
}

// Arguments and method-call targets are lowered exactly once.
func TestCallArgumentsLoweredOnce(t *testing.T) {
	m := mustLower(t, `
import std
func mk():array<int> => [1, 2]
func f():int {
    let xs:array<int> = std.array.append(mk(), 3)
    std.io.println("x")
    return 0
}
`)
	calls := 0
	for _, b := range findFunc(m, "f").Blocks {
		for _, inst := range b.Instructions {
			if inst.Op == "call" && inst.Operands[0].Literal == "mk" {
				calls++
			}
		}
	}
	if calls != 1 {
		t.Fatalf("mk() lowered %d times:\n%s", calls, printer.Format(m))
	}
}

func TestExceptionLowering(t *testing.T) {
	m := mustLower(t, `
func f(n:int):int {
    try {
        if n > 0 {
            throw "big"
        }
        return n
    } catch (e) {
        return 0 - 1
    } finally {
        n = n + 1
    }
}
`)
	text := printer.Format(m)
	for _, want := range []string{"try.push catch_", "catch.value.string", "try.push finally_rethrow_", "throw %", "try.pop"} {
		if !strings.Contains(text, want) {
			t.Errorf("MIR lacks %q:\n%s", want, text)
		}
	}
	// n is assigned in a function with try: it gets a local copy (volatile
	// in the C backend).
	entry := findFunc(m, "f").Blocks[0]
	if entry.Instructions[0].Op != "cast" {
		t.Errorf("expected the assigned parameter to be copied at entry:\n%s", text)
	}
}

func TestExceptionRejections(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"func f():int {\n try { return 1 } catch (a) { return 2 } catch (b) { return 3 }\n}", "only one catch clause"},
		{"func f():int {\n try { return 1 } catch (e:int) { return 2 }\n}", "catch clause type int"},
		{"func f():int {\n try { return 1 } finally { return 2 }\n}", "return inside a finally block"},
		{"func f():int {\n while true {\n  try { return 1 } finally { break }\n }\n return 0\n}", "break out of a finally block"},
		{"func f():int {\n throw 42\n}", "throw requires a string"},
	} {
		mod, err := parser.Parse("t.omni", tc.src)
		if err != nil {
			t.Fatalf("%q: parse: %v", tc.src, err)
		}
		_, err = BuildModule(mod)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: got %v, want error containing %q", tc.src, err, tc.want)
		}
	}
}

// Empty literals take the declared type (V36, V25), and the element type of
// a range over a std call result comes from its declared return type (V35).
func TestContextualTypes(t *testing.T) {
	m := mustLower(t, `
func f():map<string,int> => {}
func g(words:array<string>):int {
    var a:array<string> = []
    var m:map<string,int> = {}
    m = {}
    a = []
    for w in words {
        a = a
    }
    return 0
}
`)
	text := printer.Format(m)
	for _, want := range []string{
		"map.init.map<string,int>",
		"array.init.array<string>",
		"index.string %0",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, "<infer>") {
		t.Errorf("untyped literal left:\n%s", text)
	}
}
