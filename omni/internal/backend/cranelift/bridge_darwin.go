//go:build darwin
// +build darwin

package cranelift

import (
	"fmt"

	"github.com/omni-lang/omni/internal/mir"
)

// ErrUnavailable is returned on macOS, where the cgo bridge to the Rust
// Cranelift library is not built. (Earlier versions wrote a text placeholder
// file and reported success, which made the backend look functional.)
var ErrUnavailable = fmt.Errorf("the Cranelift backend is not available on macOS; use -backend c")

// CompileMIRJSON delegates MIR emission to the native Cranelift bridge.
func CompileMIRJSON(json string) error { return ErrUnavailable }

// CompileToObject compiles MIR to a native object file.
func CompileToObject(json string, outputPath string) error { return ErrUnavailable }

// CompileModuleToObject compiles a MIR module to a native object file.
func CompileModuleToObject(module *mir.Module, outputPath string) error { return ErrUnavailable }

// CompileToObjectWithOpt compiles MIR to a native object file with optimization level.
func CompileToObjectWithOpt(json string, outputPath string, optLevel string) error {
	return ErrUnavailable
}

// CompileModuleToObjectWithOpt compiles a MIR module to a native object file with optimization level.
func CompileModuleToObjectWithOpt(module *mir.Module, outputPath string, optLevel string) error {
	return ErrUnavailable
}
