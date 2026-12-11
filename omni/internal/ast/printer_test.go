package ast_test

import (
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/parser"
)

// Regression (found by FuzzFormat): map literal entries were printed sorted
// by column, so a multi-line map printed in a different order than the same
// map on one line.
func TestPrintMapEntriesInSourceOrder(t *testing.T) {
	print := func(src string) string {
		mod, err := parser.Parse("m.omni", src)
		if err != nil {
			t.Fatal(err)
		}
		return ast.Print(mod)
	}
	oneLine := print(`let m = {"a": 1, "bb": 2, "c": 3}`)
	multiLine := print("let m = {\"a\": 1,\n    \"bb\": 2,\n\"c\": 3}")
	if oneLine != multiLine {
		t.Fatalf("layout changed the printed AST:\n%s\n%s", oneLine, multiLine)
	}
	if a, b, c := strings.Index(oneLine, `"a"`), strings.Index(oneLine, `"bb"`), strings.Index(oneLine, `"c"`); !(a < b && b < c) {
		t.Fatalf("entries not in source order:\n%s", oneLine)
	}
}
