package e2e

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The binaries under test, built from this source tree by TestMain: bin/omnic
// and bin/omnir may be older. They sit in bin/ because they find std/ and
// runtime/ next to the directory they are in.
const (
	omnicBin = "../../bin/omnic-e2e"
	omnirBin = "../../bin/omnir-e2e"
)

func TestMain(m *testing.M) {
	code := 1
	defer func() { os.Exit(code) }()
	for bin, pkg := range map[string]string{omnicBin: "../../cmd/omnic", omnirBin: "../../cmd/omnir"} {
		defer os.Remove(bin)
		if out, err := exec.Command("go", "build", "-o", bin, pkg).CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "go build %s: %v\n%s", pkg, err, out)
			return
		}
	}
	code = m.Run()
}

func TestHelloWorld(t *testing.T) {
	testFile := "hello_world.omni"

	expectExit(t, "vm", testFile, 42)

	// Test MIR generation
	if err := runCompiler(testFile, "vm", "mir", ""); err != nil {
		t.Errorf("MIR generation failed: %v", err)
	}

	// Test object file generation (skip on macOS due to Cranelift build constraints)
	// TODO: Re-enable when Cranelift backend is fully implemented
	// Currently disabled due to verifier errors in placeholder implementation
	if false && runtime.GOOS != "darwin" {
		if err := runCompiler(testFile, "clift", "obj", ""); err != nil {
			t.Errorf("Object generation failed: %v", err)
		}
	}
}

func TestArithmetic(t *testing.T) {
	testFile := "arithmetic.omni"

	expectExit(t, "vm", testFile, 72)
}

func TestConditional(t *testing.T) {
	testFile := "conditional.omni"

	expectExit(t, "vm", testFile, 1)
}

func TestLoop(t *testing.T) {
	testFile := "loop.omni"

	expectExit(t, "vm", testFile, 15)
}

func TestForClassic(t *testing.T) {
	testFile := "for_classic.omni"

	expectExit(t, "c", testFile, 10)

	// Test MIR generation
	if err := runCompiler(testFile, "vm", "mir", ""); err != nil {
		t.Errorf("MIR generation failed: %v", err)
	}
}

func TestForRange(t *testing.T) {
	testFile := "for_range.omni"

	expectExit(t, "c", testFile, 15)

	// Test MIR generation
	if err := runCompiler(testFile, "vm", "mir", ""); err != nil {
		t.Errorf("MIR generation failed: %v", err)
	}
}

func TestForNested(t *testing.T) {
	testFile := "for_nested.omni"

	expectExit(t, "c", testFile, 9)
}

func TestForEmpty(t *testing.T) {
	testFile := "for_empty.omni"

	expectExit(t, "c", testFile, 0)
}

// progResult is what a program run produces: its stdout and exit status.
// Per docs/spec/semantics.md main's int return value is the exit status and
// nothing else is printed on the program's behalf.
type progResult struct {
	stdout string
	exit   int
}

var libEnv = []string{
	"DYLD_LIBRARY_PATH=../../native/clift/target/release:../../runtime/posix",
	"LD_LIBRARY_PATH=../../native/clift/target/release:../../runtime/posix",
}

// runProg runs cmd and returns its stdout and exit status. A non-zero exit
// status is not an error; failing to start or being killed by a signal is.
func runProg(cmd *exec.Cmd) (progResult, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	res := progResult{stdout: strings.TrimSuffix(stdout.String(), "\n")}
	if err != nil {
		exitErr, ok := err.(*exec.ExitError)
		if !ok || exitErr.ExitCode() < 0 {
			return res, fmt.Errorf("%w\nstdout: %s\nstderr: %s", err, stdout.String(), stderr.String())
		}
		res.exit = exitErr.ExitCode()
	}
	return res, nil
}

func runVM(testFile string) (progResult, error) {
	absTestFile, err := filepath.Abs(testFile)
	if err != nil {
		return progResult{}, fmt.Errorf("failed to get absolute path for test file: %v", err)
	}
	if _, err := os.Stat(absTestFile); os.IsNotExist(err) {
		return progResult{}, fmt.Errorf("test file does not exist: %s", absTestFile)
	}
	cmd := exec.Command(omnirBin, absTestFile)
	cmd.Dir = "."
	cmd.Env = append(os.Environ(), libEnv...)
	return runProg(cmd)
}

