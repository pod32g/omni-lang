package passes

import (
	"fmt"
	"strings"

	"github.com/omni-lang/omni/internal/mir"
)

// verifyPointerOps checks the types of the typed pointer operations
// (docs/spec/mir.md section 5c) against the types of their operands:
//
//	ptr.load.T %p        p : *T
//	ptr.store.T %p, %v   p : *T, v : T, no result
//	ptr.add.*T %p, %n    p : *T, n : int or long
//	ptr.field.*F %p, f   p : *S, S a struct whose field f has type F
//	sizeof.long T
func verifyPointerOps(mod *mir.Module, fn *mir.Function) error {
	if fn.Extern {
		return nil
	}
	types := map[mir.ValueID]string{}
	for _, p := range fn.Params {
		types[p.ID] = p.Type
	}
	for _, b := range fn.Blocks {
		for _, inst := range b.Instructions {
			if inst.ID != mir.InvalidValue {
				types[inst.ID] = inst.Type
			}
		}
	}
	pointer := func(op mir.Operand) (string, string, bool) {
		t := types[op.Value]
		if strings.HasPrefix(t, "*") && len(t) > 1 {
			return t, t[1:], true
		}
		return t, "", false
	}
	for _, b := range fn.Blocks {
		for i, inst := range b.Instructions {
			var err error
			switch inst.Op {
			case "ptr.load", "ptr.store", "ptr.add", "ptr.field":
				pt, elem, ok := pointer(inst.Operands[0])
				if !ok {
					err = fmt.Errorf("%s of non-pointer %s (type %s)", inst.Op, inst.Operands[0].Value, pt)
					break
				}
				switch inst.Op {
				case "ptr.load":
					if inst.ID == mir.InvalidValue || inst.Type != elem {
						err = fmt.Errorf("ptr.load.%s through %s", inst.Type, pt)
					}
				case "ptr.store":
					vt := types[inst.Operands[1].Value]
					if inst.Operands[1].Kind != mir.OperandValue {
						vt = inst.Operands[1].Type
					}
					if inst.ID != mir.InvalidValue {
						err = fmt.Errorf("ptr.store has no result")
					} else if inst.Type != elem || vt != elem {
						err = fmt.Errorf("ptr.store.%s of a %s through %s", inst.Type, vt, pt)
					}
				case "ptr.add":
					nt := types[inst.Operands[1].Value]
					if inst.Type != pt {
						err = fmt.Errorf("ptr.add.%s of %s", inst.Type, pt)
					} else if inst.Operands[1].Kind != mir.OperandValue || (nt != "int" && nt != "long") {
						err = fmt.Errorf("ptr.add offset must be an int or long value, got %s", nt)
					}
				case "ptr.field":
					st, found := mod.FindStruct(elem)
					if !found {
						err = fmt.Errorf("ptr.field through %s, which does not point to a struct", pt)
						break
					}
					field := inst.Operands[1].Literal
					ft := ""
					for _, f := range st.Fields {
						if f.Name == field {
							ft = f.Type
						}
					}
					if ft == "" {
						err = fmt.Errorf("ptr.field: struct %s has no field %q", elem, field)
					} else if inst.Type != "*"+ft {
						err = fmt.Errorf("ptr.field.%s of field %s.%s with type %s", inst.Type, elem, field, ft)
					}
				}
			case "sizeof":
				if inst.Type != "long" {
					err = fmt.Errorf("sizeof has type long, got %s", inst.Type)
				}
			}
			if err != nil {
				return fmt.Errorf("mir verifier: block %s in function %s, instruction %d: %w", b.Name, fn.Name, i, err)
			}
		}
	}
	return nil
}
