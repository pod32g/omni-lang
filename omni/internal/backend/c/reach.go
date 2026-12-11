package cbackend

import (
	"strings"

	"github.com/omni-lang/omni/internal/mir"
)

// reachableModule drops imported (module-qualified, e.g. std.*) functions
// that are not reachable from main or from any program-level function:
// called directly, referenced as a value (func.ref, closures) or named by any
// literal operand. Std modules declare many functions a program never uses,
// and some cannot be lowered to C at all. Functions declared by the program
// itself are always kept. Modules without main are returned unchanged.
func reachableModule(mod *mir.Module) *mir.Module {
	if mod == nil {
		return mod
	}
	byName := make(map[string]*mir.Function, len(mod.Functions))
	for _, fn := range mod.Functions {
		byName[fn.Name] = fn
	}
	if byName["main"] == nil {
		return mod
	}
	seen := map[string]bool{}
	var work []string
	for _, fn := range mod.Functions {
		if !strings.Contains(fn.Name, ".") {
			work = append(work, fn.Name)
		}
	}
	visit := func(name string) {
		if _, ok := byName[name]; ok && !seen[name] {
			work = append(work, name)
		}
	}
	for len(work) > 0 {
		name := work[len(work)-1]
		work = work[:len(work)-1]
		if seen[name] {
			continue
		}
		seen[name] = true
		for _, b := range byName[name].Blocks {
			for _, inst := range b.Instructions {
				for _, op := range inst.Operands {
					if op.Kind == mir.OperandLiteral {
						visit(op.Literal)
					}
				}
			}
		}
	}
	pruned := *mod
	pruned.Functions = nil
	for _, fn := range mod.Functions {
		if seen[fn.Name] {
			pruned.Functions = append(pruned.Functions, fn)
		}
	}
	return &pruned
}

// StdRuntimeFunction reports whether calls to the std function name (its
// qualified name, e.g. std.string.length) are lowered to a C runtime function
// rather than to the function's compiled OmniLang body, and which one.
func StdRuntimeFunction(name string) (string, bool) {
	g := NewCGenerator(&mir.Module{})
	if !g.isStdFunction(name) {
		return "", false
	}
	if c, ok := stdRuntimeCalls[name]; ok {
		return c, true
	}
	if strings.HasPrefix(name, "std.array.") && name != "std.array.length" {
		return "(slice helpers, lowered at the call site)", true
	}
	if c := g.mapFunctionName(name); strings.HasPrefix(c, "omni_") {
		return c, true
	}
	if g.hasRuntimeImplementation(name) {
		return "(lowered at the call site)", true
	}
	return "", false
}

// inferElementTypes fills in the result type of `index` instructions the
// builder left as <infer> from the indexed array's element type (e.g. indexing
// the array<string> returned by a call), so the C variable gets the right type.
func inferElementTypes(mod *mir.Module) {
	for _, fn := range mod.Functions {
		types := map[mir.ValueID]string{}
		for _, p := range fn.Params {
			types[p.ID] = p.Type
		}
		for _, b := range fn.Blocks {
			for i := range b.Instructions {
				inst := &b.Instructions[i]
				if inst.ID != mir.InvalidValue && inst.Type != "" && inst.Type != inferTypePlaceholder {
					types[inst.ID] = inst.Type
				}
			}
		}
		for _, b := range fn.Blocks {
			for i := range b.Instructions {
				inst := &b.Instructions[i]
				if inst.Op != "index" || (inst.Type != "" && inst.Type != inferTypePlaceholder) || len(inst.Operands) == 0 {
					continue
				}
				target := inst.Operands[0]
				t := target.Type
				if target.Kind == mir.OperandValue {
					if known, ok := types[target.Value]; ok {
						t = known
					}
				}
				if elem, ok := arrayElem(t); ok && elem != inferTypePlaceholder && elem != "<infer>" {
					inst.Type = elem
					types[inst.ID] = elem
				}
			}
		}
	}
}