func runCBackend(testFile string) (progResult, error) {
	compileCmd := exec.Command(omnicBin, "-backend", "c", "-emit", "exe", testFile)
	compileCmd.Dir = "."
	compileCmd.Env = append(os.Environ(), libEnv...)
	compileCmd.Env = append(compileCmd.Env, "PATH=/usr/bin:/bin:/usr/sbin:/sbin")
	compileOutput, err := compileCmd.CombinedOutput()
	if err != nil {
		return progResult{}, fmt.Errorf("compilation failed: %v\nOutput: %s", err, string(compileOutput))
	}

	// The executable is created next to the source file.
	executable := strings.TrimSuffix(testFile, ".omni")
	defer os.Remove(executable)
	runCmd := exec.Command("./" + executable)
	runCmd.Dir = "."
	runCmd.Env = append(os.Environ(), libEnv...)
	return runProg(runCmd)
}

// expectExit runs testFile on the given backend ("vm" or "c") and checks that
// it exits with status want (want is taken modulo 256 like the OS does).
func expectExit(t *testing.T, backend, testFile string, want int) {
	t.Helper()
	res := run(t, backend, testFile)
	if res.exit != want&0xff {
		t.Errorf("%s: %s: expected exit status %d, got %d (stdout %q)", backend, testFile, want&0xff, res.exit, res.stdout)
	}
}

// expectStdout runs testFile on the given backend and checks that it prints
// want (trailing newline trimmed) and exits with status 0.
func expectStdout(t *testing.T, backend, testFile string, want string) {
	t.Helper()
	res := run(t, backend, testFile)
	if res.stdout != want || res.exit != 0 {
		t.Errorf("%s: %s: expected stdout %q (exit 0), got %q (exit %d)", backend, testFile, want, res.stdout, res.exit)
	}
}

func run(t *testing.T, backend, testFile string) progResult {
	t.Helper()
	var (
		res progResult
		err error
	)
	if backend == "vm" {
		res, err = runVM(testFile)
	} else {
		res, err = runCBackend(testFile)
	}
	if err != nil {
		t.Fatalf("%s execution of %s failed: %v", backend, testFile, err)
	}
	return res
}

func runCompiler(testFile, backend, emit, output string) error {
	args := []string{"-backend", backend, "-emit", emit, testFile}
	if output != "" {
		args = append(args, "-o", output)
	}
	cmd := exec.Command(omnicBin, args...)
	cmd.Dir = "."
	// Inherit environment variables (including LD_LIBRARY_PATH for Cranelift backend)
	cmd.Env = os.Environ()

	// Capture both stdout and stderr for debugging
	output_bytes, err := cmd.CombinedOutput()
	if err != nil {
		// Print the actual error output for debugging
		fmt.Printf("Compiler error output: %s\n", string(output_bytes))
		return fmt.Errorf("compiler failed: %v, output: %s", err, string(output_bytes))
	}
	return nil
}

// Array tests (both VM and C backends now supported!)
func TestArrayBasic(t *testing.T) {
	testFile := "array_basic.omni"

	expectExit(t, "vm", testFile, 20)

	expectExit(t, "c", testFile, 20)
}

func TestArrayArithmetic(t *testing.T) {
	testFile := "array_arithmetic.omni"

	expectExit(t, "vm", testFile, 45)

	expectExit(t, "c", testFile, 45)
}

func TestArrayStrings(t *testing.T) {
	testFile := "array_strings.omni"

	expectExit(t, "vm", testFile, 42)

	expectExit(t, "c", testFile, 42)
}

func TestArrayLen(t *testing.T) {
	testFile := "array_len.omni"

	expectExit(t, "vm", testFile, 5)

	expectExit(t, "c", testFile, 5)
}

func TestArrayMethod(t *testing.T) {
	testFile := "array_method.omni"

	expectExit(t, "vm", testFile, 5)

	expectExit(t, "c", testFile, 5)
}

func TestMapBasic(t *testing.T) {
	testFile := "map_basic.omni"

	expectExit(t, "vm", testFile, 95)

	expectExit(t, "c", testFile, 95)
}

func TestMapComprehensive(t *testing.T) {
	testFile := "map_comprehensive.omni"

	expectStdout(t, "vm", testFile, "274")

	expectStdout(t, "c", testFile, "274")
}

func TestStructBasic(t *testing.T) {
	testFile := "struct_basic.omni"

	expectExit(t, "vm", testFile, 10)

	expectExit(t, "c", testFile, 10)
}

func TestStructComprehensive(t *testing.T) {
	testFile := "struct_comprehensive.omni"

	expectExit(t, "vm", testFile, 30)

	expectExit(t, "c", testFile, 30)
}

func TestPhiLoop(t *testing.T) {
	testFile := "phi_test.omni"

	expectExit(t, "vm", testFile, 3)

	expectExit(t, "c", testFile, 3)
}

func TestPhiManual(t *testing.T) {
	testFile := "phi_manual.omni"

	expectExit(t, "vm", testFile, 3)

	expectExit(t, "c", testFile, 3)
}

func TestModulo(t *testing.T) {
	testFile := "modulo_test.omni"

	expectExit(t, "c", testFile, 1)
}

