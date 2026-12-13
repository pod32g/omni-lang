package compiler

import (
	"testing"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/testutil/fuzzseeds"
	"github.com/omni-lang/omni/internal/types/checker"
)

// stripImports removes all imports so the frontend fuzzer never touches the
// filesystem through the module loaders.
func stripImports(mod *ast.Module) error {
	mod.Imports = nil
	decls := mod.Decls[:0]
	for _, d := range mod.Decls {
		if _, ok := d.(*ast.ImportDecl); !ok {
			decls = append(decls, d)
		}
	}
	mod.Decls = decls
	return nil
}

// FuzzFrontend runs parse -> check -> MIR build -> verify on arbitrary input.
// Any panic or hang is a bug: malformed programs must produce diagnostics.
// It calls runFrontend (not runFrontendSafe) so panics are not masked.
func FuzzFrontend(f *testing.F) {
	for _, s := range fuzzseeds.OmniSources() {
		f.Add(s)
	}
	for _, s := range fuzzseeds.Malformed() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > 32<<10 {
			t.Skip("input too long")
		}
		_, _ = runFrontend("fuzz.omni", input, checker.Target{}, stripImports)
	})
}
