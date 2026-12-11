package compiler

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/backend/cfree"
	"github.com/omni-lang/omni/internal/lexer"
	"github.com/omni-lang/omni/internal/mir"
	"github.com/omni-lang/omni/internal/target"
)

// processCoreImports handles `import core.<module>`. core modules are provided
// by the compiler itself (no source files) and only exist for freestanding
// targets. Each import adds intrinsic extern declarations named
// <alias>.<function>; invalid core imports are removed and reported.
func processCoreImports(mod *ast.Module, freestanding bool) error {
	var errs []string
	keepImport := func(imp *ast.ImportDecl) bool {
		if len(imp.Path) == 0 || imp.Path[0] != "core" {
			return true
		}
		qualified := strings.Join(imp.Path, ".")
		if !freestanding {
			errs = append(errs, fmt.Sprintf("%s: import %s: core modules are only available for freestanding targets (use -target x86_64-unknown-none or -freestanding)", posString(imp.Span()), qualified))
			return false
		}
		if qualified != "core.mem" {
			errs = append(errs, fmt.Sprintf("%s: import %s: unknown core module (available: core.mem)", posString(imp.Span()), qualified))
			return false
		}
		alias := imp.Alias
		if alias == "" {
			alias = imp.Path[len(imp.Path)-1]
		}
		sigs := cfree.IntrinsicSignatures()
		names := make([]string, 0, len(sigs))
		for name := range sigs {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			sig := sigs[name]
			decl := &ast.FuncDecl{SpanInfo: imp.Span(), Name: alias + "." + name, IsExtern: true}
			for i, p := range sig.Params {
				decl.Params = append(decl.Params, ast.Param{Name: fmt.Sprintf("a%d", i), Type: &ast.TypeExpr{Name: p, SpanInfo: imp.Span()}, Span: imp.Span()})
			}
			if sig.Ret != "void" {
				decl.Return = &ast.TypeExpr{Name: sig.Ret, SpanInfo: imp.Span()}
			}
			mod.Decls = append(mod.Decls, decl)
		}
		// Keep the import so the checker binds the alias as a module name;
		// MergeImportedModules skips core imports.
		return true
	}

	imports := mod.Imports[:0]
	for _, imp := range mod.Imports {
		if keepImport(imp) {
			imports = append(imports, imp)
		}
	}
	mod.Imports = imports
	decls := make([]ast.Decl, 0, len(mod.Decls))
	for _, d := range mod.Decls {
		if imp, ok := d.(*ast.ImportDecl); ok && !keepImport(imp) {
			continue
		}
		decls = append(decls, d)
	}
	mod.Decls = decls

	if freestanding {
		for _, imp := range allImports(mod) {
			if len(imp.Path) > 0 && imp.Path[0] == "std" {
				errs = append(errs, fmt.Sprintf("%s: import %s: the standard library requires an operating system and is not available on freestanding targets", posString(imp.Span()), strings.Join(imp.Path, ".")))
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "\n"))
	}
	return nil
}

func allImports(mod *ast.Module) []*ast.ImportDecl {
	out := append([]*ast.ImportDecl{}, mod.Imports...)
	for _, d := range mod.Decls {
		if imp, ok := d.(*ast.ImportDecl); ok {
			out = append(out, imp)
		}
	}
	return out
}

func posString(span lexer.Span) string {
	return fmt.Sprintf("%d:%d", span.Start.Line, span.Start.Column)
}

// freestandingCC returns the C compiler used for freestanding targets. Clang
// is required because it can target bare-metal ELF from any host.
func freestandingCC() (string, error) {
	if cc := os.Getenv("OMNI_CC"); cc != "" {
		return cc, nil
	}
	if path, err := exec.LookPath("clang"); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("freestanding targets require clang (not found in PATH); install clang or set OMNI_CC to a clang binary")
}

// FreestandingCFlags returns the flags used to compile generated C for t.
func FreestandingCFlags(t target.Target, optLevel string, debug bool) []string {
	flags := []string{
		"-target", t.ClangTriple(),
		"-std=c11",
		"-ffreestanding", "-fno-builtin", "-nostdlib",
		"-fno-stack-protector", "-fno-pic",
		"-fno-asynchronous-unwind-tables", "-fno-unwind-tables",
		"-fwrapv",
		// Pointers may reinterpret memory (*int over bytes written as
		// *long, as kernels do); see docs/freestanding.md.
		"-fno-strict-aliasing",
		"-mgeneral-regs-only",
		"-Wall", "-Wno-unused-variable", "-Wno-unused-but-set-variable", "-Wno-unused-label",
		"-Werror=implicit-function-declaration",
	}
	if t.Arch == "x86_64" {
		flags = append(flags, "-mno-red-zone")
	}
	flags = append(flags, cOptFlag(optLevel))
	if debug {
		flags = append(flags, "-g")
	}
	return flags
}

func cOptFlag(optLevel string) string {
	switch optLevel {
	case "1", "O1":
		return "-O1"
	case "2", "O2":
		return "-O2"
	case "3", "O3":
		return "-O3"
	case "s", "Os":
		return "-Os"
	}
	return "-O0"
}

// compileFreestanding lowers MIR with the freestanding C emitter and, for
// emit=obj/asm, compiles it with clang for the target.
func compileFreestanding(cfg Config, t target.Target, emit string, mod *mir.Module) error {
	code, err := cfree.Generate(mod)
	if err != nil {
		return err
	}
	output := cfg.OutputPath
	if output == "" {
		output = defaultOutputPath(cfg.InputPath, emit)
	}
	if err := ensureDir(output); err != nil {
		return err
	}
	if emit == "c" {
		return os.WriteFile(output, []byte(code), 0o644)
	}

	cc, err := freestandingCC()
	if err != nil {
		return err
	}
	tmpDir, err := os.MkdirTemp("", "omnic-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)
	cPath := filepath.Join(tmpDir, strings.TrimSuffix(filepath.Base(cfg.InputPath), filepath.Ext(cfg.InputPath))+".c")
	if err := os.WriteFile(cPath, []byte(code), 0o600); err != nil {
		return err
	}
	args := FreestandingCFlags(t, cfg.OptLevel, cfg.DebugInfo)
	if emit == "asm" {
		args = append(args, "-S")
	} else {
		args = append(args, "-c")
	}
	args = append(args, cPath, "-o", output)
	cmd := exec.Command(cc, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("C compilation for %s failed (%s): %w\n%s", t, cc, err, stderr.String())
	}
	return nil
}
