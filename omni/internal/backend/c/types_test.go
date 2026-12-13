package cbackend

import (
	"testing"

	"github.com/omni-lang/omni/internal/mir"
)

func TestFunctionTypesInC(t *testing.T) {
	fn := &mir.Function{Name: "pick", ReturnType: "(int) -> int", Params: []mir.Param{{Name: "f", Type: "(int) -> int"}, {Name: "n", Type: "long"}}}
	g := NewCGenerator(&mir.Module{Structs: []mir.Struct{{Name: "std.time.Time"}}, Functions: []*mir.Function{fn}})
	for omni, want := range map[string]string{
		"() -> void":            "__typeof__(void (*)())",
		"(int, string) -> bool": "__typeof__(int32_t (*)(int32_t, const char*))",
		"(map<string,int>, array<int>) -> std.time.Time": "__typeof__(omni_g_std_x2Etime_x2ETime (*)(omni_map_t*, omni_slice_t))",
		"((int) -> int) -> (int) -> long":                "__typeof__(__typeof__(int64_t (*)(int32_t)) (*)(__typeof__(int32_t (*)(int32_t))))",
	} {
		if got := g.mapType(omni); got != want {
			t.Errorf("mapType(%q) = %s, want %s", omni, got, want)
		}
	}
	if got, want := g.functionSignature(fn), "__typeof__(int32_t (*)(int32_t)) omni_fn_pick(__typeof__(int32_t (*)(int32_t)) p_f, int64_t p_n)"; got != want {
		t.Errorf("functionSignature = %s, want %s", got, want)
	}
}

func TestGenericStructInstances(t *testing.T) {
	names := map[string]string{}
	for _, name := range []string{"P", "A_B", "Box<int>", "Box<A_B>", "Box<A,B>", "Box_A<B>", "Box<Box<int>>", "Box<(int) -> int>", "Box<*int>"} {
		c := valueStructCType(name)
		if other, dup := names[c]; dup {
			t.Errorf("%s and %s are both %s in C", name, other, c)
		}
		names[c] = name
	}

	g := NewCGenerator(&mir.Module{
		Structs: []mir.Struct{
			{Name: "Pair", TypeParams: []string{"A", "B"}, Fields: []mir.StructField{{Name: "a", Type: "A"}, {Name: "rest", Type: "array<Pair<B,A>>"}}},
			{Name: "Grow", TypeParams: []string{"T"}, Fields: []mir.StructField{{Name: "next", Type: "array<Grow<array<T>>>"}}},
		},
		Functions: []*mir.Function{{Name: "f", ReturnType: "map<string,Pair<int,string>>"}},
	})
	for _, name := range []string{"Pair<int,string>", "Pair<string, int>"} {
		if !g.isValueStruct(name) {
			t.Errorf("%s is not laid out", name)
		}
	}
	if g.isValueStruct("Pair<int,int>") || g.isValueStruct("Pair") {
		t.Error("only the instances the program uses are laid out")
	}
	if ft, _ := g.structFieldType("Pair<string,int>", "a"); ft != "string" {
		t.Errorf("Pair<string,int>.a is a %s", ft)
	}

	// Grow<int> needs Grow<array<int>>, which needs Grow<array<array<int>>>...
	g.module.Functions[0].ReturnType = "Grow<int>"
	g.valueStructs, g.errors = nil, nil
	g.isValueStruct("")
	if len(g.errors) != 1 {
		t.Errorf("expected one error for an endless type, got %d", len(g.errors))
	}
}
