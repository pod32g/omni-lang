package passes

import (
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/mir"
)

func TestVerifyRejects(t *testing.T) {
	tests := []struct {
		name, src, wantErr string
	}{
		{
			// The pre-fix builder output for
			//   var total = 7; if n > 0 { total = total + 1 }; return total
			// rebound `total` to the assign result, which only exists on one
			// path. The VM read it as <nil> when the branch was not taken.
			name: "use not dominated (assign result used after if)",
			src: `
func f(n:int):int
  block entry:
    %1 = const.int 7:int
    %2 = const.int 0:int
    %3 = cmp.gt.bool %0, %2
    cbr %3, then_0, merge_1
  block then_0:
    %4 = const.int 1:int
    %5 = add.int %1, %4
    %6 = assign.int %1, %5
    br merge_1
  block merge_1:
    ret %6
`,
			wantErr: "uses %6 which does not dominate the use",
		},
		{
			name: "use not dominated (loop body value used after loop)",
			src: `
func f():int
  block entry:
    %0 = const.int 0:int
    br h_0
  block h_0:
    %1 = cmp.lt.bool %0, 3:int
    cbr %1, b_1, x_2
  block b_1:
    %2 = add.int %0, 1:int
    %3 = assign.int %0, %2
    br h_0
  block x_2:
    ret %2
`,
			wantErr: "does not dominate",
		},
		{
			name: "use before def in same block",
			src: `
func f():int
  block entry:
    %1 = add.int %0, %0
    %0 = const.int 1:int
    ret %1
`,
			wantErr: "does not dominate",
		},
		{
			name: "undefined value",
			src: `
func f():int
  block entry:
    ret %7
`,
			wantErr: "uses undefined value %7",
		},
		{
			name: "undefined value in unreachable block",
			src: `
func f():int
  block entry:
    %0 = const.int 1:int
    ret %0
  block dead_0:
    ret %9
`,
			wantErr: "uses undefined value %9",
		},
		{
			name: "value defined twice",
			src: `
func f():int
  block entry:
    %1 = const.int 1:int
    %1 = const.int 2:int
    ret %1
`,
			wantErr: "defines %1 more than once",
		},
		{
			name: "instruction redefines parameter",
			src: `
func f(a:int):int
  block entry:
    %0 = const.int 2:int
    ret %0
`,
			wantErr: "defines %0 more than once",
		},
		{
			name: "duplicate block",
			src: `
func f():void
  block entry:
    br entry
  block entry:
    ret
`,
			wantErr: "duplicate block name",
		},
		{
			name: "missing branch target",
			src: `
func f():void
  block entry:
    br nowhere
`,
			wantErr: `branch target "nowhere" not found`,
		},
		{
			name: "operand count",
			src: `
func f():int
  block entry:
    %0 = const.int 1:int
    %1 = add.int %0
    ret %1
`,
			wantErr: "add expects 2 operands, got 1",
		},
		{
			name: "const with value operand",
			src: `
func f(a:int):int
  block entry:
    %1 = const.int %0
    ret %1
`,
			wantErr: "const operand must be a literal",
		},
		{
			name: "assign to literal",
			src: `
func f():int
  block entry:
    %1 = assign.int 3:int, 4:int
    ret 1:int
`,
			wantErr: "assign target must be a value register",
		},
		{
			name: "ret value in void function",
			src: `
func f():void
  block entry:
    ret 1:int
`,
			wantErr: "ret with a value in void function",
		},
		{
			name: "ret without value in non-void function",
			src: `
func f():int
  block entry:
    ret
`,
			wantErr: "must carry exactly one value",
		},
		{
			name: "cbr with non-boolean literal",
			src: `
func f():void
  block entry:
    cbr 1, entry, entry
`,
			wantErr: "literal condition must be true or false",
		},
		{
			name: "phi incoming from non-predecessor",
			src: `
func f(a:int):int
  block entry:
    br j_1
  block other_0:
    ret %0
  block j_1:
    %1 = phi.int %0, other_0
    ret %1
`,
			wantErr: "is not a predecessor",
		},
		{
			name: "phi missing a predecessor",
			src: `
func f(c:bool):int
  block entry:
    cbr %0, a_0, j_1
  block a_0:
    br j_1
  block j_1:
    %1 = phi.bool %0, entry
    ret 1:int
`,
			wantErr: "1 incoming values for 2 predecessors",
		},
		{
			name: "phi after non-phi",
			src: `
func f(c:bool):int
  block entry:
    br j_1
  block j_1:
    %1 = const.int 1:int
    %2 = phi.bool %0, entry
    ret %1
`,
			wantErr: "phi after non-phi",
		},
		{
			name: "duplicate function",
			src: `
func f():void
  block entry:
    ret
func f():void
  block entry:
    ret
`,
			wantErr: `duplicate function "f"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Verify(parseMIR(t, tt.src))
			if err == nil {
				t.Fatalf("expected error containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestVerifyRejectsUnknownOp(t *testing.T) {
	mod := parseMIR(t, `
func f():int
  block entry:
    %0 = const.int 1:int
    %1 = add.int %0, %0
    ret %0
`)
	// The builder maps unsupported binary operators to "op.<tok>".
	mod.Functions[0].Blocks[0].Instructions[1].Op = "op.**"
	if err := Verify(mod); err == nil || !strings.Contains(err.Error(), `unsupported instruction "op.**"`) {
		t.Fatalf("got %v", err)
	}
}

func TestVerifyAccepts(t *testing.T) {
	tests := []struct{ name, src string }{
		{
			// Registers: reads after the loop use the register itself,
			// whose definition dominates everything after it.
			name: "mutable register in loop",
			src: `
func f(n:int):int
  block entry:
    %1 = const.int 0:int
    br h_0
  block h_0:
    %2 = cmp.lt.bool %1, %0
    cbr %2, b_1, x_2
  block b_1:
    %3 = add.int %1, 1:int
    %4 = assign.int %1, %3
    br h_0
  block x_2:
    ret %1
`,
		},
		{
			name: "phi with all predecessors",
			src: `
func f(c:bool):int
  block entry:
    %1 = const.int 1:int
    cbr %0, a_0, j_1
  block a_0:
    %2 = const.int 2:int
    br j_1
  block j_1:
    %3 = phi.int %1, entry, %2, a_0
    ret %3
`,
		},
		{
			// Dominance is not checked in unreachable code.
			name: "unreachable block uses a value from a sibling",
			src: `
func f(c:bool):int
  block entry:
    cbr %0, a_0, b_1
  block a_0:
    %1 = const.int 1:int
    ret %1
  block b_1:
    ret 2:int
  block dead_2:
    ret %1
`,
		},
		{
			name: "aggregates and calls",
			src: `
func f(a:int):void
  block entry:
    %1 = struct.init.Point Point, x, %0, y, %0
    %2 = member.int %1, x
    %3 = member.assign.int %1, y, %2
    %4 = array.init.array<int> %0, %2
    %5 = index.assign.int %4, %0, %2
    %6 = map.init.map<int,int> %0, %2
    %7 = func.ref.(int) -> int g
    %8 = func.call.<infer> %7, %0
    %9 = call.void std.io.println, %0
    ret
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := Verify(parseMIR(t, tt.src)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestVerifyExtern(t *testing.T) {
	ext := &mir.Function{Name: "puts", ReturnType: "int", Extern: true}
	if err := Verify(&mir.Module{Functions: []*mir.Function{ext}}); err != nil {
		t.Fatalf("extern without blocks: %v", err)
	}
	ext.Blocks = []*mir.BasicBlock{{Name: "entry", Terminator: mir.Terminator{Op: "ret"}}}
	if err := Verify(&mir.Module{Functions: []*mir.Function{ext}}); err == nil {
		t.Fatal("extern with blocks must be rejected")
	}
}

func TestDominators(t *testing.T) {
	mod := parseMIR(t, `
func f(c:bool):void
  block entry:
    br h_1
  block h_1:
    cbr %0, b_2, x_4
  block b_2:
    cbr %0, h_1, c_3
  block c_3:
    br h_1
  block x_4:
    ret
  block dead_5:
    br x_4
`)
	g := buildCFG(mod.Functions[0])
	want := map[int]int{0: 0, 1: 0, 2: 1, 3: 2, 4: 1, 5: -1}
	for b, idom := range want {
		if g.idom[b] != idom {
			t.Errorf("idom(%s) = %d, want %d", mod.Functions[0].Blocks[b].Name, g.idom[b], idom)
		}
	}
	if !g.dominates(1, 3) || g.dominates(2, 4) || g.dominates(5, 4) {
		t.Error("dominates() inconsistent with idom tree")
	}
}

func TestVerifyGlobals(t *testing.T) {
	ok := `
global let @K:int = 5
global var @n:int = 0
global var @s:string = "x"
global var @z:bool = <zero>

func f():int
  block entry:
    %0 = global.load.int @K
    %1 = global.load.int @n
    %2 = add.int %0, %1
    global.store.int @n, %2
    ret %2
`
	if err := Verify(parseMIR(t, ok)); err != nil {
		t.Fatalf("valid globals rejected: %v", err)
	}
	for _, tc := range []struct{ name, src, want string }{
		{"undeclared", `
func f():int
  block entry:
    %0 = global.load.int @missing
    ret %0
`, `undeclared global "missing"`},
		{"store to let", `
global let @K:int = 5
func f():void
  block entry:
    %0 = const.int 1:int
    global.store.int @K, %0
    ret
`, "global.store to immutable global K"},
		{"type mismatch", `
global var @n:int = 0
func f():long
  block entry:
    %0 = global.load.long @n
    ret %0
`, "declared int"},
		{"duplicate", `
global var @n:int = 0
global let @n:int = 1
`, `duplicate global "n"`},
		{"bad initializer", `
global var @n:int = abc
`, "invalid initializer"},
		{"name not literal", `
global var @n:int = 0
func f():int
  block entry:
    %0 = const.int 1:int
    %1 = global.load.int %0
    ret %1
`, "global name must be a literal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Verify(parseMIR(t, tc.src))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestVerifyStructs(t *testing.T) {
	ok := &mir.Module{Structs: []mir.Struct{{Name: "P", Fields: []mir.StructField{{Name: "a", Type: "int"}, {Name: "b", Type: "P2"}}}, {Name: "P2"}}}
	if err := Verify(ok); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mod  *mir.Module
		want string
	}{
		{&mir.Module{Structs: []mir.Struct{{Name: "P"}, {Name: "P"}}}, `duplicate struct "P"`},
		{&mir.Module{Structs: []mir.Struct{{Name: "P", Fields: []mir.StructField{{Name: "a", Type: "int"}, {Name: "a", Type: "long"}}}}}, `duplicate field "a"`},
		{&mir.Module{Structs: []mir.Struct{{Name: "P", Fields: []mir.StructField{{Name: "a"}}}}}, "empty name or type"},
	} {
		if err := Verify(tc.mod); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("got %v, want %q", err, tc.want)
		}
	}
}

func TestVerifyExceptionHandlers(t *testing.T) {
	ok := `
func f(n:int):int
  block entry:
    try.push h_1
    br body_0
  block body_0:
    try.pop
    ret %0
  block h_1:
    %1 = catch.value.string
    throw %1
`
	if err := Verify(parseMIR(t, ok)); err != nil {
		t.Fatalf("valid handlers rejected: %v", err)
	}
	for _, tc := range []struct{ name, src, want string }{
		{"push not last", `
func f():void
  block entry:
    try.push h_1
    try.pop
    ret
  block h_1:
    %1 = catch.value.string
    ret
`, "try.push must be the last instruction"},
		{"handler without catch.value", `
func f():void
  block entry:
    try.push h_1
    br b_0
  block b_0:
    try.pop
    ret
  block h_1:
    ret
`, "handler block must start with catch.value"},
		{"catch.value outside handler", `
func f():void
  block entry:
    %1 = catch.value.string
    ret
`, "catch.value must be the first instruction"},
		{"ret with active handler", `
func f():void
  block entry:
    try.push h_1
    br b_0
  block b_0:
    ret
  block h_1:
    %1 = catch.value.string
    ret
`, "ret with 1 active handlers"},
		{"unbalanced join", `
func f(c:bool):void
  block entry:
    cbr %0, a_0, j_2
  block a_0:
    try.push h_3
    br j_2
  block j_2:
    ret
  block h_3:
    %1 = catch.value.string
    ret
`, "active handlers"},
		{"pop without push", `
func f():void
  block entry:
    try.pop
    ret
`, "try.pop without an active handler"},
		{"handler uses try-body value", `
func f():int
  block entry:
    try.push h_1
    br b_0
  block b_0:
    %2 = const.int 1:int
    try.pop
    ret %2
  block h_1:
    %1 = catch.value.string
    ret %2
`, "does not dominate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Verify(parseMIR(t, tc.src))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// Optimisation keeps handlers reachable and try.push last in its block.
func TestOptimizeKeepsHandlers(t *testing.T) {
	mod := parseMIR(t, `
func f(n:int):int
  block entry:
    try.push h_1
    br body_0
  block body_0:
    try.pop
    ret %0
  block h_1:
    %1 = catch.value.string
    %2 = const.int 0:int
    ret %2
`)
	if _, err := Optimize(mod, "O2"); err != nil {
		t.Fatal(err)
	}
	got := normalize(formatMIR(mod))
	if !strings.Contains(got, "block h_1:") || !strings.Contains(got, "try.push h_1\nbr body_0") {
		t.Fatalf("handler structure changed:\n%s", got)
	}
}

func TestVerifyPointers(t *testing.T) {
	node := mir.Struct{Name: "Node", Fields: []mir.StructField{{Name: "value", Type: "int"}, {Name: "next", Type: "*Node"}}}
	parse := func(src string) *mir.Module {
		mod := parseMIR(t, src)
		mod.Structs = append(mod.Structs, node)
		return mod
	}
	ok := `
global var @g:long = 0
func f(p:*int,n:*Node,k:long):int
  block entry:
    %3 = ptr.load.int %0
    %4 = ptr.add.*int %0, %2
    ptr.store.int %4, %3
    %5 = ptr.field.*int %1, value
    %6 = ptr.field.**Node %1, next
    %7 = ptr.load.*Node %6
    %8 = global.addr.*long @g
    %9 = sizeof.long Node
    ptr.store.long %8, %9
    ret %3
`
	if err := Verify(parse(ok)); err != nil {
		t.Fatalf("valid pointer code rejected: %v", err)
	}
	for _, tc := range []struct{ name, body, want string }{
		{"load non-pointer", `%3 = ptr.load.int %2`, "ptr.load of non-pointer"},
		{"load wrong type", `%3 = ptr.load.long %0`, "ptr.load.long through *int"},
		{"store wrong value", `ptr.store.int %0, %2`, "ptr.store.int of a long through *int"},
		{"store with result", `%3 = ptr.store.long %0, %2`, "ptr.store"},
		{"add wrong result", `%3 = ptr.add.*long %0, %2`, "ptr.add.*long of *int"},
		{"add pointer offset", `%3 = ptr.add.*int %0, %0`, "offset must be an int or long"},
		{"field of non-struct", `%3 = ptr.field.*int %0, value`, "does not point to a struct"},
		{"missing field", `%3 = ptr.field.*int %1, nope`, `no field "nope"`},
		{"field type", `%3 = ptr.field.*long %1, value`, "with type int"},
		{"addr of let", `%3 = global.addr.*int @K`, "global.addr of immutable global K"},
		{"addr type", `%3 = global.addr.*int @g`, "declared *long"},
		{"sizeof type", `%3 = sizeof.int Node`, "sizeof has type long"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "global var @g:long = 0\nglobal let @K:int = 1\nfunc f(p:*int,n:*Node,k:long):void\n  block entry:\n    " + tc.body + "\n    ret\n"
			err := Verify(parse(src))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestOptimizeKeepsPointerAccesses(t *testing.T) {
	// Loads and stores are memory accesses: dead loads may fault and stores
	// are side effects, so neither is removed; unused address arithmetic is.
	src := `
func f(p:*int):void
  block entry:
    %1 = ptr.load.int %0
    %2 = const.int 1:int
    %3 = ptr.add.*int %0, %2
    %4 = const.int 7:int
    ptr.store.int %0, %4
    %5 = sizeof.long int
    ret
`
	mod := parseMIR(t, src)
	if _, err := Optimize(mod, "O2"); err != nil {
		t.Fatal(err)
	}
	got := formatMIR(mod)
	for _, want := range []string{"ptr.load.int %0", "ptr.store.int %0"} {
		if !strings.Contains(got, want) {
			t.Errorf("optimizer removed %q:\n%s", want, got)
		}
	}
	for _, gone := range []string{"ptr.add", "sizeof"} {
		if strings.Contains(got, gone) {
			t.Errorf("unused %s kept:\n%s", gone, got)
		}
	}
}
