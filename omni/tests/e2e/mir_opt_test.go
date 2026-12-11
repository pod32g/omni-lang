package e2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Tests for MIR-level correctness: regression programs for builder
// miscompilations (expected output on both backends, with and without MIR
// optimisation) and an O0-vs-O2 equivalence check over a curated corpus.

type runResult struct {
	stdout string
	exit   int
}

func runWithTimeout(dir string, timeout time.Duration, name string, args ...string) (runResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	rt, _ := filepath.Abs("../../runtime/posix")
	cmd.Env = append(os.Environ(), "DYLD_LIBRARY_PATH="+rt, "LD_LIBRARY_PATH="+rt)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if ctx.Err() != nil {
		return runResult{}, fmt.Errorf("timeout running %s %v", name, args)
	}
	res := runResult{stdout: out.String()}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.exit = exitErr.ExitCode()
	} else if err != nil {
		return res, fmt.Errorf("%s: %v (stderr: %s)", name, err, errBuf.String())
	}
	return res, nil
}

// runOmniVM runs a program with omnir at the given MIR level ("" = default).
func runOmniVM(t *testing.T, path, level string) (runResult, error) {
	t.Helper()
	omnir, _ := filepath.Abs("../../bin/omnir")
	args := []string{}
	if level != "" {
		args = append(args, "-O", level)
	}
	abs, _ := filepath.Abs(path)
	// Run in a scratch directory so programs that write files do not touch
	// the source tree.
	return runWithTimeout(t.TempDir(), 30*time.Second, omnir, append(args, abs)...)
}

// runOmniC compiles with the C backend at the given level and runs the binary.
func runOmniC(t *testing.T, path, level string) (runResult, error) {
	t.Helper()
	omnic, _ := filepath.Abs("../../bin/omnic")
	abs, _ := filepath.Abs(path)
	exe := filepath.Join(t.TempDir(), strings.TrimSuffix(filepath.Base(path), ".omni"))
	res, err := runWithTimeout(filepath.Dir(abs), 120*time.Second, omnic, "-O", level, abs, "-o", exe)
	if err != nil {
		return res, err
	}
	if res.exit != 0 {
		return res, fmt.Errorf("compile failed (exit %d)", res.exit)
	}
	return runWithTimeout(t.TempDir(), 30*time.Second, exe)
}

// programOutput strips the backend-specific trailer (the VM prints main's
// int result, the C main prints "OmniLang program result: N").
func programOutput(stdout string, vm bool) string {
	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	var kept []string
	for _, l := range lines {
		if !strings.HasPrefix(l, "OmniLang program result: ") {
			kept = append(kept, l)
		}
	}
	if vm && len(kept) > 0 && kept[len(kept)-1] == "0" {
		kept = kept[:len(kept)-1]
	}
	return strings.Join(kept, "\n")
}

func requireBinaries(t *testing.T) {
	t.Helper()
	for _, b := range []string{"../../bin/omnic", "../../bin/omnir"} {
		if _, err := os.Stat(b); err != nil {
			t.Skipf("%s not built", b)
		}
	}
}

