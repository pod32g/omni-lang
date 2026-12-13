package differential

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// curated lists existing programs (relative to the omni/ module) that both
// backends support. They have no golden outputs; the backends must agree.
var curated = []string{
	"tests/e2e/arithmetic.omni",
	"tests/e2e/array_arithmetic.omni",
	"tests/e2e/array_basic.omni",
	"tests/e2e/array_len.omni",
	"tests/e2e/array_method.omni",
	"tests/e2e/array_strings.omni",
	"tests/e2e/boolean_comparison.omni",
	"tests/e2e/conditional.omni",
	"tests/e2e/debug_assign.omni",
	"tests/e2e/float_arithmetic.omni",
	"tests/e2e/for_classic.omni",
	"tests/e2e/for_empty.omni",
	"tests/e2e/for_nested.omni",
	"tests/e2e/for_range.omni",
	"tests/e2e/hello_world.omni",
	"tests/e2e/logical_and_test.omni",
	"tests/e2e/logical_not_test.omni",
	"tests/e2e/logical_or_test.omni",
	"tests/e2e/loop.omni",
	"tests/e2e/map_basic.omni",
	"tests/e2e/map_comprehensive.omni",
	"tests/e2e/modulo_test.omni",
	"tests/e2e/negation_test.omni",
	"tests/e2e/phi_direct.omni",
	"tests/e2e/phi_manual.omni",
	"tests/e2e/phi_test.omni",
	"tests/e2e/struct_basic.omni",
	"tests/e2e/struct_comprehensive.omni",
	"tests/e2e/new_features/test_array_operations.omni",
	"tests/e2e/new_features/test_bitwise_ops.omni",
	"tests/e2e/new_features/test_collections_operations.omni",
	"tests/e2e/new_features/test_control_flow.omni",
	"tests/e2e/new_features/test_errors_assertions.omni",
	"tests/e2e/new_features/test_lexical_primitives.omni",
	"tests/e2e/new_features/test_string_operations_comprehensive.omni",
	"tests/e2e/new_features/test_type_casting_comprehensive.omni",
	"tests/e2e/new_features/test_variable_shadowing.omni",
	"examples/array_demo.omni",
	"examples/basic_math.omni",
	"examples/basics_audit.omni",
	"examples/comprehensive_test.omni",
	"examples/debug_interpolation.omni",
	"examples/generic_function_test.omni",
	"examples/hello_std.omni",
	"examples/minimal_basics_audit.omni",
	"examples/mixed_string_test.omni",
	"examples/optional_type_test.omni",
	"examples/simple_basics_audit.omni",
	"examples/simple_interpolation_test.omni",
	"examples/simple_math.omni",
	"examples/string_concat_test.omni",
	"examples/string_interpolation_test.omni",
	"examples/type_alias_test.omni",
	"examples/union_type_test.omni",
	// std.test / std.assert print identically on both backends.
	"examples/unit_tests_array.omni",
	"examples/unit_tests_control_flow.omni",
	"examples/unit_tests_functions.omni",
	"examples/unit_tests_math.omni",
	"examples/unit_tests_string.omni",
	"examples/unit_tests_types.omni",
	// std.testing: VM intrinsics and the OmniLang bodies compiled to C.
	"tests/std/std_testing_suite.omni",
	"tests/std/std_testing_failures.omni",
}

