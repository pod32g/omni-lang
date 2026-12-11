package e2e

import (
	"path/filepath"
	"testing"
)

// Frontend regressions: parenthesized identifiers vs casts, '>>' in struct
// literal type arguments, contextual typing of integer literals and string
// interpolation.
func TestFrontendRegressions(t *testing.T) {
	requireBinaries(t)
	cases := []struct {
		file   string
		want   string
		vmOnly bool // the hosted C backend has no long/byte constants yet
	}{
		{"paren_cast.omni", "12\n16\n-5\n7\n5", false},
		{"contextual_float.omni", "4", false},
		{"contextual_long.omni", "11\n4\n1", true},
		{"interpolation.omni", "x=1 b=2 end\n12|é 1ü", false},
	}
	for _, tc := range cases {
		path := filepath.Join("frontend", tc.file)
		t.Run(tc.file+"/vm", func(t *testing.T) {
			t.Parallel()
			res, err := runOmniVM(t, path, "O0")
			if err != nil {
				t.Fatal(err)
			}
			if got := programOutput(res.stdout, true); got != tc.want || res.exit != 0 {
				t.Fatalf("got %q (exit %d), want %q", got, res.exit, tc.want)
			}
		})
		if tc.vmOnly || testing.Short() {
			continue
		}
		t.Run(tc.file+"/c", func(t *testing.T) {
			t.Parallel()
			res, err := runOmniC(t, path, "O0")
			if err != nil {
				t.Fatal(err)
			}
			if got := programOutput(res.stdout, false); got != tc.want || res.exit != 0 {
				t.Fatalf("got %q (exit %d), want %q", got, res.exit, tc.want)
			}
		})
	}
}
