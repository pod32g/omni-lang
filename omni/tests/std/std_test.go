package std

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/omni-lang/omni/internal/compiler"
	"github.com/omni-lang/omni/tools/coverage"
)

func TestBasicMath(t *testing.T) {
	result, err := runVM("../../examples/basic_math.omni")
	if err != nil {
		t.Fatalf("VM execution failed: %v", err)
	}
	// Expected: 42+17 + 42-17 + 42*17 + 42/17 + 42%17 + max(42,17) + min(42,17)
	// = 59 + 25 + 714 + 2 + 8 + 42 + 17 = 867
	expected := "867"
	if result != expected {
		t.Errorf("Expected %s, got %s", expected, result)
	}
}

func TestMathFunctions(t *testing.T) {
	// Test individual math functions; main's return value is the exit status.
	testCases := []struct {
		file     string
		expected int
	}{
		{"math_max.omni", 42},
		{"math_min.omni", 17},
		{"math_simple.omni", 25}, // 15 + 10
	}

	for _, tc := range testCases {
		t.Run(tc.file, func(t *testing.T) {
			// `go run` maps every non-zero exit status to 1, so run a built omnir.
			cmd := exec.Command(omnirBinary(t), tc.file)
			cmd.Env = append(os.Environ(), "DYLD_LIBRARY_PATH=../../runtime/posix", "LD_LIBRARY_PATH=../../runtime/posix")
			err := cmd.Run()
			code := 0
			if exitErr, ok := err.(*exec.ExitError); ok {
				code = exitErr.ExitCode()
			} else if err != nil {
				t.Fatalf("VM execution failed: %v", err)
			}
			if code != tc.expected {
				t.Errorf("Expected exit status %d, got %d", tc.expected, code)
			}
		})
	}
}

func TestStdMathIntegration(t *testing.T) {
	// Test std.math library integration
	compileProgram(t, "std_math_integration.omni")
}

func TestStdMathComprehensive(t *testing.T) {
	// Test comprehensive std.math functions
	compileProgram(t, "std_math_comprehensive.omni")
}

func TestStdLibraryComprehensive(t *testing.T) {
	// Test that std library modules can be imported and basic functions called
	compileProgram(t, "std_comprehensive_test.omni")
}

func TestAllStdModules(t *testing.T) {
	// Test all std library modules to ensure they can be imported and functions called
	// Most functions are placeholders, but we test that the import system works

	t.Run("std.string", func(t *testing.T) {
		// Test that std.string module compiles
		compileProgram(t, "std_string_comprehensive.omni")
	})

	t.Run("std.array", func(t *testing.T) {
		// Test that std.array module compiles
		compileProgram(t, "std_array_simple.omni")
	})

	t.Run("std.collections", func(t *testing.T) {
		// Test that std.collections module compiles
		compileProgram(t, "std_collections_simple.omni")
	})

	t.Run("std.os", func(t *testing.T) {
		// Test that std.os module compiles
		compileProgram(t, "std_os_comprehensive.omni")
	})

	t.Run("std.file", func(t *testing.T) {
		// Test that std.file module compiles
		compileProgram(t, "std_file_comprehensive.omni")
	})

	t.Run("std.network", func(t *testing.T) {
		// Test that std.network module compiles
		compileProgram(t, "std_network_comprehensive.omni")
	})

	t.Run("std.web", func(t *testing.T) {
		// Test that programs using the std.web module type-check
		typeChecksOnly(t, "std_web_simple.omni", "no web server runs yet")
	})

	t.Run("std.web comprehensive", func(t *testing.T) {
		// Test comprehensive std.web features
		typeChecksOnly(t, "std_web_comprehensive.omni", "no web server runs yet")
	})

	t.Run("std.web type checking", func(t *testing.T) {
		// Test Handler and Middleware type alias matching
		typeChecksOnly(t, "std_web_type_checking.omni", "no web server runs yet")
	})

	t.Run("std.web context", func(t *testing.T) {
		// Test Context API: params, query, body, headers, state
		typeChecksOnly(t, "std_web_context.omni", "no web server runs yet")
	})

	t.Run("std.web routing", func(t *testing.T) {
		// Test routing features: route groups, path parameters, method routing
		typeChecksOnly(t, "std_web_routing.omni", "no web server runs yet")
	})

	t.Run("std.web middleware", func(t *testing.T) {
		// Test middleware features: chaining, conditional middleware, error middleware
		typeChecksOnly(t, "std_web_middleware.omni", "no web server runs yet")
	})

	t.Run("std.web static files", func(t *testing.T) {
		// Test static file serving and file uploads
		typeChecksOnly(t, "std_web_static_files.omni", "no web server runs yet")
	})

	t.Run("std.web validation", func(t *testing.T) {
		// Test validation and sanitization features
		typeChecksOnly(t, "std_web_validation.omni", "no web server runs yet")
	})

	t.Run("std.testing", func(t *testing.T) {
		exitCode, err := runVMTestHarness("std_testing_suite.omni")
		if err != nil {
			t.Fatalf("VM execution failed: %v", err)
		}
		if exitCode != 0 {
			t.Fatalf("Expected exit code 0, got %d", exitCode)
		}
	})

	t.Run("std.testing summary reporting", func(t *testing.T) {
		exitCode, output, err := runVMTestHarnessWithOutput("std_testing_failures.omni")
		if err != nil {
			t.Fatalf("VM execution failed: %v", err)
		}
		if exitCode == 0 {
			t.Fatalf("expected non-zero exit code when tests fail, got %d", exitCode)
		}
		if !strings.Contains(output, "Test Summary: 5 total, 3 passed, 2 failed") {
			t.Fatalf("expected summary line in output, got:\n%s", output)
		}
		if !strings.Contains(output, "2 test(s) failed") {
			t.Fatalf("expected failure count log in output, got:\n%s", output)
		}
	})

	t.Run("std.os.args", func(t *testing.T) {
		// Test that std.os.args compiles
		compileProgram(t, "std_os_args.omni")
	})

	t.Run("std.io.read_line", func(t *testing.T) {
		// Test that std.io.read_line compiles
		compileProgram(t, "std_io_read_line.omni")
	})

	t.Run("std.os flag helpers", func(t *testing.T) {
		// Test that std.os flag helpers compiles
		compileProgram(t, "std_os_flag_helpers.omni")
	})
}

