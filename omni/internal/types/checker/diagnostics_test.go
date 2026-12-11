package checker_test

import (
	"strings"
	"testing"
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
