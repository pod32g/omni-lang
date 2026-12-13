package types

import (
	"reflect"
	"testing"
)

func TestTypeStringTypeArgs(t *testing.T) {
	cases := []struct {
		in   string
		base string
		args []string
	}{
		{"int", "int", nil},
		{"array<int>", "array", []string{"int"}},
		{"map<string, map<int,array<Box<int,string>>>>", "map", []string{"string", "map<int,array<Box<int,string>>>"}},
		{"map<string,(int, int) -> int>", "map", []string{"string", "(int, int) -> int"}},
		{"(array<int>) -> array<int>", "(array<int>) -> array<int>", nil},
		{"*Box<int>", "*Box<int>", nil},
		{"<infer>", "<infer>", nil},
	}
	for _, c := range cases {
		base, args, ok := Generic(c.in)
		if base != c.base || !reflect.DeepEqual(args, c.args) || ok != (c.args != nil) {
			t.Errorf("Generic(%q) = %q, %q, %v", c.in, base, args, ok)
		}
	}
}

func TestTypeStringFuncType(t *testing.T) {
	cases := []struct {
		in     string
		params []string
		result string
	}{
		{"() -> int", nil, "int"},
		{"(int, map<string,int>) -> array<int>", []string{"int", "map<string,int>"}, "array<int>"},
		{"((int) -> int, int) -> (int) -> int", []string{"(int) -> int", "int"}, "(int) -> int"},
	}
	for _, c := range cases {
		params, result, ok := Func(c.in)
		if !ok || result != c.result || !reflect.DeepEqual(params, c.params) {
			t.Errorf("Func(%q) = %q, %q, %v", c.in, params, result, ok)
		}
		if got := FormatFunc(params, result); got != c.in {
			t.Errorf("FormatFunc(Func(%q)) = %q", c.in, got)
		}
	}
	for _, in := range []string{"int", "array<(int) -> int>", "(int)"} {
		if _, _, ok := Func(in); ok {
			t.Errorf("Func(%q) is a function type", in)
		}
	}
}

func TestTypeStringCanonicalType(t *testing.T) {
	for in, want := range map[string]string{
		"[]<int>":                       "array<int>",
		"map<string, []<map<int, T>>>":  "map<string,array<map<int,T>>>",
		"( []<int>,int ) -> []<string>": "(array<int>, int) -> array<string>",
		"*Pair<int, string>":            "*Pair<int,string>",
		"string|[]<int>":                "string | array<int>",
		"[]<int>?":                      "array<int>?",
		"<infer>":                       "<infer>",
		"":                              "",
	} {
		if got := Canonical(in); got != want {
			t.Errorf("Canonical(%q) = %q, want %q", in, got, want)
		}
		if again := Canonical(want); again != want {
			t.Errorf("Canonical(%q) = %q is not a fixed point", want, again)
		}
	}
	if got := Substitute("map<K,array<(V) -> K>>", []string{"K", "V"}, []string{"V", "int"}); got != "map<V,array<(int) -> V>>" {
		t.Errorf("Substitute = %q", got)
	}
}
