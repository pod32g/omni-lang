# Unit Testing in OmniLang

OmniLang tests are ordinary programs: `main` runs the checks and returns the
number of failures as its exit status. `std.testing` (and the lower-level
`std.test`) provide the bookkeeping and report, and work the same on the VM
and the C backend ([api/stdlib/testing.md](api/stdlib/testing.md),
[STDLIB.md](STDLIB.md#stdtesting)).

## Writing tests with std.testing

```omni
import std
import std.testing

func double(x:int):int {
    return x * 2
}

func main():int {
    var suite = std.testing.suite()
    suite = std.testing.equal_int(suite, "double", 84, double(42))
    suite = std.testing.equal_string(suite, "concat", "Hello World", "Hello" + " " + "World")
    suite = std.testing.equal_bool(suite, "compare", true, 10 > 5)
    suite = std.testing.equal_float(suite, "float", 0.3, 0.1 + 0.2)
    suite = std.testing.expect(suite, "array length", len([1, 2, 3]) == 3, "length should be 3")
    return std.testing.summary(suite)
}
```

Output on both backends (exit status 0; with a failing check the status is
the number of failures):

```
Running test: double
✓ double PASSED
Running test: concat
✓ concat PASSED
Running test: compare
✓ compare PASSED
Running test: float
✓ float PASSED
Running test: array length
✓ array length PASSED

Test Summary: 5 total, 5 passed, 0 failed
```

A failing check prints, for example, `✗ double FAILED` followed by
`  expected 84, got 42`. Each `std.testing` call returns the updated suite,
so keep it in a `var`.

`std.assert(condition, message)` prints `ASSERTION FAILED: <message>` when
the condition is false but does not stop the program or change the exit
status; prefer `std.testing`.

## Running tests

```bash
cd omni
./bin/omnir my_test.omni; echo $?                            # VM
./bin/omnic my_test.omni -o /tmp/my_test && /tmp/my_test     # native
./bin/omnir -test my_test.omni   # VM; also logs "N test(s) failed" when main returns N > 0
```

A CI loop only needs the exit status:

```bash
cd omni
for t in examples/unit_tests_*.omni; do
    ./bin/omnir "$t" > /dev/null || { echo "FAILED: $t"; exit 1; }
done
```

## Example test files

`omni/examples/basic_unit_test.omni` and `omni/examples/unit_tests_*.omni`
(`array`, `control_flow`, `functions`, `math`, `string`, `types`) use
manual `if` checks and pass on both backends. The compiler's own tests are
Go tests (`go test ./...` in `omni/`); `omni/tests/std/` and
`omni/tests/differential/testdata/` contain many more OmniLang programs with
expected output.
