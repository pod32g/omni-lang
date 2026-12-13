package compiler

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/omni-lang/omni/internal/mir"
	"github.com/omni-lang/omni/internal/moduleloader"
	"github.com/omni-lang/omni/internal/types"
)

// canonicalizeStdAliases rewrites references to std functions imported under
// an alias (`import std.string as str` -> str.length, or the implicit
// `string.length`) to their qualified name (std.string.length) and drops the
// alias copies. Backends recognise runtime-provided std functions and
// intrinsics by qualified name only, so without this an aliased call ran the
// placeholder body instead (V30).
func canonicalizeStdAliases(mod *mir.Module, aliases map[string]string) {
	if mod == nil || len(aliases) == 0 {
		return
	}
	defined := make(map[string]bool, len(mod.Functions))
	for _, fn := range mod.Functions {
		defined[fn.Name] = true
	}
	canonical := func(name string) (string, bool) {
		i := strings.LastIndex(name, ".")
		if i <= 0 {
			return "", false
		}
		qualified, ok := aliases[name[:i]]
		if !ok || qualified == name[:i] {
			return "", false
		}
		target := qualified + "." + name[i+1:]
		return target, defined[target]
	}
	kept := mod.Functions[:0]
	for _, fn := range mod.Functions {
		if _, isAlias := canonical(fn.Name); isAlias {
			continue
		}
		kept = append(kept, fn)
	}
	mod.Functions = kept

	// Types have one name too: the C backend lays out each name separately.
	typ := func(t *string) {
		*t = types.Rewrite(*t, func(t string) string {
			base, _, _ := types.Generic(t)
			if i := strings.LastIndex(base, "."); i > 0 && aliases[base[:i]] != "" {
				return aliases[base[:i]] + t[i:]
			}
			return t
		})
	}
	structs := mod.Structs[:0]
	seen := map[string]bool{}
	for _, st := range mod.Structs {
		typ(&st.Name)
		if seen[st.Name] {
			continue
		}
		seen[st.Name] = true
		for i := range st.Fields {
			typ(&st.Fields[i].Type)
		}
		structs = append(structs, st)
	}
	mod.Structs = structs
	for _, fn := range mod.Functions {
		typ(&fn.ReturnType)
		for i := range fn.Params {
			typ(&fn.Params[i].Type)
		}
		for _, b := range fn.Blocks {
			for i := range b.Instructions {
				inst := &b.Instructions[i]
				typ(&inst.Type)
				for j := range inst.Operands {
					typ(&inst.Operands[j].Type)
				}
			}
			for j := range b.Terminator.Operands {
				typ(&b.Terminator.Operands[j].Type)
			}
		}
	}

	for _, fn := range mod.Functions {
		// A std function calling a sibling by its bare name (e.g. join
		// inside std.string.join_lines) means the sibling in its module.
		prefix := ""
		if i := strings.LastIndex(fn.Name, "."); i > 0 {
			prefix = fn.Name[:i+1]
		}
		for _, b := range fn.Blocks {
			for i := range b.Instructions {
				ops := b.Instructions[i].Operands
				for j := range ops {
					if ops[j].Kind != mir.OperandLiteral {
						continue
					}
					lit := ops[j].Literal
					if target, ok := canonical(lit); ok {
						ops[j].Literal = target
					} else if prefix != "" && isBareName(lit) && !defined[lit] && defined[prefix+lit] {
						ops[j].Literal = prefix + lit
					}
				}
			}
		}
	}
}

func isBareName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// stdImports collects std import information while merging imports.
type stdImports struct {
	aliases       map[string]string                     // namespace -> qualified std module
	unimplemented map[string]moduleloader.Unimplemented // qualified function -> tag
}

func newStdImports() *stdImports {
	return &stdImports{aliases: map[string]string{}, unimplemented: map[string]moduleloader.Unimplemented{}}
}

