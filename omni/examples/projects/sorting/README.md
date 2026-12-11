# sorting

Insertion sort, Lomuto quicksort, top-down merge sort (each checked with
`is_sorted`), recursive binary search, a bounded stack, a ring-buffer queue,
and an open-addressing int→int hash table, all over fixed-size arrays.

| Backend | Status |
|---|---|
| C | pass |
| VM | pass |

No workarounds are left. Arrays can still only be created from literals,
so every buffer is a literal of zeros. Structs are values (ADR-004), so the
stack and queue operations return the updated struct.
