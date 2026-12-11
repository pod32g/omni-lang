package compiler

import (
	"fmt"
	"path/filepath"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/mir/builder"
	"github.com/omni-lang/omni/internal/parser"
	"github.com/omni-lang/omni/internal/types/checker"
)

// Analyze runs the frontend on in-memory source for editor tooling: parse,
// import merging (local imports resolve relative to path's directory, std
// as for omnic), type checking and MIR lowering, with the same panic guard as
// the compiler. It returns nil or the diagnostics as an error (typically an
// errors.Join of lexer.Diagnostic values). Files importing core.* modules are
// analysed as freestanding programs.
func Analyze(path, src string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%s: internal compiler error: %v", path, r)
		}
	}()
	mod, err := parser.Parse(path, src)
	if err != nil {
		return err
	}
	if err := processCoreImports(mod, importsCore(mod)); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := MergeImportedModules(mod, filepath.Dir(path), false, "c"); err != nil {
		return err
	}
	if err := checker.Check(path, src, mod); err != nil {
		return err
	}
	_, err = builder.BuildModule(mod)
	return err
}

func importsCore(mod *ast.Module) bool {
	imports := append([]*ast.ImportDecl{}, mod.Imports...)
	for _, d := range mod.Decls {
		if imp, ok := d.(*ast.ImportDecl); ok {
			imports = append(imports, imp)
		}
	}
	for _, imp := range imports {
		if len(imp.Path) > 0 && imp.Path[0] == "core" {
			return true
		}
	}
	return false
}
