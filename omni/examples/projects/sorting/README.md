# sorting

Insertion sort, Lomuto quicksort, top-down merge sort (each checked with
`is_sorted`), recursive binary search, a bounded stack, a ring-buffer queue,
and an open-addressing int→int hash table, all over fixed-size arrays.

| Backend | Status |
|---|---|
| C | pass |
| VM | fails: `unsupported instruction "index.assign"` (`a[i] = v` is not implemented in the VM) |

Workarounds (C):

- `len(a)` of an array parameter is `-1`, and `for x in a` over a parameter runs
  exactly once, so lengths are passed explicitly.
- A function named `bsearch` collides with `<stdlib.h>`, because C names are not
  mangled. It is renamed `binary_search`. (A user `abs` is silently replaced by
  libc's `abs`.)
- An `array<int>` struct field is read back as an int on C, so the build fails.
  Stack and queue storage is passed separately from their state structs.
- Quicksort's partition updates `i` without branching. The `if`-assigned `i`
  read after the loop is an uninitialised C temporary, which crashed with SIGBUS.
- `var k = lo` aliases `lo`, so the merge copy-back never ran. It uses `lo + 0`.
- `&&` is not short-circuit, so `j >= 0 && a[j] > key` reads `a[-1]`. A
  helper function guards it.
- Arrays can only be created from literals, so every buffer is a literal of zeros.