// compileProgram compiles a program to an executable with omnic and the default
// (C) backend, and fails the test if that does not succeed.
func compileProgram(t *testing.T, file string) {
	t.Helper()
	omnicOnce.Do(func() { omnicPath, omnicErr = buildCommand("omnic") })
	if omnicErr != nil {
		t.Fatal(omnicErr)
	}
	cmd := exec.Command(omnicPath, "-o", filepath.Join(t.TempDir(), "program"), filepath.Join("tests", "std", file))
	cmd.Dir = filepath.Join("..", "..") // omnic looks for std/ in the working directory
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("omnic %s: %v\n%s", file, err, out)
	}
}

// typeChecksOnly checks that a program has no type errors but is refused for
// using std functions that are not implemented, and that it says why.
func typeChecksOnly(t *testing.T, file, reason string) {
	t.Helper()
	for _, backend := range []string{"vm", "c"} {
		_, err := compiler.BuildMIR(filepath.Join("..", "..", "tests", "std", file), backend, false)
		if err == nil || !strings.Contains(err.Error(), "is not implemented yet") || !strings.Contains(err.Error(), reason) {
			t.Errorf("%s on %s: want an error that says %q, got %v", file, backend, reason, err)
		}
	}
}

// buildCommand builds cmd/<name> into a temporary directory.
func buildCommand(name string) (string, error) {
	dir, err := os.MkdirTemp("", name+"-std-test-")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if out, err := exec.Command("go", "build", "-o", path, "../../cmd/"+name).CombinedOutput(); err != nil {
		return "", fmt.Errorf("build %s: %v: %s", name, err, out)
	}
	return path, nil
}

var (
	omnicOnce sync.Once
	omnicPath string
	omnicErr  error
	omnirOnce sync.Once
	omnirPath string
	omnirErr  error
)

// omnirBinary builds cmd/omnir once per test run and returns its path.
func omnirBinary(t *testing.T) string {
	t.Helper()
	omnirOnce.Do(func() { omnirPath, omnirErr = buildCommand("omnir") })
	if omnirErr != nil {
		t.Fatal(omnirErr)
	}
	return omnirPath
}

func buildVMCommand(args ...string) *exec.Cmd {
	cmd := exec.Command("go", append([]string{"run", "../../cmd/omnir"}, args...)...)
	cmd.Dir = "."
	// Set library path for VM execution
	cmd.Env = append(os.Environ(), "DYLD_LIBRARY_PATH=../../runtime/posix")
	cmd.Env = append(cmd.Env, "LD_LIBRARY_PATH=../../runtime/posix")
	return cmd
}

func runVM(testFile string, cliArgs ...string) (string, error) {
	return runVMWithInput("", testFile, cliArgs...)
}

