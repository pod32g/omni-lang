package parser

import "testing"

func TestNestedGenericStructLiteralTypeArgs(t *testing.T) {
	decls := "struct Box<T> { v: T }"
	cases := []struct{ expr, want string }{
		{"Box<int>{v: 1}", "(struct Box 1)"},
		{"Box<array<int>>{v: [1]}", "(struct Box 1)"},
		{"Box<map<string, array<int>>>{v: {}}", "(struct Box 1)"},
		{"Box<Box<int> >{v: Box<int>{v: 1}}", "(struct Box 1)"},
		{"a < b >> c", "(< a (>> b c))"},
		{"8 >> 2", "(>> 8 2)"},
	}
	for _, tc := range cases {
		if got := parseLetValue(t, decls, tc.expr); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.expr, got, tc.want)
		}
	}
	// A shift after a nested generic closed by `>>` must stay a shift (the
	// generic depth used to stay raised and split it into `> >`).
	for _, src := range []string{
		"func main() { let x: array<array<int>> = []\n let y = 8 >> 2 }",
		"func f(a: array<array<int>>) { let y = 8 >> 2 }",
		"struct Box<T> { v: T }\nfunc main() { let b = Box<array<int>>{v: [1]}\n let y = 8 >> 2 }",
	} {
		if _, err := Parse("g.omni", src); err != nil {
			t.Errorf("%q: %v", src, err)
		}
	}
}
