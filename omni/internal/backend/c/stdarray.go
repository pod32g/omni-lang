package cbackend

import (
	"fmt"
	"strings"

	"github.com/omni-lang/omni/internal/mir"
)

// emitStdArrayCall lowers calls to the generic std.array functions to the
// slice helpers in omni_rt.h (std.array is generic, so its OmniLang bodies
// cannot be compiled once for all element types). Operand 0 is the callee.
// It reports whether the call was handled.
func (g *CGenerator) emitStdArrayCall(funcName string, inst *mir.Instruction) bool {
	args := inst.Operands[1:]
	if len(args) == 0 {
		return false
	}
	arr := func(i int) string { return g.getOperandValue(args[i]) }
	elemFallback := ""
	if len(args) > 1 {
		elemFallback = g.operandType(args[len(args)-1])
	}
	ct := g.arrayElemCType(args[0], elemFallback)
	// An array of one element: &(T){v} would initialise the first field of a
	// struct T, not the struct.
	ref := func(i int) string { return fmt.Sprintf("(%s[]){%s}", ct, g.getOperandValue(args[i])) }
	size := "sizeof(" + ct + ")"
	result := func(expr string) bool {
		if inst.ID == mir.InvalidValue || funcName == "std.array.fill" || funcName == "std.array.copy" {
			g.output.WriteString(fmt.Sprintf("  %s;\n", expr))
			return true
		}
		g.output.WriteString(fmt.Sprintf("  %s = %s;\n", g.getVariableName(inst.ID), expr))
		if funcName != "std.array.contains" && funcName != "std.array.index_of" {
			if t := g.operandType(args[0]); t != "" {
				g.valueTypes[inst.ID] = t
			}
		}
		return true
	}
	kind := "0"
	switch ct {
	case "const char*":
		kind = "1"
	case "double":
		kind = "2"
	}
	switch funcName {
	case "std.array.append":
		if len(args) == 2 {
			return result(fmt.Sprintf("omni_slice_insert(%s, (%s).len, %s, %s)", arr(0), arr(0), ref(1), size))
		}
	case "std.array.prepend":
		if len(args) == 2 {
			return result(fmt.Sprintf("omni_slice_insert(%s, 0, %s, %s)", arr(0), ref(1), size))
		}
	case "std.array.insert":
		if len(args) == 3 {
			return result(fmt.Sprintf("omni_slice_insert(%s, %s, %s, %s)", arr(0), arr(1), ref(2), size))
		}
	case "std.array.remove":
		if len(args) == 2 {
			return result(fmt.Sprintf("omni_slice_remove(%s, %s, %s)", arr(0), arr(1), size))
		}
	case "std.array.slice":
		if len(args) == 3 {
			return result(fmt.Sprintf("omni_slice_sub(%s, %s, %s, %s)", arr(0), arr(1), arr(2), size))
		}
	case "std.array.concat":
		if len(args) == 2 {
			return result(fmt.Sprintf("omni_slice_concat(%s, %s, %s)", arr(0), arr(1), size))
		}
	case "std.array.reverse":
		if len(args) == 1 {
			return result(fmt.Sprintf("omni_slice_reverse(%s, %s)", arr(0), size))
		}
	case "std.array.fill":
		if len(args) == 2 {
			return result(fmt.Sprintf("omni_slice_fill(%s, %s, %s)", arr(0), ref(1), size))
		}
	case "std.array.copy":
		if len(args) == 3 {
			return result(fmt.Sprintf("omni_slice_copy(%s, %s, %s, %s)", arr(0), arr(1), arr(2), size))
		}
	case "std.array.index_of":
		if len(args) == 2 {
			return result(fmt.Sprintf("omni_slice_index_of(%s, %s, %s, %s)", arr(0), ref(1), size, kind))
		}
	case "std.array.contains":
		if len(args) == 2 {
			return result(fmt.Sprintf("(omni_slice_index_of(%s, %s, %s, %s) >= 0)", arr(0), ref(1), size, kind))
		}
	}
	return false
}

// arrayConcatExpr lowers `a + b` on arrays.
func (g *CGenerator) arrayConcatExpr(inst *mir.Instruction, left, right string) (string, bool) {
	if len(inst.Operands) < 2 || !(g.isArrayOperand(inst.Operands[0]) || g.isArrayOperand(inst.Operands[1])) {
		return "", false
	}
	elem, _ := arrayElem(inst.Type)
	if e, ok := arrayElem(g.operandType(inst.Operands[1])); ok && (elem == "" || elem == inferTypePlaceholder || elem == "<infer>") {
		elem = e
	}
	if e, ok := arrayElem(g.operandType(inst.Operands[0])); ok && (elem == "" || elem == inferTypePlaceholder || elem == "<infer>") {
		elem = e
	}
	return fmt.Sprintf("omni_slice_concat(%s, %s, sizeof(%s))", left, right, g.elemCType(elem)), true
}

// stdRuntimeCalls maps std functions to runtime C functions called with the
// same arguments (docs/STDLIB.md).
var stdRuntimeCalls = map[string]string{
	"std.collections.size":    "omni_map_size",
	"std.collections.get":     "omni_map_get_string_int",
	"std.collections.set":     "omni_map_put_string_int",
	"std.collections.has":     "omni_map_contains_string",
	"std.collections.remove":  "omni_map_remove_string",
	"std.collections.clear":   "omni_map_clear",
	"std.collections.keys":    "omni_map_keys_sorted_string_int",
	"std.collections.values":  "omni_map_values_sorted_string_int",
	"std.collections.copy":    "omni_map_copy_string_int",
	"std.collections.merge":   "omni_map_merge_string_int",
	"std.os.args":             "omni_args_slice",
	"std.string.format_float": "omni_format_float",
}

// emitStdRuntimeCall lowers a call listed in stdRuntimeCalls.
func (g *CGenerator) emitStdRuntimeCall(funcName string, inst *mir.Instruction) bool {
	cfn, ok := stdRuntimeCalls[funcName]
	if !ok {
		return false
	}
	args := make([]string, 0, len(inst.Operands)-1)
	for _, op := range inst.Operands[1:] {
		args = append(args, g.getOperandValue(op))
	}
	call := fmt.Sprintf("%s(%s)", cfn, strings.Join(args, ", "))
	if inst.ID != mir.InvalidValue && inst.Type != "void" {
		g.output.WriteString(fmt.Sprintf("  %s = %s;\n", g.getVariableName(inst.ID), call))
	} else {
		g.output.WriteString(fmt.Sprintf("  %s;\n", call))
	}
	return true
}

// emitAssertEq lowers std.assert.eq(expected, actual, message) to the runtime
// function for the type being compared.
func (g *CGenerator) emitAssertEq(expected, actual, message mir.Operand) {
	t := g.operandType(expected)
	if t == "" || t == inferTypePlaceholder {
		t = g.operandType(actual)
	}
	helper := "omni_assert_eq_int"
	switch t {
	case "string":
		helper = "omni_assert_eq_string"
	case "float", "double":
		helper = "omni_assert_eq_float"
	}
	g.output.WriteString(fmt.Sprintf("  %s(%s, %s, %s);\n", helper,
		g.getOperandValue(expected), g.getOperandValue(actual), g.getOperandValue(message)))
}