// checkUnimplementedStd rejects programs that use a std function or type tagged
// @unimplemented for this backend ("vm" or "c"; its body is a placeholder),
// directly or through other std functions, instead of silently running the
// placeholder. Only code reachable from the program's own functions counts.
func checkUnimplementedStd(mod *mir.Module, tags map[string]moduleloader.Unimplemented, backend string) error {
	if mod == nil || len(tags) == 0 {
		return nil
	}
	unimplemented := map[string]string{}
	for name, tag := range tags {
		if tag.Applies(backend) {
			unimplemented[name] = tag.Reason
		}
	}
	byName := make(map[string]*mir.Function, len(mod.Functions))
	var work []string
	for _, fn := range mod.Functions {
		byName[fn.Name] = fn
		if !strings.Contains(fn.Name, ".") {
			work = append(work, fn.Name)
		}
	}
	caller := map[string]string{}
	seen := map[string]bool{}
	var used []string
	for len(work) > 0 {
		name := work[len(work)-1]
		work = work[:len(work)-1]
		if seen[name] {
			continue
		}
		seen[name] = true
		fn := byName[name]
		if fn == nil {
			continue
		}
		use := func(target string) bool {
			if _, bad := unimplemented[target]; !bad {
				return false
			}
			if _, dup := caller[target]; !dup {
				caller[target] = name
				used = append(used, target)
			}
			return true
		}
		for _, b := range fn.Blocks {
			for _, inst := range b.Instructions {
				types.Rewrite(inst.Type, func(t string) string {
					base, _, _ := types.Generic(t)
					use("type " + base)
					return t
				})
				for _, op := range inst.Operands {
					if op.Kind != mir.OperandLiteral {
						continue
					}
					target := op.Literal
					if use(target) {
						continue
					}
					if byName[target] != nil && !seen[target] {
						work = append(work, target)
					}
				}
			}
		}
	}
	if len(used) == 0 {
		return nil
	}
	sort.Strings(used)
	var msgs []string
	given := map[string]bool{} // reasons: many functions share one
	for _, name := range used {
		msg := fmt.Sprintf("%s is not implemented yet%s (used by %s)", name, backendNote(tags[name].Backend), caller[name])
		if r := unimplemented[name]; r != "" && !given[r] {
			given[r] = true
			msg += ": " + r
		}
		msgs = append(msgs, msg)
	}
	return fmt.Errorf("%s; see docs/STDLIB.md", strings.Join(msgs, "; "))
}

var typeParamRe = regexp.MustCompile(`\b[A-Z]\b`)

// fixStdCallResultTypes sets the result type of calls to non-generic std
// functions to the function's declared return type. The checker still types
// some std calls by name (e.g. every std.string.* call as string, std.os.*
// as void: V18, V30); the VM is dynamically typed, but the C backend declares
// variables from these types.
func fixStdCallResultTypes(mod *mir.Module) {
	if mod == nil {
		return
	}
	ret := map[string]string{}
	for _, fn := range mod.Functions {
		if !strings.HasPrefix(fn.Name, "std.") || fn.ReturnType == "" || typeParamRe.MatchString(fn.ReturnType) {
			continue
		}
		generic := false
		for _, p := range fn.Params {
			generic = generic || typeParamRe.MatchString(p.Type)
		}
		if !generic {
			ret[fn.Name] = fn.ReturnType
		}
	}
	for _, fn := range mod.Functions {
		fixed := map[mir.ValueID]string{}
		for _, b := range fn.Blocks {
			for i := range b.Instructions {
				inst := &b.Instructions[i]
				if inst.Op != "call" || len(inst.Operands) == 0 || inst.Operands[0].Kind != mir.OperandLiteral {
					continue
				}
				if r, ok := ret[inst.Operands[0].Literal]; ok && inst.Type != r && !strings.HasPrefix(r, "Promise<") {
					inst.Type = r
					if inst.ID != mir.InvalidValue {
						fixed[inst.ID] = r
					}
				}
			}
		}
		if len(fixed) == 0 {
			continue
		}
		// Uses of the fixed values carry a copy of the type.
		for _, b := range fn.Blocks {
			for i := range b.Instructions {
				ops := b.Instructions[i].Operands
				for j := range ops {
					if t, ok := fixed[ops[j].Value]; ok && ops[j].Kind == mir.OperandValue {
						ops[j].Type = t
					}
				}
			}
			ops := b.Terminator.Operands
			for j := range ops {
				if t, ok := fixed[ops[j].Value]; ok && ops[j].Kind == mir.OperandValue {
					ops[j].Type = t
				}
			}
		}
	}
}

func backendNote(backend string) string {
	switch backend {
	case "vm":
		return " on the VM (omnir)"
	case "c":
		return " on the C backend"
	}
	return ""
}
