## std.testing

Lightweight helpers for organizing and reporting OmniLang test suites. They work on both backends (VM intrinsics on `omnir`, OmniLang code in `omni/std/testing` when compiled; see [`docs/STDLIB.md`](../../STDLIB.md#stdtesting)) and print the same report to stdout. `omnir -test prog.omni` also logs `N test(s) failed` and exits with status 1 when `main` returns non-zero.

### Structures

| Name | Description |
| ---- | ----------- |
| `Suite` | Handle to a suite. Each call returns the updated suite, so keep it in a `var`. |

### Functions

| Function | Description |
| -------- | ----------- |
| `suite():Suite` | Create a brand new suite with zeroed counters. |
| `expect(state:Suite, name:string, condition:bool, message:string):Suite` | Record a boolean test outcome. Prints `Running test: <name>` and `✓ <name> PASSED`, or `✗ <name> FAILED` followed by the message. |
| `pass(state:Suite, name:string):Suite` | Convenience wrapper for a successful check. |
| `fail(state:Suite, name:string, message:string):Suite` | Convenience wrapper for a failed check. |
| `equal_int(state:Suite, name:string, expected:int, actual:int):Suite` | Assert that two integers match. |
| `equal_bool(state:Suite, name:string, expected:bool, actual:bool):Suite` | Assert that two booleans match. |
| `equal_string(state:Suite, name:string, expected:string, actual:string):Suite` | Assert that two strings match. |
| `equal_float(state:Suite, name:string, expected:float, actual:float):Suite` | Assert float equality with a default precision of 6 decimal places. |
| `equal_float_precision(state:Suite, name:string, expected:float, actual:float, precision:int):Suite` | Assert float equality with caller-provided precision. |
| `total(state:Suite):int` | Retrieve how many tests have been recorded. |
| `failures(state:Suite):int` | Retrieve how many tests have failed. |
| `summary(state:Suite):int` | Print `Test Summary: N total, P passed, F failed` and return the number of failed tests. |
| `passed(state:Suite):bool` | Convenience helper that returns `true` when no tests have failed. |
| `exit(state:Suite)` | Terminate the process with the number of failed tests as the exit status (no summary is printed). |

### Example

```omni
import std
import std.testing

func main():int {
    var suite = std.testing.suite()
    suite = std.testing.pass(suite, "initial setup")
    suite = std.testing.equal_int(suite, "addition", 4, 2 + 2)
    suite = std.testing.expect(suite, "boolean check", 1 < 2, "ordering should hold")

    let failed = std.testing.summary(suite)
    if failed == 0 {
        return 0
    }
    return failed
}
```

Output (both backends):

```
Running test: initial setup
✓ initial setup PASSED
Running test: addition
✓ addition PASSED
Running test: boolean check
✓ boolean check PASSED

Test Summary: 3 total, 3 passed, 0 failed
```

A failing `equal_int(suite, "addition", 5, 2 + 2)` prints
`✗ addition FAILED` and `  expected 5, got 4`.

