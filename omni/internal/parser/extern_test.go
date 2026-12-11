package parser

import (
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/ast"
)

func TestParseExternFunc(t *testing.T) {
	mod, err := Parse("x.omni", "extern func outb(port:int, value:int)\nextern func inb(port:int):int\nfunc main():int { return inb(1) }")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var externs []*ast.FuncDecl
	for _, d := range mod.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.IsExtern {
			externs = append(externs, fn)
		}
	}
	if len(externs) != 2 {
		t.Fatalf("got %d extern decls, want 2", len(externs))
	}
	if externs[0].Name != "outb" || len(externs[0].Params) != 2 || externs[0].Return != nil || externs[0].Body != nil {
		t.Errorf("outb parsed incorrectly: %+v", externs[0])
	}
	if externs[1].Return == nil || externs[1].Return.Name != "int" {
		t.Errorf("inb return type not parsed")
	}
}

func TestParseExternFuncErrors(t *testing.T) {
	cases := map[string]string{
		"extern func f():int { return 1 }": "cannot have a body",
		"extern func f():int => 1":         "cannot have a body",
		"extern async func f():int":        "cannot be async",
		"extern func f<T>(x:T):T":          "cannot be generic",
		"extern let x:int = 1":             "FUNC",
	}
	for src, want := range cases {
		_, err := Parse("x.omni", src)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want error containing %q", src, err, want)
		}
	}
}
