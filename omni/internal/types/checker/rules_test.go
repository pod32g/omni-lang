package checker

import (
	"fmt"
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/parser"
)

// TestRules checks statements, in a function that has the declarations below,
// against the rules of docs/spec/semantics.md. An empty want means they are
// valid; c is the extra error for programs that the C backend compiles.
func TestRules(t *testing.T) {
	const prelude = `import std
struct P { n:int }
enum E { A B }
func id<T>(x:T):T { return x }
struct Index<K> { m:map<K,int> }
type Table<K> = map<K,int>
func give(x:any) { }
func make<T>():array<T> { return [] }
func index<K>(k:K):map<K,int> { return {} }
func n():int { return 1 }
func main():int {
    let p = P{n: 1}
    let xs = [1, 2]
    let f = |x| x + n()
    `
	cases := []struct{ src, want, c string }{
		// Equality and order.
		{"p == p", "operator == is not defined on P", ""},
		{"xs == xs", "operator == is not defined on", ""},
		{"f == f", "operator == is not defined on", ""},
		{"E.A == E.B", "", ""},
		{`"a" < "b"`, "", ""},
		{"true < false", "operator < is not defined on bool", ""},
		{"E.A < E.B", "operator < is not defined on enum values", ""},
		{`std.assert.eq(1, 1, "m")`, "", ""},
		{`std.assert.eq(1, "x", "m")`, "type parameter T inferred as both int and string", ""},
		{`std.assert.eq(p, p, "m")`, "compares values with ==, which is not defined on P", ""},
		{"std.assert.eq(1, 1)", "expects 3 arguments, got 2", ""},
		{`std.assert.true(1, "m")`, "argument 1 expects bool, got int", ""},
		// Strings.
		{`"${p}"`, "P has no conversion to string", ""},
		{`"${xs}"`, "has no conversion to string", ""},
		{`"a" + "\0"`, "a string cannot contain a NUL character", ""},
		// Names.
		{"std.math.nope(1)", `undefined identifier "std.math.nope"`, ""},
		{"let a:Nope = 1", `unknown type "Nope"`, ""},
		{"let a:array<Nope> = []", `unknown type "Nope"`, ""},
		{"let a:Duration = 1", `unknown type "Duration"`, ""},
		{"io.println(1)", `undefined identifier "io"`, ""},
		// Values.
		{"let a:int? = null", "int? cannot hold null yet", ""},
		{"P{}", "P literal has no value for n", ""},
		{"let a:map<float,int> = {}", "float cannot be a map key", ""},
		{"for a:long = 0; a < (long)2; a++ { }", "", ""},
		{"for a:int = 0.5; a < 2; a++ { }", "cannot assign float to int", ""},
		// Type arguments.
		{`let a = Index<string>{m: {"k": 1}}`, "", ""},
		{"let a = Index<float>{m: {1.5: 1}}", "float cannot be a map key", ""},
		{"let a:Table<float> = {}", "float cannot be a map key", ""},
		{"index(1.5)", "float cannot be a map key", "the generic function index"},
		{"let a:array<int> = make()", "cannot infer the type parameter T of make", "the generic function make"},
		// What only the VM can do. An any that never changes is its value.
		{"let a:any = 1", "", ""},
		{"id(1)", "", "the generic function id is not supported by the C backend"},
		{"var a:any = 1", "", "is not supported by the C backend"},
		{"var a:int | string = 1", "", "is not supported by the C backend"},
		{"give(1)", "", "is not supported by the C backend"},
	}
	line := fmt.Sprintf("t.omni:%d:", strings.Count(prelude, "\n")+1)
	for _, tc := range cases {
		src := prelude + tc.src + "\n    return 0\n}\n"
		for _, target := range []Target{{}, {C: true}} {
			mod, err := parser.Parse("t.omni", src)
			if err != nil {
				t.Fatalf("%s: %v", tc.src, err)
			}
			want := tc.want
			if target.C && want == "" {
				want = tc.c
			}
			err = CheckFor(target, "t.omni", src, mod)
			// The prelude's generic function and any parameter are fine until used.
			switch {
			case want == "" && err != nil:
				t.Errorf("%s (C: %v): %v", tc.src, target.C, err)
			case want != "" && (err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), line)):
				t.Errorf("%s (C: %v): want %q at %s, got %v", tc.src, target.C, want, line, err)
			}
		}
	}
}
