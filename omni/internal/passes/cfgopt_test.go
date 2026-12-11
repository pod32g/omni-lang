package passes

import (
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/mir"
)

func TestFoldBranchesConstantCondition(t *testing.T) {
	runPass(t, FoldBranches, `
func f():int
  block entry:
    %0 = const.bool false:bool
    cbr %0, then_0, else_1
  block then_0:
    %1 = const.int 1:int
    ret %1
  block else_1:
    %2 = const.int 2:int
    cbr true, a_2, a_2
  block a_2:
    ret %2
`, `
func f():int
  block entry:
    %0 = const.bool false:bool
    br else_1
  block then_0:
    %1 = const.int 1:int
    ret %1
  block else_1:
    %2 = const.int 2:int
    br a_2
  block a_2:
    ret %2
`)
}

// A condition held in a register (a mutable variable) is never folded.
func TestFoldBranchesSkipsRegisters(t *testing.T) {
	src := `
func f(n:int):int
  block entry:
    %1 = const.bool true:bool
    br while_header_0
  block while_header_0:
    cbr %1, while_body_1, while_exit_2
  block while_body_1:
    %2 = assign.bool %1, false:bool
    br while_header_0
  block while_exit_2:
    ret %0
`
	runPass(t, FoldBranches, src, src)
}

func TestRemoveUnreachableBlocksWithPhi(t *testing.T) {
	runPass(t, RemoveUnreachableBlocks, `
func f(c:bool):int
  block entry:
    br join_2
  block dead_1:
    %1 = const.int 5:int
    br join_2
  block join_2:
    %2 = phi.int %0, entry, %1, dead_1
    ret %2
  block dead_3:
    br dead_1
`, `
func f(c:bool):int
  block entry:
    br join_2
  block join_2:
    %2 = phi.int %0, entry
    ret %2
`)
}

func TestSimplifyJumpsThreadAndMerge(t *testing.T) {
	runPass(t, SimplifyJumps, `
func f(c:bool):int
  block entry:
    %1 = const.int 1:int
    cbr %0, then_0, merge_1
  block then_0:
    br merge_1
  block merge_1:
    br tail_2
  block tail_2:
    %2 = add.int %1, %1
    ret %2
`, `
func f(c:bool):int
  block entry:
    %1 = const.int 1:int
    cbr %0, tail_2, tail_2
  block tail_2:
    %2 = add.int %1, %1
    ret %2
`)
}

// Infinite loops made of empty blocks must survive threading.
func TestSimplifyJumpsKeepsEmptyLoop(t *testing.T) {
	src := `
func f():void
  block entry:
    br a_0
  block a_0:
    br b_1
  block b_1:
    br a_0
`
	mod := parseMIR(t, src)
	SimplifyJumps(mod.Functions[0])
	if err := Verify(mod); err != nil {
		t.Fatal(err)
	}
	g := buildCFG(mod.Functions[0])
	// The loop must still be there: some reachable block branches back.
	foundCycle := false
	for _, b := range g.rpo {
		for _, s := range g.succs[b] {
			if g.order[s] <= g.order[b] {
				foundCycle = true
			}
		}
	}
	if !foundCycle {
		t.Fatalf("infinite loop removed:\n%s", formatMIR(mod))
	}
}

// Merging only pulls later blocks into earlier ones (C backend type
// inference walks blocks in order).
func TestSimplifyJumpsNoBackwardMerge(t *testing.T) {
	src := `
func f(c:bool):int
  block entry:
    cbr %0, b_2, c_3
  block a_1:
    %2 = add.int %1, %1
    ret %2
  block b_2:
    %1 = const.int 2:int
    br a_1
  block c_3:
    %3 = const.int 3:int
    ret %3
`
	runPass(t, SimplifyJumps, src, src)
}

func TestEliminateDeadCode(t *testing.T) {
	runPass(t, EliminateDeadCode, `
func f(x:int):int
  block entry:
    %1 = const.int 0:int
    %2 = const.int 2:int
    %3 = div.int %0, %1
    %4 = div.int %0, %2
    %5 = add.int %4, %4
    %6 = call.void std.io.println, %0
    %7 = const.int 9:int
    %8 = assign.int %7, %0
    %9 = cast.int %0
    %10 = cast.string %0
    %11 = index.int %0, %2
    %12 = strcat.string %10, %10
    ret %0
`, `
func f(x:int):int
  block entry:
    %1 = const.int 0:int
    %2 = const.int 2:int
    %3 = div.int %0, %1
    %6 = call.void std.io.println, %0
    %7 = const.int 9:int
    %8 = assign.int %7, %0
    %9 = cast.int %0
    %10 = cast.string %0
    %11 = index.int %0, %2
    %12 = strcat.string %10, %10
    ret %0
`)
}

func TestOptimizeLevels(t *testing.T) {
	src := `
func f():int
  block entry:
    %0 = const.int 6:int
    %1 = const.int 7:int
    %2 = mul.int %0, %1
    %3 = cmp.eq.bool %2, 42:int
    cbr %3, then_0, else_1
  block then_0:
    ret %2
  block else_1:
    %4 = call.void std.io.println, %2
    ret %0
`
	for _, lvl := range []string{"", "O0", "0"} {
		mod := parseMIR(t, src)
		if _, err := Optimize(mod, lvl); err != nil {
			t.Fatal(err)
		}
		if got := normalize(formatMIR(mod)); got != normalize(src) {
			t.Fatalf("level %q changed the MIR:\n%s", lvl, got)
		}
	}
	for _, lvl := range []string{"O1", "O2", "O3", "-O2", "Os"} {
		mod := parseMIR(t, src)
		stats, err := Optimize(mod, lvl)
		if err != nil {
			t.Fatal(err)
		}
		want := `
func f():int
  block entry:
    %2 = const.int 42:int
    ret %2
`
		if got := normalize(formatMIR(mod)); got != normalize(want) {
			t.Fatalf("level %q:\n%s", lvl, got)
		}
		if stats.Iterations < 1 || len(stats.Passes) == 0 {
			t.Fatalf("missing stats: %+v", stats)
		}
	}
	if _, err := Optimize(parseMIR(t, src), "O9"); err == nil {
		t.Fatal("expected error for unknown level")
	}
}

// Extern functions are skipped by every pass.
func TestOptimizeSkipsExtern(t *testing.T) {
	mod := parseMIR(t, `
func main():int
  block entry:
    %0 = call.int ext_fn
    ret %0
`)
	mod.Functions = append(mod.Functions, &mir.Function{Name: "ext_fn", ReturnType: "int", Extern: true})
	if _, err := Optimize(mod, "O2"); err != nil {
		t.Fatal(err)
	}
	if len(mod.Functions[1].Blocks) != 0 {
		t.Fatal("extern function gained blocks")
	}
}

// Global loads are never folded or propagated (another function may store
// to the global) and global stores are never removed.
func TestOptimizeKeepsGlobalAccesses(t *testing.T) {
	src := `
global let @K:int = 5
global var @n:int = 0

func f():int
  block entry:
    %0 = global.load.int @K
    %1 = global.load.int @n
    %2 = add.int %0, 1:int
    global.store.int @n, %2
    %3 = global.load.int @n
    ret %3
`
	mod := parseMIR(t, src)
	if _, err := Optimize(mod, "O2"); err != nil {
		t.Fatal(err)
	}
	got := normalize(formatMIR(mod))
	for _, want := range []string{"%0 = global.load.int @K", "%2 = add.int %0, 1:int", "global.store.int @n, %2", "%3 = global.load.int @n", "global let @K:int = 5"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q after O2:\n%s", want, got)
		}
	}
}
