package differential

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// This file crosses every value type with every place a value can be stored or
// passed (variables, arrays, maps, struct fields, generics, control flow...).
// A backend that represents some type specially tends to forget it in one of
// these places, and then either rejects the program or, worse, prints
// something else. The expected output is known by construction.

// matrixType is a value type: how to declare it, write two distinct values of
// it, and print one of its values.
type matrixType struct {
	name   string // used in test names
	omni   string // the type as written in OmniLang
	decls  string // declarations the type needs
	v1, v2 string // two distinct value expressions
	// show is the body of `func show(v:T):string`.
	show         string
	s1, s2, zero string // what show gives for v1, v2 and the zero value
}

const matrixPoint = "struct P { a:int b:string }\n"
const matrixBox = "struct Box<T> { v:T }\n"

var matrixTypes = []matrixType{
	{"int", "int", "", "-7", "2147483647", `return "${v}"`, "-7", "2147483647", "0"},
	{"long", "long", "", "(long)5000000000", "(long)-3000000000", `return "${v}"`, "5000000000", "-3000000000", "0"},
	{"byte", "byte", "", "(byte)200", "(byte)7", `return "${v}"`, "200", "7", "0"},
	{"char", "char", "", "'A'", "'é'", `return "[${v}]${(int)v}"`, "[A]65", "[é]233", "[]0"},
	{"bool", "bool", "", "true", "false", `return "${v}"`, "true", "false", "false"},
	{"float", "float", "", "1.5", "-0.25", `return "${v}"`, "1.5", "-0.25", "0"},
	{"double", "double", "", "(double)1.5", "(double)-0.25", `return "${v}"`, "1.5", "-0.25", "0"},
	{"string", "string", "", `"hi"`, `"a\"b"`, `return "<" + v + ">"`, "<hi>", `<a"b>`, "<>"},
	{"enum", "Color", "enum Color { Red Green Blue }\n", "Color.Green", "Color.Blue", `return "${v}"`, "Green", "Blue", "Red"},
	{"struct", "P", matrixPoint, `P{a: 1, b: "x"}`, `P{a: 2, b: "y"}`, `return "${v.a}/" + v.b`, "1/x", "2/y", "0/"},
	{"nested_struct", "Q", matrixPoint + "struct Q { p:P w:float }\n", `Q{p: P{a: 1, b: "x"}, w: 0.5}`, `Q{p: P{a: 2, b: "y"}, w: 1.5}`, `return "${v.p.a}/" + v.p.b + "/${v.w}"`, "1/x/0.5", "2/y/1.5", "0//0"},
	{"array_int", "array<int>", "", "[1, 2, 3]", "[4, 5]", `var t = 0
    for x in v { t = t + x }
    return "${len(v)}:${t}"`, "3:6", "2:9", "0:0"},
	{"array_string", "array<string>", "", `["a", "b"]`, `["c"]`, `var t = ""
    for x in v { t = t + x }
    return "${len(v)}:" + t`, "2:ab", "1:c", "0:"},
	{"array_struct", "array<P>", matrixPoint, `[P{a: 1, b: "x"}, P{a: 2, b: "y"}]`, `[P{a: 3, b: "z"}]`, `var t = ""
    for x in v { t = t + x.b + "${x.a}" }
    return "${len(v)}:" + t`, "2:x1y2", "1:z3", "0:"},
	{"map", "map<string,int>", "", `{"k": 1}`, `{"k": 2, "j": 3}`, `return "${v["k"]},${v["j"]}"`, "1,0", "2,3", "0,0"},
	{"box_int", "Box<int>", matrixBox, "Box<int>{v: 3}", "Box<int>{v: 4}", `return "${v.v}"`, "3", "4", "0"},
	{"box_string", "Box<string>", matrixBox, `Box<string>{v: "p"}`, `Box<string>{v: "q"}`, `return "<" + v.v + ">"`, "<p>", "<q>", "<>"},
	{"box_struct", "Box<P>", matrixPoint + matrixBox, `Box<P>{v: P{a: 1, b: "x"}}`, `Box<P>{v: P{a: 2, b: "y"}}`, `return "${v.v.a}/" + v.v.b`, "1/x", "2/y", "0/"},
	{"func", "(int) -> int", "func inc(n:int):int { return n + 1 }\nfunc dbl(n:int):int { return n * 2 }\n", "inc", "dbl", `return "${v(10)}"`, "11", "20", ""},
}

