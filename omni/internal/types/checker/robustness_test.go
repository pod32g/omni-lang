package checker_test

import (
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/parser"
	"github.com/omni-lang/omni/internal/types/checker"
)

func checkSource(t *testing.T, src string) error {
	t.Helper()
	mod, err := parser.Parse("test.omni", src)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	return checker.Check("test.omni", src, mod)
}

func TestIntegerLiteralRange(t *testing.T) {
	cases := []struct {
		expr string
		want string // "" means no error
	}{
		{"0", ""},
		{"2147483647", ""},
		{"-2147483648", ""},
		{"2_147_483_647", ""},
		{"0x7FFFFFFF", ""},
		{"-0x80000000", ""},
		{"0b1111111111111111111111111111111", ""},
		{"0123", ""}, // decimal, not octal
		{"2147483648", "integer literal 2147483648 overflows int"},
		{"-2147483649", "integer literal -2147483649 overflows int"},
		{"0x80000000", "integer literal 0x80000000 overflows int"},
		{"0b11111111111111111111111111111111", "overflows int"},
		{"99999999999999999999999", "integer literal 99999999999999999999999 overflows 64-bit integer"},
		{"0xFFFFFFFFFFFFFFFFFF", "overflows 64-bit integer"},
		{"(long) 3000000000", ""},
		{"(long) 9223372036854775807", ""},
		{"(long) -9223372036854775808", ""},
		{"(double) 1_000_000_000_000", ""},
		{"(long) 9223372036854775808", "integer literal 9223372036854775808 overflows long"},
		{"(int) 3000000000", "overflows int"},
		{"1 + 2147483648", "overflows int"},
		{"1.7976931348623157e308", ""},
		{"1e-999", ""},
		{"1e999", "float literal 1e999 overflows 64-bit float"},
	}
	for _, tc := range cases {
		src := "func main(): int {\n  let x = " + tc.expr + "\n  return 0\n}\n"
		err := checkSource(t, src)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: unexpected error: %v", tc.expr, err)
		case tc.want != "" && err == nil:
			t.Errorf("%s: expected error containing %q", tc.expr, tc.want)
		case tc.want != "" && !strings.Contains(err.Error(), tc.want):
			t.Errorf("%s: expected error containing %q, got %v", tc.expr, tc.want, err)
		case tc.want != "" && !strings.Contains(err.Error(), "test.omni:2:"):
			t.Errorf("%s: error lacks source position: %v", tc.expr, err)
		}
	}
}

// Regression (found by FuzzFrontend): a type alias referring to itself made
// alias resolution in typesEqual/isTypeInUnion recurse until the goroutine
// stack overflowed (fatal). Corpus: internal/compiler/testdata/fuzz/FuzzFrontend/recursive_type_alias.
func TestRecursiveTypeAliasIsAnError(t *testing.T) {
	cases := []string{
		"type t = g | t\nfunc main(): int {\n  let x: t = 2\n  return 0\n}\n",
		"type t = int | t\nfunc main(): int {\n  let x: t = 2\n  return 0\n}\n",
		"type a = int | b\ntype b = string | a\nfunc main(): int {\n  let x: b = 2\n  return 0\n}\n",
		"type t = []t\nfunc main(): int {\n  let x: t = 2\n  return 0\n}\n",
	}
	for _, src := range cases {
		err := checkSource(t, src)
		if err == nil || !strings.Contains(err.Error(), "invalid recursive type alias") {
			t.Errorf("%q: expected recursive alias error, got %v", src, err)
		}
	}
	// Non-recursive aliases referring to other aliases still work.
	ok := "type ID = int\ntype Key = ID | string\nfunc main(): int {\n  let k: Key = 1\n  return 0\n}\n"
	if err := checkSource(t, ok); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}
