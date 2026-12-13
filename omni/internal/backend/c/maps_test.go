package cbackend

import (
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/mir"
)

func TestMapAccessInC(t *testing.T) {
	g := NewCGenerator(&mir.Module{Structs: []mir.Struct{
		{Name: "P", Fields: []mir.StructField{{Name: "n", Type: "int"}, {Name: "s", Type: "string"}, {Name: "m", Type: "map<int,int>"}}},
		{Name: "F", Fields: []mir.StructField{{Name: "f", Type: "() -> int"}}},
	}})
	val := func(typ string) mir.Operand { return mir.Operand{Kind: mir.OperandValue, Value: 7, Type: typ} }
	cases := []struct{ mapType, store, load string }{
		{"map<string,int>", "omni_map_put_string_int(m, k, v7);", "r = omni_map_get_string_int(m, k);"},
		{"map<char,double>", "omni_map_put_int_float(m, k, v7);", "r = omni_map_get_int_float(m, k);"},
		{"map<string,long>", "omni_map_store_string(m, k, (int64_t[]){v7}, sizeof(int64_t));", "else r = 0;"},
		{"map<long,int>", "omni_map_store_long(m, k, (int32_t[]){v7}, sizeof(int32_t));", "omni_map_find_long(m, k); if (found) r = *(int32_t*)found;"},
		{"map<int,P>", "(omni_s_P[]){v7}", `else r = (omni_s_P){.f_n = 0, .f_s = "", .f_m = omni_map_create()};`},
		{"map<int,map<int,int>>", "(omni_map_t*[]){v7}", "else r = omni_map_create();"},
		{"map<int,F>", "(omni_s_F[]){v7}", "else omni_panic_map_key();"},
		{"map<string,any>", "omni_map_put_string_any(m, k, omni_any_box((double[]){v7}, sizeof(double)), OMNI_TYPE_FLOAT);", ""},
	}
	for _, tc := range cases {
		_, v := g.extractMapTypes(tc.mapType)
		if v == "any" {
			v = "float"
		}
		g.output.Reset()
		g.emitMapStore(tc.mapType, "m", "k", val(v))
		if got := g.output.String(); !strings.Contains(got, tc.store) {
			t.Errorf("%s store: want %q in %q", tc.mapType, tc.store, got)
		}
		if tc.load == "" {
			continue
		}
		g.output.Reset()
		g.emitMapLoad(tc.mapType, "r", "m", "k")
		if got := g.output.String(); !strings.Contains(got, tc.load) {
			t.Errorf("%s load: want %q in %q", tc.mapType, tc.load, got)
		}
	}
	if len(g.errors) > 0 {
		t.Fatalf("unexpected errors: %v", g.errors)
	}

	// What C cannot do is an error, never a dropped store.
	for _, mapType := range []string{"map<float,int>", "map<long,any>"} {
		g.errors = nil
		g.output.Reset()
		g.emitMapStore(mapType, "m", "k", val("int"))
		if len(g.errors) != 1 || g.output.Len() > 0 {
			t.Errorf("%s: want one error and no code, got %v and %q", mapType, g.errors, g.output.String())
		}
	}
}
