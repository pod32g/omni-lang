package vm

import (
	"fmt"

	"github.com/omni-lang/omni/internal/mir"
)

// pointerOps are the typed pointer operations (docs/spec/mir.md section 5c).
// The VM has no addressable memory, so programs using them are rejected
// before anything runs.
var pointerOps = map[string]bool{
	"ptr.load": true, "ptr.store": true, "ptr.add": true, "ptr.field": true,
	"global.addr": true, "sizeof": true,
}

// checkSupported reports the first use of a feature the VM cannot run.
func checkSupported(mod *mir.Module) error {
	for _, g := range mod.Globals {
		if len(g.Type) > 1 && g.Type[0] == '*' {
			return fmt.Errorf("vm: pointers are not supported by the VM backend (global %s has type %s); use the C backend (-backend c) or a freestanding target", g.Name, g.Type)
		}
	}
	for _, fn := range mod.Functions {
		for _, b := range fn.Blocks {
			for _, inst := range b.Instructions {
				if pointerOps[inst.Op] {
					return fmt.Errorf("vm: pointers are not supported by the VM backend (%s in function %s); use the C backend (-backend c) or a freestanding target", inst.Op, fn.Name)
				}
			}
		}
	}
	return nil
}