func TestMIRRegressions(t *testing.T) {
	requireBinaries(t)
	cases := []struct {
		file   string
		want   string
		vmOnly bool // C backend limitation unrelated to MIR (see docs/spec/mir.md)
	}{
		// assign rebound the variable to a value defined on one path only
		{"assign_in_if.omni", "7\n8", false},
		{"collatz.omni", "10753712", false},
		{"double_assign_loop.omni", "10\n100", false},
		// `var b = a` / `let t = a` shared a's register
		{"alias_on_init.omni", "1\n11\n3", false},
		{"let_snapshot.omni", "55", false},
		// builder crash on nested returns; continue skipped the for post
		{"continue_and_nested_return.omni", "25\n0", false},
		// break/continue were rejected inside range-for
		{"range_break_continue.omni", "4\n12", false},
		// duplicate lambda names / wrong captured arguments
		{"lambda_names.omni", "2\n10", false},
		{"lambda_captures.omni", "8\n1200", true},
		// && and || evaluated both operands (division by zero, extra calls)
		{"short_circuit.omni", "or ok\nhit\nhit\nfalse\ntrue\ntrue\nfalse\n3\nfalse", false},
		// range-for over a parameter iterated once (VM); the hosted C backend
		// cannot know a parameter array's length (bare pointers, ADR-004)
		{"range_non_literal.omni", "10\n10\n30", true},
		// module-level let/var (hosted C support pending, see below)
		{"globals.omni", "6\n93\ntrue\nomni\n6\n42", true},
		// the original constant-folding "loop variable" miscompile
		{"loop_counter_fold.omni", "346", false},
	}
	for _, tc := range cases {
		path := filepath.Join("mir_regressions", tc.file)
		for _, level := range []string{"O0", "O2"} {
			t.Run(tc.file+"/vm/"+level, func(t *testing.T) {
				t.Parallel()
				res, err := runOmniVM(t, path, level)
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
			t.Run(tc.file+"/c/"+level, func(t *testing.T) {
				t.Parallel()
				res, err := runOmniC(t, path, level)
				if err != nil {
					t.Fatal(err)
				}
				if got := programOutput(res.stdout, false); got != tc.want || res.exit != 0 {
					t.Fatalf("got %q (exit %d), want %q", got, res.exit, tc.want)
				}
			})
		}
	}
}

// optEquivalencePrograms run identically at O0 and O2 on both backends. The
// list is curated from the examples/tests corpus: programs that compile, run
// deterministically without input and do not hit undefined behaviour in the
// C backend (std.testing summaries and examples/unit_tests_array.omni read
// uninitialised C variables, so their output changes with any code layout
// change, including -O for the C compiler alone).
var optEquivalencePrograms = []string{
	"../../examples/advanced_types_demo.omni",
	"../../examples/array_demo.omni",
	"../../examples/basic_unit_test.omni",
	"../../examples/basics_audit.omni",
	"../../examples/comprehensive_test.omni",
	"../../examples/debug_interpolation.omni",
	"../../examples/generic_function_test.omni",
	"../../examples/hello_std.omni",
	"../../examples/math_demo.omni",
	"../../examples/minimal_basics_audit.omni",
	"../../examples/mixed_string_test.omni",
	"../../examples/optional_type_test.omni",
	"../../examples/simple_basics_audit.omni",
	"../../examples/simple_error_test.omni",
	"../../examples/simple_exception_test.omni",
	"../../examples/simple_interpolation_test.omni",
	"../../examples/simple_test.omni",
	"../../examples/simple_type_alias_test.omni",
	"../../examples/stdlib_test.omni",
	"../../examples/string_concat_test.omni",
	"../../examples/string_interpolation_test.omni",
	"../../examples/type_alias_test.omni",
	"../../examples/union_type_test.omni",
	"../../examples/unit_tests_control_flow.omni",
	"../../examples/unit_tests_math.omni",
	"../../examples/unit_tests_string.omni",
	"../../examples/unit_tests_types.omni",
	"../../examples/working_types_test.omni",
	"async_await.omni",
	"async_io.omni",
	"for_empty.omni",
	"logical_and_test.omni",
	"logical_not_test.omni",
	"loop.omni",
	"for_classic.omni",
	"for_nested.omni",
	"for_range.omni",
	"conditional.omni",
	"arithmetic.omni",
	"modulo_test.omni",
	"negation_test.omni",
	"phi_simple.omni",
	"phi_manual.omni",
	"float_arithmetic.omni",
	"boolean_comparison.omni",
	"new_features/test_array_operations.omni",
	"new_features/test_bitwise_ops.omni",
	"new_features/test_collections_operations.omni",
	"new_features/test_control_flow.omni",
	"new_features/test_errors_assertions.omni",
	"new_features/test_lexical_primitives.omni",
	"new_features/test_math_utilities.omni",
	"new_features/test_string_operations_comprehensive.omni",
	"new_features/test_type_casting_comprehensive.omni",
	"new_features/test_variable_shadowing.omni",
	"../std/std_array_simple.omni",
	"../std/std_collections_comprehensive.omni",
	"../std/std_io_comprehensive.omni",
	"../std/std_io_simple.omni",
	"../std/std_math_comprehensive.omni",
	"../std/std_string_comprehensive.omni",
	"../std/math_gcd.omni",
	"../std/math_lcm.omni",
}

func init() {
	// The regression programs are part of the equivalence corpus too.
	matches, _ := filepath.Glob("mir_regressions/*.omni")
	optEquivalencePrograms = append(optEquivalencePrograms, matches...)
}

func TestMIROptEquivalence(t *testing.T) {
	requireBinaries(t)
	if testing.Short() {
		t.Skip("slow: compiles every program twice")
	}
	for _, p := range optEquivalencePrograms {
		for _, backend := range []string{"vm", "c"} {
			t.Run(p+"/"+backend, func(t *testing.T) {
				t.Parallel()
				run := runOmniVM
				if backend == "c" {
					run = runOmniC
				}
				o0, err0 := run(t, p, "O0")
				o2, err2 := run(t, p, "O2")
				if (err0 == nil) != (err2 == nil) {
					t.Fatalf("O0 err=%v, O2 err=%v", err0, err2)
				}
				if err0 != nil {
					t.Skipf("does not run at O0: %v", err0)
				}
				if o0 != o2 {
					t.Fatalf("O0 and O2 differ:\nO0 (exit %d):\n%s\nO2 (exit %d):\n%s", o0.exit, o0.stdout, o2.exit, o2.stdout)
				}
			})
		}
	}
}

// Until the hosted C backend implements globals it must reject them with a
// clear message instead of generating broken C.
func TestGlobalsHostedCUnsupported(t *testing.T) {
	requireBinaries(t)
	omnic, _ := filepath.Abs("../../bin/omnic")
	src, _ := filepath.Abs("mir_regressions/globals.omni")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, omnic, src, "-o", filepath.Join(t.TempDir(), "g"))
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "global variables are not supported by the C backend yet") {
		t.Fatalf("expected a clean rejection, got err=%v output:\n%s", err, out)
	}
}
