package vm

import (
	"fmt"
	"math"
	"sync"
)

// std.test and std.assert behave and print exactly like the C runtime
// (omni_test_start, omni_test_end, omni_assert*, omni_test_summary in
// runtime/omni_rt.c): a test passes only if end() is told it passed and no
// assertion failed since start(), and summary() reports the counts.
var stdTest struct {
	mu            sync.Mutex
	total, passed int
	currentFailed bool
}

func testStart(name string) {
	stdTest.mu.Lock()
	stdTest.currentFailed = false
	stdTest.mu.Unlock()
	fmt.Printf("Running test: %s\n", name)
}

func testEnd(name string, passed bool) {
	stdTest.mu.Lock()
	stdTest.total++
	ok := passed && !stdTest.currentFailed
	if ok {
		stdTest.passed++
	}
	stdTest.mu.Unlock()
	if ok {
		fmt.Printf("✓ %s PASSED\n", name)
	} else {
		fmt.Printf("✗ %s FAILED\n", name)
	}
}

// testAssertFailed prints a failed assertion and fails the current test.
func testAssertFailed(text string) {
	stdTest.mu.Lock()
	stdTest.currentFailed = true
	stdTest.mu.Unlock()
	fmt.Printf("  ASSERTION FAILED: %s\n", text)
}

// testAssertEq compares like the C backend, which picks omni_assert_eq_string,
// omni_assert_eq_float or omni_assert_eq_int from the static type of the
// first argument (the second if the first is unknown).
func testAssertEq(expected, actual Result, message string) {
	kind := expected.Type
	if kind == "" || kind == "<infer>" {
		kind = actual.Type
	}
	switch kind {
	case "string":
		e, a := stringFromResult(expected), stringFromResult(actual)
		if e != a {
			testAssertFailed(fmt.Sprintf("%s (expected: \"%s\", actual: \"%s\")", message, e, a))
		}
	case "float", "double":
		e, _ := toFloat(expected)
		a, _ := toFloat(actual)
		if math.Abs(e-a) > 1e-9 {
			testAssertFailed(fmt.Sprintf("%s (expected: %f, actual: %f)", message, e, a))
		}
	default:
		e, a := assertInt(expected), assertInt(actual)
		if e != a {
			testAssertFailed(fmt.Sprintf("%s (expected: %d, actual: %d)", message, e, a))
		}
	}
}

// assertInt converts like the C helper's int32_t parameters: bools are 0/1.
func assertInt(r Result) int32 {
	if b, ok := r.Value.(bool); ok {
		if b {
			return 1
		}
		return 0
	}
	if n, err := toInt(r); err == nil {
		return int32(n)
	}
	if f, err := toFloat(r); err == nil {
		return int32(f)
	}
	return 0
}

func testSummary() int {
	stdTest.mu.Lock()
	total, passed := stdTest.total, stdTest.passed
	stdTest.mu.Unlock()
	fmt.Printf("\nTest Summary: %d/%d tests passed\n", passed, total)
	if passed == total {
		fmt.Printf("All tests passed! ✓\n")
		return 0
	}
	fmt.Printf("Some tests failed! ✗\n")
	return 1
}
