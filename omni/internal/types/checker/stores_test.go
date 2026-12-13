package checker_test

import (
	"strings"
	"testing"
)

func TestStoresAreTypeChecked(t *testing.T) {
	prefix := "struct S { f:float n:int xs:array<long> }\nfunc mf(m:map<string,float>):int { return 0 }\nfunc ma(m:map<string,any>):int { return 0 }\n"
	wrap := func(body string) string {
		return prefix + "func main(): int {\n  " + body + "\n  return 0\n}\n"
	}
	ok := []string{
		"var s = S{f: 1, n: 2, xs: [1, 5000000000]}\n  s.f = 3\n  s.xs[0] = 4",
		"var m:map<string,array<float>> = {}\n  m[\"a\"] = [1, 2.5]",
		"let m:map<string,map<string,long>> = {\"a\": {\"b\": 1}}",
		"let r = mf({\"a\": 1})",
		"let m:map<string,string> = {\"a\": \"b\"}\n  let r = ma(m)",
		"var m:map<long,int> = {}\n  m[5000000000] = len(m)",
		"let m:map<char,int> = {}\n  let s = S{xs: [], n: m['a'], f: 2}",
		"let f:(array<int>, string) -> bool = |xs, s| len(xs) > 0 && s == \"a\"",
	}
	for _, body := range ok {
		if err := checkSource(t, wrap(body)); err != nil {
			t.Errorf("%q: unexpected error: %v", body, err)
		}
	}
	bad := map[string]string{
		"var xs:array<int> = [1]\n  xs[0] = 1.5":                         "cannot assign float to int",
		"var m:map<string,int> = {}\n  m[\"a\"] = \"b\"":                 "cannot assign string to int",
		"var s = S{f: 1, n: 2, xs: []}\n  s.n = \"x\"":                   "cannot assign string to int",
		"let m:map<string,int> = {\"a\": 1}\n  let r = mf(m)":            "argument 1 expects map<string, float>, got map<string, int>",
		"let f = |x| x + 1\n  let y = f(\"a\")":                          "argument 1 expects int, got string",
		"let m:map<string,map<string,int>> = {\"a\": {\"b\": \"c\"}}":    "cannot assign map<string, map<string, string>> to map<string, map<string, int>>",
		"let m:map<string,int> = {\"a\": 1}\n  for v in m { let w = v }": "cannot iterate over a map",
		"let s = S{f: 1}":                          "S literal has no value for n, xs",
		"let s = S{f: 1, n: 2, xs: [], f: 3}":      "field f is given twice",
		"let m:map<array<int>,int> = {}":           "array<int> cannot be a map key",
		"let m = {1.5: 2}":                         "float cannot be a map key",
		"var m:map<long,int> = {}\n  m[\"a\"] = 1": "map key expects long, got string",
		"let n = len(5)":                           "len expects an array, a map or a string, got int",
		"let t = \"a\\x00\"":                       "a string cannot contain a NUL character",
		"let t = \"a\\0${1}\"":                     "a string cannot contain a NUL character",
	}
	for body, want := range bad {
		err := checkSource(t, wrap(body))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: expected error containing %q, got %v", body, want, err)
		}
	}
}

func TestStructsHaveAFiniteSize(t *testing.T) {
	main := "\nfunc main(): int { return 0 }\n"
	for _, src := range []string{
		"struct Tree { kids:array<Tree> parent:map<string,Tree> }",
		"struct Node { next:*Node visit:(Node) -> Node }",
		"struct Box<T> { v:T }\nstruct X { b:Box<Box<int>> c:Box<X2> }\nstruct X2 { b:Box<int> }",
		"struct Pair<A,B> { a:A flipped:array<Pair<B,A>> }",
	} {
		if err := checkSource(t, src+main); err != nil {
			t.Errorf("%s: unexpected error: %v", src, err)
		}
	}
	for src, want := range map[string]string{
		"struct A { a:A }":                                 "struct A contains itself by value",
		"struct B { c:C }\nstruct C { b:B }":               "struct C contains itself by value",
		"struct N<T> { v:T next:N<T> }":                    "struct N contains itself by value",
		"struct Box<T> { v:T }\nstruct T1 { kid:Box<T1> }": "struct T1 contains itself by value",
		"struct Alias { v:Other }\ntype Other = Alias":     "struct Alias contains itself by value",
		"struct G<T> { v:T next:array<G<array<T>>> }":      "struct G needs ever larger instances of itself",
		"struct H<T> { v:T next:H<array<T>> }":             "struct H needs ever larger instances of itself",
	} {
		err := checkSource(t, src+main)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: expected %q, got %v", src, want, err)
		}
	}
}
