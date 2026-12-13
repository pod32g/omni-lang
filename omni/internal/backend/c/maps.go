package cbackend

import (
	"fmt"
	"strings"

	"github.com/omni-lang/omni/internal/mir"
	"github.com/omni-lang/omni/internal/types"
)

// Maps are omni_map_t* handles. The runtime stores values as bytes of any
// size, so every value type works; int, float, bool and string have named
// functions (omni_map_put_string_int), which std and the runtime use too.

// extractMapTypes returns the key and value types of a map type.
func (g *CGenerator) extractMapTypes(mapType string) (keyType, valueType string) {
	keyType, valueType, _ = types.MapOf(mapType)
	return keyType, valueType
}

// mapKeyKind returns the runtime's name for a kind of key: string, int (any
// type whose values fit int32_t) or long, and "" for types that cannot be keys.
func mapKeyKind(keyType string) string {
	switch keyType {
	case "string", "long":
		return keyType
	case "int", "byte", "char", "bool":
		return "int"
	}
	return ""
}

// mapFunction returns the named runtime function for put or get, or "" if the
// types have none.
func mapFunction(verb, keyType, valueType string) string {
	if valueType == "double" {
		valueType = "float"
	}
	kind := mapKeyKind(keyType)
	switch valueType {
	case "int", "string", "float", "bool":
		if kind == "string" || kind == "int" {
			return "omni_map_" + verb + "_" + kind + "_" + valueType
		}
	}
	return ""
}

func (g *CGenerator) getMapPutFunction(keyType, valueType string) string {
	return mapFunction("put", keyType, valueType)
}

func (g *CGenerator) getMapGetFunction(keyType, valueType string) string {
	return mapFunction("get", keyType, valueType)
}

// emitMapStore emits m[key] = value.
func (g *CGenerator) emitMapStore(mapType, target, key string, value mir.Operand) {
	keyType, valueType := g.extractMapTypes(mapType)
	kind := mapKeyKind(keyType)
	v := g.getOperandValue(value)
	if put := g.getMapPutFunction(keyType, valueType); put != "" {
		g.output.WriteString(fmt.Sprintf("  %s(%s, %s, %s);\n", put, target, key, v))
		return
	}
	if kind == "" || valueType == "any" && kind == "long" {
		g.errors = append(g.errors, fmt.Sprintf("%s is not supported by the C backend", mapType))
		return
	}
	if valueType == "any" {
		g.output.WriteString(fmt.Sprintf("  omni_map_put_%s_any(%s, %s, %s, %s);\n", kind, target, key, g.anyValue(value), g.getOmniTypeConstant(g.operandType(value))))
		return
	}
	ct := g.mapType(valueType)
	g.output.WriteString(fmt.Sprintf("  omni_map_store_%s(%s, %s, (%s[]){%s}, sizeof(%s));\n", kind, target, key, ct, v, ct))
}

// emitMapLoad emits result = m[key]. A missing key reads as the zero value of
// the value type; if that has none, it is a panic (docs/spec/semantics.md 5b).
func (g *CGenerator) emitMapLoad(mapType, result, target, key string) {
	keyType, valueType := g.extractMapTypes(mapType)
	if get := g.getMapGetFunction(keyType, valueType); get != "" {
		g.output.WriteString(fmt.Sprintf("  %s = %s(%s, %s);\n", result, get, target, key))
		return
	}
	kind := mapKeyKind(keyType)
	if kind == "" || valueType == "any" {
		g.errors = append(g.errors, fmt.Sprintf("reading a %s is not supported by the C backend", mapType))
		return
	}
	missing := "omni_panic_map_key();"
	if zero, ok := g.zeroValue(valueType); ok {
		missing = fmt.Sprintf("%s = %s;", result, zero)
	}
	g.output.WriteString(fmt.Sprintf("  { void* found = omni_map_find_%s(%s, %s); if (found) %s = *(%s*)found; else %s }\n",
		kind, target, key, result, g.mapType(valueType), missing))
}

// zeroValue returns a C expression for the zero value of t: 0, "", false, an
// empty array or map, a struct of zero values. Functions have none, and so
// neither do structs that hold one.
func (g *CGenerator) zeroValue(t string) (string, bool) {
	if g.isValueStruct(t) {
		ct := valueStructCType(t)
		var fields []string
		for _, f := range g.valueStructs[types.Canonical(t)].Fields {
			zero, ok := g.zeroValue(f.Type)
			if !ok {
				return "", false
			}
			fields = append(fields, "."+cField(f.Name)+" = "+zero)
		}
		if len(fields) == 0 {
			return "(" + ct + "){0}", true
		}
		return "(" + ct + "){" + strings.Join(fields, ", ") + "}", true
	}
	switch ct := g.mapType(t); ct {
	case "const char*":
		return `""`, true
	case "int32_t", "int64_t", "uint8_t", "double":
		return "0", true
	case "omni_slice_t":
		return "(omni_slice_t){0}", true
	case "omni_map_t*":
		return "omni_map_create()", true
	case "omni_struct_t*":
		return "omni_struct_create()", true
	default:
		if strings.HasPrefix(t, "*") {
			return "(" + ct + ")0", true
		}
		return "", false
	}
}

// anyValue converts op to the void* of an any: the value itself where it fits
// a pointer, the address of a copy otherwise. OMNI_TYPE_* tells them apart.
func (g *CGenerator) anyValue(op mir.Operand) string {
	v := g.getOperandValue(op)
	switch ct := g.mapType(g.operandType(op)); {
	case v == "NULL" || strings.HasSuffix(ct, "*"):
		return "(void*)(" + v + ")"
	case ct == "int32_t" || ct == "int64_t" || ct == "uint8_t":
		return "(void*)(intptr_t)(" + v + ")"
	default:
		return fmt.Sprintf("omni_any_box((%s[]){%s}, sizeof(%s))", ct, v, ct)
	}
}