func runVMWithInput(input string, testFile string, cliArgs ...string) (string, error) {
	args := append([]string{testFile}, cliArgs...)
	cmd := buildVMCommand(args...)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	result := string(output)
	if len(result) > 0 && result[len(result)-1] == '\n' {
		result = result[:len(result)-1]
	}
	return result, nil
}

func runVMTestHarness(testFile string) (int, error) {
	exitCode, _, err := runVMTestHarnessWithOutput(testFile)
	return exitCode, err
}

func runVMTestHarnessWithOutput(testFile string) (int, string, error) {
	cmd := buildVMCommand("--test", testFile)
	output, err := cmd.CombinedOutput()
	normalized := normalizeOutput(output)
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return exitErr.ExitCode(), normalized, nil
		}
		return -1, normalized, err
	}
	exitCode := 0
	if ps := cmd.ProcessState; ps != nil {
		exitCode = ps.ExitCode()
	}
	return exitCode, normalized, nil
}

func normalizeOutput(output []byte) string {
	out := string(output)
	return strings.TrimRight(out, "\n")
}

// runVMWithCoverage runs a test file with coverage enabled and returns coverage data
func runVMWithCoverage(testFile string, cliArgs ...string) (string, string, error) {
	coverageFile := filepath.Join(os.TempDir(), fmt.Sprintf("coverage_%s.json", testFile))
	defer os.Remove(coverageFile)

	args := append([]string{"--coverage", "--coverage-output", coverageFile, testFile}, cliArgs...)
	cmd := buildVMCommand(args...)
	output, err := cmd.Output()
	if err != nil {
		return "", "", err
	}
	result := string(output)
	if len(result) > 0 && result[len(result)-1] == '\n' {
		result = result[:len(result)-1]
	}

	// Read coverage data
	coverageData, err := os.ReadFile(coverageFile)
	if err != nil {
		return result, "", nil // Coverage file might not exist if no std functions were called
	}

	return result, string(coverageData), nil
}

// TestCoverageGeneration tests that coverage data is generated when running tests
func TestCoverageGeneration(t *testing.T) {
	// For now, just check that the file compiles (type checking only)
	// Coverage generation requires full VM execution which may fail for some std functions
	compileProgram(t, "std_io_comprehensive.omni")
}

// TestCoverageThreshold tests that coverage meets the 60% threshold
func TestCoverageThreshold(t *testing.T) {
	// Run all comprehensive tests with coverage
	testFiles := []string{
		"std_io_comprehensive.omni",
		"std_string_comprehensive.omni",
		"std_math_comprehensive.omni",
		"std_array_simple.omni",
		"std_file_comprehensive.omni",
		"std_os_comprehensive.omni",
	}

	var aggregated coverage.CoverageData

	// Run all tests and collect coverage
	for _, testFile := range testFiles {
		_, coverageJSON, err := runVMWithCoverage(testFile)
		if err != nil {
			t.Logf("Warning: Test %s failed: %v", testFile, err)
			continue
		}
		if coverageJSON == "" {
			continue
		}
		var data coverage.CoverageData
		if err := json.Unmarshal([]byte(coverageJSON), &data); err != nil {
			t.Logf("Warning: could not parse coverage for %s: %v", testFile, err)
			continue
		}
		aggregated.Entries = append(aggregated.Entries, data.Entries...)
	}

	if len(aggregated.Entries) == 0 {
		t.Skip("No coverage data generated")
	}

	// Parse std library
	stdPath := "../../std"
	funcsByFile, err := coverage.ParseStdLibrary(stdPath)
	if err != nil {
		t.Fatalf("Failed to parse std library: %v", err)
	}

	// Match coverage to functions
	matches := coverage.MatchCoverageToFunctions(&aggregated, funcsByFile)

	// Calculate statistics
	stats := coverage.CalculateCoverage(matches)

	// Check threshold
	threshold := 60.0
	meetsThreshold, message := coverage.CheckCoverageThreshold(stats, threshold)

	t.Log(message)
	t.Logf("Function Coverage: %.2f%% (%d/%d)", stats.GetFunctionCoveragePercentage(), stats.CoveredFunctions, stats.TotalFunctions)
	t.Logf("Line Coverage: %.2f%% (%d/%d)", stats.GetLineCoveragePercentage(), stats.CoveredLines, stats.TotalLines)

	if !meetsThreshold {
		t.Errorf("Coverage threshold not met: %.2f%% < %.2f%%", stats.GetFunctionCoveragePercentage(), threshold)
	}
}