func TestNegation(t *testing.T) {
	testFile := "negation_test.omni"

	expectStdout(t, "c", testFile, "-5")
}

func TestLogicalNot(t *testing.T) {
	testFile := "logical_not_test.omni"

	expectExit(t, "c", testFile, 0)
}

func TestLogicalAnd(t *testing.T) {
	testFile := "logical_and_test.omni"

	expectExit(t, "c", testFile, 0)
}

func TestLogicalOr(t *testing.T) {
	testFile := "logical_or_test.omni"

	expectExit(t, "c", testFile, 1)
}

// New Features Tests

func TestStringOperations(t *testing.T) {
	testFile := "new_features/test_string_operations_comprehensive.omni"

	expectStdout(t, "vm", testFile, "String length: 13\nConcatenation: Hello, World!\nSubstring (0,5): Hello\nChar at 0: H\nStarts with 'Hello': true\nEnds with 'World!': true\nContains 'World': true\nIndex of 'World': 7\nLast index of 'l': 10\nTrim result: 'Hello World'\nTo upper: HELLO, WORLD!\nTo lower: hello, world!\nString equals: true\nString compare (Apple vs Banana): -1")
}

func TestMathUtilities(t *testing.T) {
	testFile := "new_features/test_math_utilities.omni"

	expectStdout(t, "vm", testFile, "Math and utilities test passed")
}

func TestFileIO(t *testing.T) {
	testFile := "new_features/test_file_comprehensive.omni"

	expectStdout(t, "vm", testFile, "File exists: 0\nFile size: -1\nFile open handle: 3\nBytes written: 13\nFile close result: 0\nFile exists after write: 1\nFile size after write: 13")
}

func TestBitwiseOperations(t *testing.T) {
	testFile := "new_features/test_bitwise_ops.omni"

	expectStdout(t, "vm", testFile, "12 & 10 = 8\n12 | 10 = 14\n12 ^ 10 = 6\n12 << 2 = 48\n12 >> 2 = 3\n~12 = -13\n(12 & 10) | 1 = 9")
}

func TestTypeCasting(t *testing.T) {
	testFile := "new_features/test_type_casting_comprehensive.omni"

	expectStdout(t, "vm", testFile, "int to float: 42\nfloat to int: 3\nint to string: 42\nfloat to string: 3.14\nbool to string: true\nstring to int: 123\nstring to float: 3.14\nstring to bool: true\nnested cast (float)(int)3.99: 3")
}

func TestLexicalPrimitives(t *testing.T) {
	testFile := "new_features/test_lexical_primitives.omni"

	expectStdout(t, "vm", testFile, "Null literal test passed\nHex 0xFF: 255\nHex 0x1A: 26\nHex 0x10_00: 4096\nBinary 0b1010: 10\nBinary 0b1111_0000: 240\nBinary 0b1: 1\nScientific 1.0e5: 100000\nScientific 2.5e-3: 0.0025\nScientific 1.23E+2: 123\nMixed sum: 100265")
}

func TestControlFlow(t *testing.T) {
	testFile := "new_features/test_control_flow.omni"

	expectStdout(t, "vm", testFile, "Testing while loop:\n  i = 0\n  i = 1\n  i = 2\n  i = 3\n  i = 4\nTesting break:\n  j = 0\n  j = 1\n  j = 2\nTesting continue:\n  k = 1\n  k = 2\n  k = 4\n  k = 5\nTesting break in while loop:\n  m = 0\n  m = 1\n  m = 2\n  m = 3")
}

func TestVariableShadowing(t *testing.T) {
	testFile := "new_features/test_variable_shadowing.omni"

	expectStdout(t, "vm", testFile, "Level 0 x: 1\nLevel 1 x: 2\nLevel 2 x: 3\nLevel 1 x after inner block: 2\nLevel 0 x after all blocks: 1\nOuter name: outer\nInner name (int): 42\nOuter name after block: outer\nInner mutable: 200\nInner mutable after assignment: 300\nOuter immutable: 100")
}

func TestFirstClassFunctions(t *testing.T) {
	testFile := "new_features/test_first_class_complete.omni"

	expectStdout(t, "vm", testFile, "15\n50\n12\n7")
}

func TestCollectionsOperations(t *testing.T) {
	testFile := "new_features/test_collections_operations.omni"

	expectStdout(t, "vm", testFile, "Collections operations test passed")
}

func TestArrayOperations(t *testing.T) {
	testFile := "new_features/test_array_operations.omni"

	expectStdout(t, "vm", testFile, "Array length: 5\nFirst element: 1\nThird element: 3\nSecond element: 2")
}

func TestErrorAssertions(t *testing.T) {
	testFile := "new_features/test_errors_assertions.omni"

	expectStdout(t, "vm", testFile, "Errors and assertions test passed")
}
