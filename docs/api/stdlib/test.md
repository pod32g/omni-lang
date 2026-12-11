## std.test

Thin wrappers around the runtime test harness, available on both backends. Usually used indirectly via `std.testing`.

### Functions

| Function | Description |
| -------- | ----------- |
| `start(name:string)` | Begin a named test case. |
| `end(name:string, passed:bool)` | Mark the active test as passed/failed. |
| `summary():int` | Print `Test Summary: P/N tests passed` and return the number of failed tests. |