// matrixContext is one use of a value. In decl, body and want, T is the type,
// V1 and V2 the values, S1, S2 and S0 what show prints for them and for the
// zero value. body is the body of a function returning a string.
type matrixContext struct {
	name, decl, body, want string
	// skip says why a type does not apply to this context ("" if it does).
	skip func(t matrixType) string
	// rejects is for what the language does not define for a type: the text of
	// the diagnostic all backends must give ("" if the cell must work).
	rejects func(t matrixType) string
	// cRejects is rejects for what only the C backend cannot do.
	cRejects string
}

func onlyTypes(reason string, names ...string) func(matrixType) string {
	return func(t matrixType) string {
		for _, n := range names {
			if t.name == n {
				return ""
			}
		}
		return reason
	}
}

func exceptTypes(reason string, names ...string) func(matrixType) string {
	return func(t matrixType) string {
		for _, n := range names {
			if t.name == n {
				return reason
			}
		}
		return ""
	}
}

var noFuncZero = exceptTypes("a function type has no zero value", "func")

var matrixContexts = []matrixContext{
	{name: "let", body: "let a:T = V1\nreturn show(a)", want: "S1"},
	{name: "infer", body: "let a = V1\nreturn show(a)", want: "S1"},
	{name: "reassign", body: "var a:T = V1\nlet b = a\na = V2\nreturn show(a) + show(b)", want: "S2S1"},
	{name: "return", decl: "func mk():T { return V1 }", body: "return show(mk())", want: "S1"},
	{name: "if_phi", body: "var a:T = V1\nif one() == 1 { a = V2 }\nreturn show(a)", want: "S2"},
	{name: "if_else_phi", body: "var a:T = V1\nif one() == 2 { a = V1 } else { a = V2 }\nreturn show(a)", want: "S2"},
	{name: "loop_phi", body: "var a:T = V1\nvar i = 0\nwhile i < 3 {\na = V2\ni = i + 1\n}\nreturn show(a)", want: "S2"},
	{name: "try_phi", body: "var a:T = V1\ntry {\na = V2\nthrow \"e\"\n} catch { }\nreturn show(a)", want: "S2"},

	{name: "array_lit", body: "let xs:array<T> = [V1, V2]\nreturn show(xs[0]) + show(xs[1]) + \"${len(xs)}\"", want: "S1S22"},
	{name: "array_set", body: "var xs:array<T> = [V1, V1]\nxs[1] = V2\nreturn show(xs[0]) + show(xs[1])", want: "S1S2"},
	{name: "array_for", body: "let xs:array<T> = [V1, V2]\nvar s = \"\"\nfor x in xs { s = s + show(x) }\nreturn s", want: "S1S2"},
	{name: "array_param", decl: "func at(xs:array<T>, i:int):T { return xs[i] }", body: "return show(at([V1, V2], 1))", want: "S2"},
	{name: "array_append", body: "var xs:array<T> = []\nxs = std.array.append(xs, V1)\nxs = std.array.append(xs, V2)\nreturn show(xs[0]) + show(xs[1]) + \"${len(xs)}\"", want: "S1S22"},
	{name: "array_append_var", body: "var xs:array<T> = [V1]\nlet v:T = V2\nxs = std.array.append(xs, v)\nreturn show(xs[0]) + show(xs[1])", want: "S1S2"},
	{name: "array_insert", body: "var xs:array<T> = [V1]\nxs = std.array.insert(xs, 0, V2)\nxs = std.array.prepend(xs, V1)\nreturn show(xs[0]) + show(xs[1]) + show(xs[2])", want: "S1S2S1"},
	{name: "array_remove", body: "var xs:array<T> = [V1, V2]\nxs = std.array.remove(xs, 0)\nreturn show(xs[0]) + \"${len(xs)}\"", want: "S21"},
	{name: "array_slice", body: "let xs:array<T> = [V1, V2, V1]\nlet ys = std.array.slice(xs, 1, 3)\nreturn show(ys[0]) + show(ys[1])", want: "S2S1"},
	{name: "array_concat", body: "let ys = std.array.concat([V1], [V2])\nreturn show(ys[0]) + show(ys[1])", want: "S1S2"},
	{name: "array_reverse", body: "let ys = std.array.reverse([V1, V2])\nreturn show(ys[0]) + show(ys[1])", want: "S2S1"},
	{name: "array_fill", body: "var xs:array<T> = [V1, V1]\nstd.array.fill(xs, V2)\nreturn show(xs[0]) + show(xs[1])", want: "S2S2"},
	{name: "array_nested", body: "var xs:array<array<T>> = [[V1], [V1, V2]]\nxs[0][0] = V2\nreturn show(xs[0][0]) + show(xs[1][0]) + show(xs[1][1])", want: "S2S1S2"},

	{name: "map_lit", body: "let m:map<string,T> = {\"a\": V1, \"b\": V2}\nreturn show(m[\"a\"]) + show(m[\"b\"])", want: "S1S2"},
	{name: "map_set", body: "var m:map<string,T> = {}\nm[\"a\"] = V1\nm[\"b\"] = V2\nreturn show(m[\"a\"]) + show(m[\"b\"])", want: "S1S2"},
	{name: "map_int_key", body: "var m:map<int,T> = {1: V1}\nm[-2] = V2\nreturn show(m[1]) + show(m[-2])", want: "S1S2"},
	{name: "map_overwrite", body: "var m:map<string,T> = {\"a\": V1}\nlet old = m[\"a\"]\nm[\"a\"] = V2\nreturn show(old) + show(m[\"a\"])", want: "S1S2"},
	{name: "map_missing", body: "var m:map<string,T> = {\"a\": V1}\nreturn show(m[\"zz\"])", want: "S0", skip: noFuncZero},
	{name: "map_missing_int", body: "var m:map<int,T> = {1: V1}\nreturn show(m[2])", want: "S0", skip: noFuncZero},
	{name: "map_param", decl: "func put(m:map<string,T>, v:T) { m[\"a\"] = v }", body: "var m:map<string,T> = {}\nput(m, V2)\nreturn show(m[\"a\"])", want: "S2"},
	{name: "map_return", decl: "func mk():map<string,T> { return {\"a\": V1} }", body: "let m = mk()\nreturn show(m[\"a\"])", want: "S1"},
	{name: "map_grow", body: "var m:map<int,T> = {}\nfor i:int = 0; i < 100; i++ { m[i] = V1 }\nm[50] = V2\nreturn show(m[49]) + show(m[50]) + show(m[99])", want: "S1S2S1"},
	{name: "map_in_array", body: "let xs:array<map<string,T>> = [{\"a\": V1}, {\"a\": V2}]\nreturn show(xs[1][\"a\"])", want: "S2"},
	{name: "array_in_map", body: "let m:map<string,array<T>> = {\"a\": [V1, V2]}\nreturn show(m[\"a\"][1])", want: "S2"},
	{name: "map_of_map", body: "var m:map<string,map<string,T>> = {}\nm[\"a\"] = {\"b\": V1}\nm[\"a\"][\"c\"] = V2\nreturn show(m[\"a\"][\"b\"]) + show(m[\"a\"][\"c\"])", want: "S1S2"},

	{name: "field", decl: "struct S { n:int f:T }", body: "var s = S{n: 1, f: V1}\nlet a = show(s.f)\ns.f = V2\nreturn a + show(s.f) + \"${s.n}\"", want: "S1S21"},
	{name: "field_copy", decl: "struct S { n:int f:T }", body: "var s = S{n: 1, f: V1}\nvar q = s\nq.f = V2\nreturn show(s.f) + show(q.f)", want: "S1S2"},
	{name: "field_param", decl: "struct S { n:int f:T }\nfunc touch(s:S):T {\nvar c = s\nc.f = V2\nreturn s.f\n}", body: "let s = S{n: 1, f: V1}\nreturn show(touch(s)) + show(s.f)", want: "S1S1"},
	{name: "field_of_elem", decl: "struct S { n:int f:T }", body: "var xs = [S{n: 1, f: V1}, S{n: 2, f: V1}]\nxs[1].f = V2\nreturn show(xs[0].f) + show(xs[1].f)", want: "S1S2"},
	{name: "field_map", decl: "struct S { m:map<string,T> }", body: "var s = S{m: {\"a\": V1}}\ns.m[\"b\"] = V2\nreturn show(s.m[\"a\"]) + show(s.m[\"b\"])", want: "S1S2"},

	{name: "generic_func", decl: "func id<U>(x:U):U { return x }", body: "return show(id(V1)) + show(id(V2))", want: "S1S2", cRejects: "the generic function id is not supported by the C backend"},
	{name: "generic_struct", decl: "struct G<U> { n:int f:U }", body: "var g = G<T>{n: 1, f: V1}\nvar h = g\nh.f = V2\nreturn show(g.f) + show(h.f) + \"${h.n}\"", want: "S1S21"},
	{name: "generic_param", decl: "struct G<U> { n:int f:U }\nfunc get(g:G<T>):T { return g.f }\nfunc mk(v:T):G<T> { return G<T>{n: 1, f: v} }", body: "return show(get(mk(V2)))", want: "S2"},
	{name: "generic_two", decl: "struct G<A,B> { a:A b:B }", body: "let g = G<string,T>{a: \"k\", b: V1}\nlet h = G<T,int>{a: V2, b: 5}\nreturn g.a + show(g.b) + show(h.a) + \"${h.b}\"", want: "kS1S25"},
	{name: "generic_in_array", decl: "struct G<U> { n:int f:U }", body: "var xs:array<G<T>> = [G<T>{n: 1, f: V1}]\nxs = std.array.append(xs, G<T>{n: 2, f: V2})\nreturn show(xs[0].f) + show(xs[1].f)", want: "S1S2"},

	{name: "lambda", decl: "func app(f:(T) -> T, x:T):T { return f(x) }", body: "return show(app(|x| x, V2))", want: "S2"},
	{name: "func_value", decl: "func same(x:T):T { return x }", body: "let f:(T) -> T = same\nreturn show(f(V2))", want: "S2"},

	{name: "equal", body: "let a:T = V1\nlet b:T = V2\nreturn \"${a == a}${a == b}${a != b}\"", want: "truefalsetrue",
		rejects: exceptTypes("operator == is not defined on", "struct", "nested_struct", "array_int", "array_string", "array_struct", "map", "box_int", "box_string", "box_struct", "func")},
	{name: "print", body: "std.io.print(V1)\nstd.io.print(\" \" + V2)\nreturn \"\"", want: "P1 P2",
		rejects: onlyTypes("has no conversion to string", "int", "long", "byte", "char", "bool", "float", "double", "string", "enum")},
	{name: "global", decl: "var g0:T = V1", body: "let a = show(g0)\ng0 = V2\nreturn a + show(g0)", want: "S1S2",
		rejects: onlyTypes("global var g0", "int", "long", "byte", "char", "bool", "float", "double", "string")},
}

