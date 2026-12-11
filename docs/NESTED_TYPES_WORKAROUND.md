# Nested generic types

**Status (December 2026): no workaround is needed for nested arrays.** The
parser splits `>>` into two `>` when it closes nested generics in
declarations, parameter lists and struct literal type arguments
([spec/grammar.md](spec/grammar.md#types)), so
`array<array<int>>` parses as written. Nested **maps** and arrays of maps
do not work yet (see below); this is a type checker / backend limitation,
not a parsing one, and type aliases do not help.

## What works (both backends)

```omni
import std.io as io

type IntArray = array<int>
type Matrix = array<IntArray>

func main():int {
    let matrix:array<array<int>> = [[1, 2], [3, 4]]
    io.println(matrix[1][0])
    let cube:array<array<array<int>>> = [[[1, 2], [3, 4]], [[5, 6], [7, 8]]]
    io.println(cube[1][1][0])
    let m2:Matrix = [[5, 6], [7, 8]]
    io.println(m2[0][1] + len(m2))
    return 0
}
```

Output:

```
3
7
8
```

## What does not work yet

* `map<string, map<string, int>>` with a nested map literal: the VM fails at
  run time (`map.init: invalid map type ...`) and the C backend generates C
  that does not compile.
* `array<map<string, array<int>>>` initialised from a literal is rejected by
  the type checker (`cannot assign []<map<string, []<int>>> to
  array<map<string, array<int>>>`).

* `map<string, S>` with a struct value type works on the VM, but the C
  backend reports `unsupported map get operation for type: map<string,S>`.

Until these are fixed, use a flat map with composite keys
(`let ages:map<string,int> = {"alice.age": 25}`), which works on both
backends. A struct field may itself be a map (`struct User { attrs:map<string,int> }`).