// TestCorpus runs testdata/*.omni, the programs of several modules in
// testdata/*/main.omni and the curated programs on every backend.
//
// A testdata program may come with <name>.stdout (and optionally
// <name>.stderr plus a `// exit: N` directive) holding the outcome required by
// docs/spec/semantics.md. `// args: a b` runs it with those arguments.
// A `// known-issue: <text>` directive marks a program
// that currently fails for a reason tracked elsewhere: the test is skipped
// with the details instead of failing, and reports when the issue is gone.
// `// known-issue(vm): <text>` limits that to the backends whose name starts
// with "vm"; the other backends must still produce the expected outcome.
// `// vm-unsupported: <text>` marks a program using a feature the VM rejects
// by design (pointers): the VM must refuse to run it with an error naming
// <text>, and the C backends must produce the expected outcome.
// `// error: <text>` marks a program no backend may compile: every one must
// report an error containing <text> at a position in the program, or in a
// module of it. If the
// program has a .stdout, it is what the program would print if the feature
// existed: once the error goes away, drop the directive. `// error(c): <text>`
// says that of the C backends only; the VM must produce the expected outcome.
func TestCorpus(t *testing.T) {
	files, err := filepath.Glob("testdata/*.omni")
	if err != nil {
		t.Fatal(err)
	}
	programs, err := filepath.Glob("testdata/*/main.omni")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, programs...)
	sort.Strings(files)
	for _, rel := range curated {
		files = append(files, filepath.Join(omniRoot, rel))
	}
	for _, file := range files {
		file := file
		name := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(file, "testdata/"), ".omni"), "/main")
		if !strings.HasPrefix(file, "testdata") {
			name = "curated/" + strings.TrimSuffix(strings.TrimPrefix(file, omniRoot+"/"), ".omni")
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			abs, err := filepath.Abs(file)
			if err != nil {
				t.Fatal(err)
			}
			srcBytes, err := os.ReadFile(abs)
			if err != nil {
				t.Fatal(err)
			}
			src := string(srcBytes)
			want := expectedOutcome(t, abs, src)
			args, _ := directive(src, "args")
			outs, errs := runAll(t, abs, strings.Fields(args)...)
			if text, ok := directive(src, "error"); ok {
				if diff := notRejected(abs, outs, errs, text); diff != "" {
					t.Error(diff)
				}
				return
			}
			if text, ok := directive(src, "error(c)"); ok {
				cOuts, cErrs := splitBackends(outs, errs, "c-")
				if diff := notRejected(abs, cOuts, cErrs, text); diff != "" {
					t.Error(diff)
				}
			}
			issue, known := directive(src, "known-issue")
			if unsupported, ok := directive(src, "vm-unsupported"); ok {
				vmOuts, vmErrs := splitBackends(outs, errs, "vm")
				for name, o := range vmOuts {
					if o.Exit == 0 || !strings.Contains(o.Stderr, unsupported) {
						t.Errorf("[%s] expected the VM to reject the program with %q, got\n%s", name, unsupported, o)
					}
				}
				for name, err := range vmErrs {
					t.Errorf("[%s] could not run: %v", name, err)
				}
			}
			if scopedIssue, ok := directive(src, "known-issue(vm)"); ok {
				// Check the VM separately; it may not block the others.
				vmOuts, vmErrs := splitBackends(outs, errs, "vm")
				if vmDiff := diffOutcomes(vmOuts, vmErrs, want); vmDiff != "" {
					t.Logf("known VM issue: %s\n%s", scopedIssue, vmDiff)
				} else {
					t.Logf("known VM issue %q no longer reproduces; remove the directive", scopedIssue)
				}
			}
			diff := diffOutcomes(outs, errs, want)
			if want == nil && diff == "" {
				// Without a golden file the backends must at least agree.
				diff = diffOutcomes(outs, errs, nil)
			}
			switch {
			case diff != "" && known:
				t.Skipf("known issue: %s\n%s", issue, diff)
			case diff != "":
				t.Errorf("mismatch:\n%s", diff)
			case known:
				t.Logf("known issue %q no longer reproduces; remove the directive", issue)
			}
		})
	}
}

// notRejected describes the backends in outs and errs that did not refuse to
// compile src with a diagnostic that contains text and points into the
// program. It returns "" when all of them did.
func notRejected(src string, outs map[string]outcome, errs map[string]error, text string) string {
	var b strings.Builder
	file := regexp.QuoteMeta(src)
	if filepath.Base(src) == "main.omni" {
		file = regexp.QuoteMeta(filepath.Dir(src)) + `/\w+\.omni`
	}
	positioned := regexp.MustCompile(file + `:\d+:\d+: error: .*` + regexp.QuoteMeta(text))
	for _, be := range backends {
		got := ""
		if o, ran := outs[be.name]; ran {
			if got = o.Stderr; o.Exit == 0 || o.Stdout != "" {
				fmt.Fprintf(&b, "[%s] ran the program instead of reporting %q:\n%s\n", be.name, text, o)
				continue
			}
		} else if err, failed := errs[be.name]; failed {
			got = err.Error()
		} else {
			continue
		}
		if !positioned.MatchString(got) {
			fmt.Fprintf(&b, "[%s] expected a diagnostic at a source position containing %q, got:\n%s\n", be.name, text, got)
		}
	}
	return b.String()
}

// splitBackends moves the results of backends whose name starts with prefix
// out of outs/errs and returns them.
func splitBackends(outs map[string]outcome, errs map[string]error, prefix string) (map[string]outcome, map[string]error) {
	mo, me := map[string]outcome{}, map[string]error{}
	for name, o := range outs {
		if strings.HasPrefix(name, prefix) {
			mo[name] = o
			delete(outs, name)
		}
	}
	for name, e := range errs {
		if strings.HasPrefix(name, prefix) {
			me[name] = e
			delete(errs, name)
		}
	}
	return mo, me
}

// TestExamplesCompile compiles every hosted example with the C backend and for
// the VM, which must say so if it has no runtime for one (the web servers). The
// examples in curated run as well.
func TestExamplesCompile(t *testing.T) {
	examples := filepath.Join(omniRoot, "examples")
	err := filepath.WalkDir(examples, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == "baremetal" {
			return filepath.SkipDir // built by tests/freestanding
		}
		if filepath.Ext(path) != ".omni" {
			return nil
		}
		rel, err := filepath.Rel(examples, path)
		if err != nil {
			return err
		}
		t.Run(strings.TrimSuffix(rel, ".omni"), func(t *testing.T) {
			t.Parallel()
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			wantErr, refused := directive(string(src), "error")
			out := filepath.Join(t.TempDir(), "out")
			for _, args := range [][]string{
				{"-backend", "c", "-emit", "exe", "-o", out, path},
				{"-backend", "vm", "-emit", "mir", "-o", out + ".mir", path},
			} {
				res, err := execute(omniRoot, omnicBin, args...)
				if err != nil || res.Exit != 0 != refused || !strings.Contains(res.Stderr, wantErr) {
					t.Errorf("omnic %s (%v), want error %q:\n%s", strings.Join(args, " "), err, wantErr, res)
				}
			}
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