var matrixToken = regexp.MustCompile(`\b(T|V1|V2)\b`)

// matrixProgram returns the program for one cell and its expected stdout.
func matrixProgram(t matrixType, c matrixContext) (src, want string) {
	sub := func(s string) string {
		return matrixToken.ReplaceAllStringFunc(s, func(tok string) string {
			switch tok {
			case "T":
				return t.omni
			case "V1":
				return t.v1
			}
			return t.v2
		})
	}
	plain := func(s string) string { // what is between the brackets, if any
		if i := strings.IndexAny(s, "[<"); i == 0 {
			return s[1:strings.LastIndexAny(s, "]>")]
		}
		return s
	}
	want = strings.NewReplacer("S1", t.s1, "S2", t.s2, "S0", t.zero, "P1", plain(t.s1), "P2", plain(t.s2)).Replace(c.want)
	src = fmt.Sprintf("import std\n\n%sfunc one():int { return 1 }\n\nfunc show(v:%s):string {\n    %s\n}\n\n%s\n\nfunc cell():string {\n%s\n}\n\nfunc main():int {\n    std.io.println(cell())\n    return 0\n}\n",
		t.decls, t.omni, t.show, sub(c.decl), sub(c.body))
	return src, want + "\n"
}

// TestTypeMatrix runs every cell on every backend. OMNI_MATRIX=<regexp>
// selects cells by "type/context".
func TestTypeMatrix(t *testing.T) {
	var only *regexp.Regexp
	if v := os.Getenv("OMNI_MATRIX"); v != "" {
		only = regexp.MustCompile(v)
	}
	for _, mt := range matrixTypes {
		for _, c := range matrixContexts {
			if c.skip != nil && c.skip(mt) != "" {
				continue
			}
			rejected := ""
			if c.rejects != nil {
				rejected = c.rejects(mt)
			}
			name := mt.name + "/" + c.name
			if only != nil && !only.MatchString(name) {
				continue
			}
			mt, c := mt, c
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				src, stdout := matrixProgram(mt, c)
				path := filepath.Join(t.TempDir(), "cell.omni")
				if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
					t.Fatal(err)
				}
				outs, errs := runAll(t, path)
				if rejected != "" {
					if diff := notRejected(path, outs, errs, rejected); diff != "" {
						t.Errorf("%s\nprogram:\n%s", diff, src)
					}
					return
				}
				if c.cRejects != "" {
					cOuts, cErrs := splitBackends(outs, errs, "c-")
					if diff := notRejected(path, cOuts, cErrs, c.cRejects); diff != "" {
						t.Errorf("%s\nprogram:\n%s", diff, src)
					}
				}
				if diff := diffOutcomes(outs, errs, &outcome{Stdout: stdout}); diff != "" {
					t.Errorf("%s\nprogram:\n%s", diff, src)
				}
			})
		}
	}
}
