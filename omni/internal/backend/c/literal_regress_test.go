package cbackend

import (
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/mir/builder"
	"github.com/omni-lang/omni/internal/parser"
	"github.com/omni-lang/omni/internal/types/checker"
)

// Regression (validation finding V12): a regex pass over the generated C
// rewrote "x / 2" to "x >> 1" and "x * 2" to "x << 1", including inside
// string literals.
func TestStringLiteralsAreNotRewritten(t *testing.T) {
	src := "func f():string {\n  return \"a / 2 b * 4 c / 8\"\n}\nfunc main():int {\n  return 0\n}\n"
	mod, err := parser.Parse("t.omni", src)
	if err != nil {
		t.Fatal(err)
	}
	if err := checker.Check("t.omni", src, mod); err != nil {
		t.Fatal(err)
	}
	m, err := builder.BuildModule(mod)
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{"0", "1", "2", "3", "s"} {
		code, err := GenerateCOptimized(m, opt)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(code, `"a / 2 b * 4 c / 8"`) {
			t.Errorf("opt %s: string literal was rewritten", opt)
		}
	}
}
