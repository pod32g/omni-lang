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
	}
	for body, want := range bad {
		err := checkSource(t, wrap(body))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: expected error containing %q, got %v", body, want, err)
		}
	}
}
