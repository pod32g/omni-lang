package passes

import (
	"fmt"
	"strings"

	"github.com/omni-lang/omni/internal/mir"
)

// Pass is a function-level MIR transformation. Run reports whether it changed
// the function. Passes never see extern functions.
type Pass struct {
	Name string
	Run  func(fn *mir.Function) bool
}

// Optimization levels (see docs/spec/mir.md, "Optimization levels"):
//
//	O0          no MIR optimisation (verification only)
//	O1, O2, O3  constant folding, branch folding, unreachable-block
//	            elimination, jump threading and dead pure-instruction
//	            elimination, iterated to a fixed point.
//
// O2 and O3 currently run the same MIR passes as O1; the level is also passed
// to the C compiler by the C backend.

// PassesForLevel returns the ordered pass list for an optimisation level.
// Accepted spellings: "", "0", "O0", "-O0", ..., "O3", "Os", "Oz" (Os/Oz map
// to O1-equivalent MIR passes).
func PassesForLevel(level string) ([]Pass, error) {
	l := strings.TrimPrefix(strings.TrimPrefix(level, "-"), "O")
	switch l {
	case "", "0":
		return nil, nil
	case "1", "2", "3", "s", "z":
		return []Pass{
			{Name: "constfold", Run: ConstFoldFunction},
			{Name: "branchfold", Run: FoldBranches},
			{Name: "unreachable", Run: RemoveUnreachableBlocks},
			{Name: "jumpthread", Run: SimplifyJumps},
			{Name: "dce", Run: EliminateDeadCode},
		}, nil
	default:
		return nil, fmt.Errorf("unknown optimization level %q", level)
	}
}

// PassStat records the effect of one pass invocation on the whole module.
type PassStat struct {
	Name         string
	InstsBefore  int
	InstsAfter   int
	BlocksBefore int
	BlocksAfter  int
	FuncsChanged int
}

// Stats summarises an Optimize run.
type Stats struct {
	Iterations int
	Passes     []PassStat
}

// maxIterations bounds the fixed-point loop; every pass only ever shrinks the
// program or rewrites an instruction into a const, so a handful suffices.
const maxIterations = 8

// Optimize runs the passes for the given level over every non-extern function
// until nothing changes, re-verifying every function a pass changed right
// after that pass. The input is expected to verify already.
func Optimize(mod *mir.Module, level string) (*Stats, error) {
	pipeline, err := PassesForLevel(level)
	if err != nil {
		return nil, err
	}
	stats := &Stats{}
	if mod == nil || len(pipeline) == 0 {
		return stats, nil
	}
	globals := globalsOf(mod)
	for iter := 0; iter < maxIterations; iter++ {
		stats.Iterations++
		changed := false
		for _, p := range pipeline {
			st := PassStat{Name: p.Name, InstsBefore: CountInstructions(mod), BlocksBefore: countBlocks(mod)}
			for _, fn := range mod.Functions {
				if fn == nil || fn.Extern || len(fn.Blocks) == 0 {
					continue
				}
				if !p.Run(fn) {
					continue
				}
				changed = true
				st.FuncsChanged++
				// Passes are function-local, so re-verifying the changed
				// function is equivalent to re-verifying the module.
				if err := verifyFunctionIn(fn, globals); err != nil {
					return stats, fmt.Errorf("after pass %s: %w", p.Name, err)
				}
			}
			st.InstsAfter = CountInstructions(mod)
			st.BlocksAfter = countBlocks(mod)
			stats.Passes = append(stats.Passes, st)
		}
		if !changed {
			break
		}
	}
	return stats, nil
}

// CountInstructions returns the number of non-terminator instructions.
func CountInstructions(mod *mir.Module) int {
	n := 0
	for _, fn := range mod.Functions {
		if fn == nil {
			continue
		}
		for _, b := range fn.Blocks {
			n += len(b.Instructions)
		}
	}
	return n
}

func countBlocks(mod *mir.Module) int {
	n := 0
	for _, fn := range mod.Functions {
		if fn != nil {
			n += len(fn.Blocks)
		}
	}
	return n
}

// Pipeline is the legacy entry point used by tools and tests: it verifies the
// module and runs the passes for Level (default O0, i.e. verification only).
type Pipeline struct {
	Name  string
	Level string
}

// NewPipeline constructs a verification-only pipeline descriptor.
func NewPipeline(name string) Pipeline {
	return Pipeline{Name: name}
}

// Run verifies the module and optimises it in place at p.Level. The module's
// functions are shared with the argument (they are pointers).
func (p Pipeline) Run(mod mir.Module) (mir.Module, error) {
	if err := Verify(&mod); err != nil {
		return mir.Module{}, err
	}
	if _, err := Optimize(&mod, p.Level); err != nil {
		return mir.Module{}, err
	}
	return mod, nil
}
