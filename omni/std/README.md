# OmniLang Standard Library

This directory holds the standard library sources. The authoritative list of
public functions, their signatures and their status on each backend (VM
runtime, C runtime, OmniLang body, or not implemented) is
[`docs/STDLIB.md`](../../docs/STDLIB.md), generated from these files by
`OMNI_STDLIB_INVENTORY=1 go test ./tests/stdlib`. Usage documentation for
the main modules is in [`docs/api/stdlib/`](../../docs/api/stdlib/).

## Modules

| Module | File | Contents |
|---|---|---|
| `std` | `std.omni` | imports the modules below; `assert`, `panic`, conversions (`int_to_string`, `string_to_int`, ...) |
| `std.io` | `io/print.omni` | `print`, `println`, `read_line` |
| `std.math` | `math/math.omni` | integer and float math, trigonometry, logarithms, `clamp`, `lerp`, ... |
| `std.string` | `string/string.omni` | searching, trimming, case, splitting/joining, padding, encoding, escaping |
| `std.array` | `array/array.omni` | `length`, `append`, `insert`, `remove`, `slice`, `concat`, ... |
| `std.collections` | `collections/collections.omni` | `map<string,int>` helpers; sets, queues, stacks, lists and trees are declared but not implemented |
| `std.algorithms` | `algorithms/algorithms.omni` | sorting and searching on `array<int>`, distances; generic helpers are VM-only |
| `std.os` | `os/os.omni` | arguments and flags, environment, process ids, files and directories |
| `std.file` | `file/file.omni` | handle-based file I/O |
| `std.time` | `time/time.omni` | `Time`, `Duration`, timestamps, sleeping, formatting |
| `std.log` | `log/log.omni` | leveled logging to stderr |
| `std.network` | `network/network.omni` | IP and URL parsing; HTTP client (VM only); sockets (C only) |
| `std.web` | `web/web.omni` | Types of an HTTP server that does not exist yet; validators and escaping work in compiled programs (`web/README.md`) |
| `std.test`, `std.testing` | `test/`, `testing/` | test harness used by test programs (both backends) |
| `std.dev` | `dev/dev.omni` | file-watch helpers |

`math/math_simple.omni` is not part of `std.math` (it is not loaded by
`import std.math`).

## Usage

```omni
import std

func main():int {
    std.io.println("Hello, World!")
    let result:int = std.math.max(10, 20)
    std.io.println(result)
    return 0
}
```

`import std.io` makes the module available both as `std.io` and as `io`;
`import std.io as io` names the alias explicitly.

## Status and the no-stub policy

A std function is either implemented on a backend (natively in the VM or
the C runtime, or by its OmniLang body here) or tagged
`// @unimplemented: <reason>` (`@unimplemented(vm)` / `@unimplemented(c)`
for one backend). Calling a tagged function is a compile-time error, for
example `std.string.matches is not implemented yet ...: regular expressions
have no implementation yet; see docs/STDLIB.md`. `go test ./tests/stdlib`
fails if any function would silently run a placeholder body.

## Adding a function

1. Declare it in the module file, with an OmniLang body or a native
   implementation in the VM (`internal/vm`) and/or the C runtime
   (`runtime/omni_rt.c`).
2. If a backend cannot support it yet, tag it `@unimplemented(...)` with a
   reason.
3. Add a test (`tests/std`, `tests/differential/testdata`).
4. Regenerate `docs/STDLIB.md` with
   `OMNI_STDLIB_INVENTORY=1 go test ./tests/stdlib`.
