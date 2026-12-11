package builder

import (
	"reflect"
	"sort"
	"strings"

	"github.com/omni-lang/omni/internal/mir"
)

// resolveStruct finds the declaration of a struct type as written in the
// current function. Struct declarations merged from imported modules are
// registered under qualified names (std.time.Duration), while code inside
// that module refers to them unqualified (Duration), so the lookup tries, in
// order: the name itself, the name qualified with the function's module
// prefix, and the unique declared struct whose last segment matches. Generic
// instances (Box<int>) resolve to their declaration (Box).
func (fb *functionBuilder) resolveStruct(typ string) (mir.Struct, bool) {
	base := typ
	if i := strings.Index(typ, "<"); i > 0 {
		base = typ[:i]
	}
	if def, ok := fb.mb.structDefs[base]; ok {
		return def, true
	}
	if fb.modulePrefix != "" {
		if def, ok := fb.mb.structDefs[fb.modulePrefix+"."+base]; ok {
			return def, true
		}
	}
	if base == "" || strings.ContainsAny(base, " ()") {
		return mir.Struct{}, false
	}
	// Import merging registers a module's structs under each alias
	// (time.Duration, std.time.Duration): accept several matches when they
	// are the same declaration, and pick deterministically.
	var names []string
	for name := range fb.mb.structDefs {
		if strings.HasSuffix(name, "."+base) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for i, name := range names {
		if !reflect.DeepEqual(fb.mb.structDefs[name].Fields, fb.mb.structDefs[names[0]].Fields) {
			return mir.Struct{}, false
		}
		if i == len(names)-1 {
			return fb.mb.structDefs[names[0]], true
		}
	}
	return mir.Struct{}, false
}

// fieldType returns the declared type of field in the struct type typ, with
// the type arguments of a generic instance substituted (Box<int>.value: int).
func (fb *functionBuilder) fieldType(typ, field string) (string, bool) {
	def, ok := fb.resolveStruct(typ)
	if !ok {
		return "", false
	}
	for _, f := range def.Fields {
		if f.Name != field {
			continue
		}
		ft := f.Type
		if len(def.TypeParams) > 0 {
			if i := strings.Index(typ, "<"); i > 0 && strings.HasSuffix(typ, ">") {
				args := splitGenericArgs(typ[i+1 : len(typ)-1])
				if len(args) == len(def.TypeParams) {
					for k, p := range def.TypeParams {
						if ft == p {
							ft = args[k]
						}
					}
				}
			}
		}
		return ft, true
	}
	return "", false
}

// isStructType reports whether typ names a declared struct.
func (fb *functionBuilder) isStructType(typ string) bool {
	_, ok := fb.resolveStruct(typ)
	return ok
}
