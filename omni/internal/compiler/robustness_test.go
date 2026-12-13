package compiler

import (
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/types/checker"
)

// The last line of defense: an unexpected frontend panic becomes an
// "internal compiler error" diagnostic instead of crashing omnic.
func TestRunFrontendSafeReportsInternalCompilerError(t *testing.T) {
	_, err := runFrontendSafe("ice.omni", "func main(): int { return 0 }", checker.Target{}, func(*ast.Module) error {
		panic("boom")
	})
	if err == nil || !strings.Contains(err.Error(), "ice.omni: internal compiler error: boom") {
		t.Fatalf("expected internal compiler error, got %v", err)
	}
}

// Adversarial inputs must go through the whole frontend (parse, check, MIR
// build, verify) and come back as diagnostics.
func TestFrontendAdversarialInputs(t *testing.T) {
	r := strings.Repeat
	cases := map[string]string{
		"deep_parens":     "func main(): int { let x = " + r("(", 200000) + "1" + r(")", 200000) + "\n return 0 }",
		"deep_blocks":     "func main(): int " + r("{", 200000) + r("}", 200000),
		"long_chain":      "func main(): int { let x = 1" + r(" + 1", 200000) + "\n return 0 }",
		"unicode_digit":   "func main(): int { let x = ٣\n return 0 }",
		"recursive_alias": "type t = g | t\nfunc main(): int { let x: t = 2\n return 0 }",
		"garbage":         r(") ] , ; @ ", 50000),
		"many_errors":     "func main(): int {\n" + r("  let y = nope + 1\n", 20000) + "  return 0\n}\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := runFrontend("adv.omni", src, checker.Target{}, stripImports)
			if err == nil {
				t.Fatal("expected a diagnostic")
			}
			msg := err.Error()
			if !strings.Contains(msg, "adv.omni:") {
				t.Fatalf("diagnostic lacks a position: %.300s", msg)
			}
			if len(msg) > 200000 {
				t.Fatalf("diagnostic output too large: %d bytes", len(msg))
			}
		})
	}
}
