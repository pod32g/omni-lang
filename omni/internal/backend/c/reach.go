package cbackend

import (
	"strings"

	"github.com/omni-lang/omni/internal/mir"
	"github.com/omni-lang/omni/internal/types"
)

// reachableModule drops functions that nothing uses and that may not compile:
// those of std modules, some of which have placeholder bodies, and those of the
// program that have no C signature (generic functions, any and union
// parameters; the checker rejects their calls). A function is used if another
// used function, or any function of the program, calls it, refers to it as a
// value (func.ref, closures) or names it in any literal operand.
func reachableModule(mod *mir.Module) *mir.Module {
	if mod == nil {
		return mod
	}
	byName := make(map[string]*mir.Function, len(mod.Functions))
	for _, fn := range mod.Functions {
		byName[fn.Name] = fn
	}
	seen := map[string]bool{}
	var work []string
	for _, fn := range mod.Functions {
		if !strings.Contains(fn.Name, ".") && hasCSignature(mod, fn) {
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
	pruned.Structs = usedStructs(&pruned)
	return &pruned
}

// usedStructs returns the structs of mod that its functions and globals
// mention, directly or in a field. The others may have fields without a C type.
func usedStructs(mod *mir.Module) []mir.Struct {
	byName := make(map[string]*mir.Struct, len(mod.Structs))
	for i := range mod.Structs {
		byName[mod.Structs[i].Name] = &mod.Structs[i]
	}
	used := map[string]bool{}
	var mention func(t string)
	mention = func(t string) {
		types.Rewrite(t, func(t string) string {
			base, _, _ := types.Generic(t)
			if st := byName[base]; st != nil && !used[base] {
				used[base] = true
				for _, f := range st.Fields {
					mention(f.Type)
				}
			}
			return t
		})
	}
	for _, g := range mod.Globals {
		mention(g.Type)
	}
	for _, fn := range mod.Functions {
		mention(fn.ReturnType)
		for _, p := range fn.Params {
			mention(p.Type)
		}
		for _, b := range fn.Blocks {
			for _, inst := range b.Instructions {
				mention(inst.Type)
				for _, op := range inst.Operands {
					mention(op.Type)
				}
				if inst.Op == "sizeof" {
					mention(inst.Operands[0].Literal)
				}
			}
		}
	}
	var structs []mir.Struct
	for _, st := range mod.Structs {
		if used[st.Name] {
			structs = append(structs, st)
		}
	}
	return structs
}

// hasCSignature reports whether C has a type for each parameter of fn and for
// its result.
func hasCSignature(mod *mir.Module, fn *mir.Function) bool {
	known := map[string]bool{"array": true, "map": true, "Promise": true}
	for _, st := range mod.Structs {
		known[st.Name] = true
	}
	ok := true
	check := func(t string) {
		ok = ok && !strings.Contains(t, "|")
		types.Rewrite(t, func(t string) string {
			base, _, _ := types.Generic(t)
			ok = ok && (known[base] || isPrimitiveType(base))
			return t
		})
	}
	check(fn.ReturnType)
	for _, p := range fn.Params {
		check(p.Type)
	}
	return ok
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
		known := map[mir.ValueID]string{}
		for _, p := range fn.Params {
			known[p.ID] = p.Type
		}
		for _, b := range fn.Blocks {
			for i := range b.Instructions {
				inst := &b.Instructions[i]
				if inst.ID != mir.InvalidValue && inst.Type != "" && inst.Type != inferTypePlaceholder {
					known[inst.ID] = inst.Type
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
					if k, ok := known[target.Value]; ok {
						t = k
					}
				}
				if elem, ok := arrayElem(t); ok && elem != inferTypePlaceholder && elem != "<infer>" {
					inst.Type = elem
					known[inst.ID] = elem
				}
			}
		}
	}
}
