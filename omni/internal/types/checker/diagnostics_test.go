package checker_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/lexer"
	"github.com/omni-lang/omni/internal/parser"
	"github.com/omni-lang/omni/internal/testutil/fuzzseeds"
	"github.com/omni-lang/omni/internal/types/checker"
)

func TestUndefinedIdentifierSuggestsCloseName(t *testing.T) {
	src := `func compute(value: int): int {
  return value * 2
}
func main(): int {
  let counter = 1
  let a = countr + 1
  let b = compte(counter)
  let c = zzzzzzzz
  return 0
}
`
	err := checkSource(t, src)
	if err == nil {
		t.Fatal("expected errors")
	}
	msg := err.Error()
	for _, want := range []string{
		`test.omni:6:11: error: undefined identifier "countr"`,
		`did you mean "counter"?`,
		`did you mean "compute"?`,
		`undefined identifier "zzzzzzzz"`,
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in:\n%s", want, msg)
		}
	}
	if strings.Count(msg, "did you mean") != 2 {
		t.Errorf("expected exactly 2 suggestions in:\n%s", msg)
	}
}

func TestCheckerCapsDiagnostics(t *testing.T) {
	src := "func main(): int {\n" + strings.Repeat("  let y = nope + 1\n", 5000) + "  return 0\n}\n"
	err := checkSource(t, src)
	if err == nil {
		t.Fatal("expected errors")
	}
	msg := err.Error()
	// 100 diagnostics plus the note, each with a file:line:col header.
	if n := strings.Count(msg, "test.omni:"); n != 101 {
		t.Errorf("expected 101 diagnostics, got %d", n)
	}
	if !strings.Contains(msg, "too many errors; stopped after 100") {
		t.Errorf("missing too-many-errors note")
	}
}

// Regression: checking a call checked its callee's target twice, so
// `mem.load32(1)` with `mem` undefined reported the error twice, and an
// unknown array method was reported by both the member and the call check.
func TestNoDuplicateDiagnostics(t *testing.T) {
	single := map[string]string{
		"let a = mem.load32(1)":     `undefined identifier "mem"`,
		"let a = [1, 2].zzlen()":    `has no method "zzlen"`,
		"std.io.println(nope.f(1))": `undefined identifier "nope"`,
	}
	for body, want := range single {
		err := checkSource(t, "import std\nfunc main(): int {\n  "+body+"\n  return 0\n}\n")
		if err == nil || strings.Count(err.Error(), want) != 1 {
			t.Errorf("%q: expected exactly one %q, got %v", body, want, err)
		}
	}

	// No input may produce the same diagnostic (position and message) twice:
	// check every repository program and error-inducing mutations of it.
	mutations := []struct{ old, new string }{
		{"", ""},
		{"return ", "return mem + "},
		{"(", "(mem, "},
		{"= ", "= mem.x + "},
		{"if ", "if mem.f(q) == "},
		{"+ ", "+ \"s\" + true + "},
		{".", ".zz"},
		{"[", "[mem]["},
		{": int", ": string"},
	}
	for _, src := range fuzzseeds.OmniSources() {
		for _, m := range mutations {
			mutated := strings.Replace(src, m.old, m.new, 5)
			mod, err := parser.Parse("d.omni", mutated)
			if err != nil {
				continue
			}
			mod.Imports = nil
			decls := mod.Decls[:0]
			for _, d := range mod.Decls {
				if _, isImport := d.(*ast.ImportDecl); !isImport {
					decls = append(decls, d)
				}
			}
			mod.Decls = decls
			err = checker.Check("d.omni", mutated, mod)
			if err == nil {
				continue
			}
			seen := map[string]bool{}
			for _, e := range err.(interface{ Unwrap() []error }).Unwrap() {
				d, ok := e.(lexer.Diagnostic)
				if !ok {
					continue
				}
				key := fmt.Sprintf("%d:%d: %s", d.Span.Start.Line, d.Span.Start.Column, d.Message)
				if seen[key] {
					t.Fatalf("duplicate diagnostic %s for:\n%s", key, mutated)
				}
				seen[key] = true
			}
		}
	}
}
