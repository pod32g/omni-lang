package main

import (
	"flag"
	"reflect"
	"testing"
)

func TestParseInterspersed(t *testing.T) {
	cases := []struct {
		args    []string
		wantPos []string
		wantOut string
		wantB   string
	}{
		{[]string{"a.omni"}, []string{"a.omni"}, "", "c"},
		{[]string{"-o", "x", "a.omni"}, []string{"a.omni"}, "x", "c"},
		{[]string{"a.omni", "-o", "x"}, []string{"a.omni"}, "x", "c"},
		{[]string{"a.omni", "-o", "x", "-b", "vm"}, []string{"a.omni"}, "x", "vm"},
		{[]string{"a.omni", "b.omni", "-o", "x"}, []string{"a.omni", "b.omni"}, "x", "c"},
		{[]string{"-o", "x", "--", "-weird.omni"}, []string{"-weird.omni"}, "x", "c"},
	}
	for _, tc := range cases {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		out := fs.String("o", "", "")
		b := fs.String("b", "c", "")
		pos := parseInterspersed(fs, tc.args)
		if !reflect.DeepEqual(pos, tc.wantPos) || *out != tc.wantOut || *b != tc.wantB {
			t.Errorf("args %v: got pos=%v o=%q b=%q, want pos=%v o=%q b=%q",
				tc.args, pos, *out, *b, tc.wantPos, tc.wantOut, tc.wantB)
		}
	}
}
