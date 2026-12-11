# Memory audit of compiled programs (AddressSanitizer + LeakSanitizer)

Status of hosted C programs with respect to memory errors and leaks. The
memory model is described in [ADR-004](adr/ADR-004-memory-model.md). Until
reference counting lands, the hosted runtime deliberately never frees
strings, array buffers, maps or legacy (std) struct objects. This audit
separates those by-design leaks from real bugs.

## How to reproduce

```bash
cd omni && scripts/asan_linux.sh /tmp/omni-asan   # needs docker
```

The script turns every program in `tests/differential/testdata` and
`examples/projects` into C with `omnic -emit c`. In a `debian:stable-slim`
container it then compiles each one with the runtime using
`clang -fsanitize=address -g` and runs it in its own directory with
`ASAN_OPTIONS=detect_leaks=1`. Per-program reports and `summary.txt` go to
the output directory. LeakSanitizer is not available on macOS, which is why
the script uses Linux.

## Results (2026-12, `debian:stable-slim` arm64, Debian's clang)

| Run | Programs | ASan errors | Leak reports | Leaked bytes at exit |
|---|---|---|---|---|
| Before the fixes below | 57 | 1 (SEGV) | 2311 | 94,858 |
| After the fixes | 57 | 0 | 1910 | 77,084 |
| After merging main (typed pointers, std.testing on C) | 60 | 0 | 1675 | 70,502 |

No heap overflow, use-after-free or double free was reported. Every program
exits with its expected status: 0, 101 for the panic tests, or the status
its golden file states.

Top leak allocation sites in the latest run, by number of leak reports:

| Site | Reports | Classification |
|---|---|---|
| `omni_strcat` (string `+`, interpolation) | 777 | by design: strings are never freed (ADR-004 item 3) |
| `omni_substring` | 623 | by design (strings) |
| `omni_slice_new` (array literals, std.array results) | 53 | by design: array buffers |
| `omni_struct_set_*_field`, `omni_struct_create` (std/legacy structs) | ~140 | by design: legacy struct objects. Program-declared structs are C values and do not allocate |
| `omni_int_to_string` | 14 | by design: conversions stored in variables or passed to functions; per-call temporaries are fixed (below) |
| `omni_map_*` | ~30 | by design: maps |
| `omni_throw` | 8 | by design: exception messages |
| `omni_to_lower/upper`, `omni_read_file`, encoders | <15 | by design (strings) |

The largest totals are `project_json` (667 reports, 30 KB) and
`stdlib_time` (187). Every leak is memory still reachable or lost at process
exit. Nothing grows without bound except in loops that build strings, which
is the expected cost of the current model.

## Fixed

* **Real bug: NULL dereference.** `std.os.getenv` of an unset variable
  returned NULL in C but `""` on the VM, so `getenv("TMPDIR") + "/x"`
  crashed (`strcat` on NULL; this showed up only on Linux, where TMPDIR is
  unset). `omni_getenv` now returns `""` and a copy of the value (the
  pointer from `getenv` is invalidated by a later `setenv`), and
  `omni_strcat` treats NULL as `""`.
* **Cheap fix: per-call temporaries.** `println(x)` and `"s" + x` for
  non-string `x` allocated a temporary string on every call. It was "freed"
  by cleanup code emitted after the function's `return`, which never ran.
  The temporary is now freed right after its single use: 283 + 56 + 36 + 20
  + 12 leak reports from `omni_int/float/bool/long/char_to_string` are gone.
* The previous std round fixed overruns that this audit would also have
  caught: base64 encoding of 1–2 byte inputs and `escape_shell`.

## Not covered

* Programs that panic exit through `exit()`. LeakSanitizer still runs at
  exit, so their leaks are included.
* The VM. It is Go code, and its memory safety is Go's.
* Freestanding programs, which have no heap.
