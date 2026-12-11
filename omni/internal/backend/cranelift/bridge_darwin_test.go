//go:build darwin
// +build darwin

package cranelift

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/omni-lang/omni/internal/mir"
)

// On macOS the bridge is unavailable: every entry point must fail and must not
// leave a file behind that could be mistaken for an object file.
func TestDarwinBridgeReportsUnavailable(t *testing.T) {
	out := filepath.Join(t.TempDir(), "x.o")
	mod := &mir.Module{}
	checks := map[string]error{
		"CompileMIRJSON":               CompileMIRJSON(`{"functions":[]}`),
		"CompileToObject":              CompileToObject(`{"functions":[]}`, out),
		"CompileModuleToObject":        CompileModuleToObject(mod, out),
		"CompileToObjectWithOpt":       CompileToObjectWithOpt(`{"functions":[]}`, out, "O2"),
		"CompileModuleToObjectWithOpt": CompileModuleToObjectWithOpt(mod, out, "O2"),
	}
	for name, err := range checks {
		if !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: got %v, want ErrUnavailable", name, err)
		}
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("an output file was created")
	}
}
