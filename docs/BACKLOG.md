# Engineering backlog

Living document; update when a task changes state. Priorities: P0 = trust
(correctness, reproducibility), P1 = native/systems capability, P2 = language
maturity, P3 = engineering quality. Status: done / in progress / todo / blocked.

## P0: trust

| Task | Status | Evidence / tests | Risks / notes |
|---|---|---|---|
| Untrack 49 committed executables | done (`b043e84`) | `git ls-files` contains no Mach-O/ELF outside vendor | — |
| Deterministic C output | done (`97cca10`) | 4 builds of every example/e2e program hash identically; `TestEmitCIsDeterministic` | — |
| CLI flags after the input file | done (`97cca10`) | `cmd/omnic/args_test.go` | — |
| MIR builder: branch-local assign results read after the branch | done (`4843c04`) | repro: `var t=7; if n>0 {t=t+1}; return t`; `bench/testdata/collatz.omni` | root cause of the disabled constant folding |
| MIR builder: `var b = a` aliases `a` | done (`4843c04`) | wrong output on VM and C | — |
| MIR verifier with dominance / def-use | done (`bd16205`) | `internal/passes/verify_test.go`, corpus of 498 programs | runs on every compile |
| Numeric semantics spec and backend parity (int32 wrap, div/mod, shifts, float printing) | done | `docs/spec/semantics.md` | VM used 64-bit int |
| Remove `OmniLang program result:` output; exit status = main's return value | done | — | e2e harness depends on it |
| `long`/`byte`/`char` mapped to `omni_struct_t*` in the hosted C backend | done | `extern func labs(x:long):long` fails to compile | — |
| Arrays lose their length when passed to functions (C: `len(xs)` = -1; VM and C sum wrong) | done (fat slices in C; VM `len` everywhere) | repro in ADR-004 | needs fat-pointer arrays (ADR-004 item 2) |
| `&&`/`\|\|` short-circuit | done (`5f5442b`) | MIR shows eager `and.bool` | builder change |
| Lexer/parser/checker crash-freedom (fuzzing) | done (6 crash/hang classes fixed; about 240M fuzz execs) | — | — |
| Executable size: 7.7 MB coverage table in the data segment | done (`e2e2b07`) | hello world 7.97 MB → 164 KB | — |
| Cranelift placeholder output reported as success | done (`e2e2b07`) | `TestDarwinBridgeReportsUnavailable` | — |

## P1: native and systems capability

| Task | Status | Evidence / tests | Notes |
|---|---|---|---|
| `extern func` (C ABI) | done (`e0cee3f`) | `internal/parser/extern_test.go`, freestanding tests | hosted C can call libc |
| Typed integer literals in casts (`(long)5000000000`) | done (`e0cee3f`) | `internal/types/intlit_test.go` | contextual typing still todo (P2) |
| `-target`, `-freestanding`, `-emit c/obj/asm` | done (`cb6bf00`) | `tests/freestanding` | hosted cross-targets rejected with a diagnostic |
| Freestanding C emitter (`cfree`) | done (`cb6bf00`) | ELF inspection, diagnostics tests | ADR-003 |
| `core.mem` intrinsics | done (`cb6bf00`) | QEMU demo VGA/heap checks | volatile only |
| QEMU bare-metal demo (serial, MMIO, allocator, asm↔Omni ABI) | done (`cb6bf00`) | `TestBootInQEMU`, `run.sh` at O0–Os | Multiboot1 + ELF32 rewrap |
| Global variables (all backends) | done for MIR/VM/freestanding (`12ac09c`); hosted C in progress (semantics stream) | `let`/`var` at top level fail in the MIR builder ("assignment to undefined variable") | needs MIR globals; constant initializers first |
| Structs as value types with C layout (all backends, then freestanding) | done for every struct (C, VM, freestanding) | ADR-004 item 1 | hosted structs are heap linked lists with reference semantics; VM lacks field assignment |
| Typed pointers + dereference (`*T`, `&x`) | done (hosted C + freestanding; VM rejects) | semantics.md §5b | `&local` deliberately unsupported (locals are registers) |
| Fixed-width integer types (`i8`..`u64`) | todo | — | only int/long/byte exist |
| AArch64 bare-metal boot test (QEMU virt) | todo | objects are generated and inspected | — |
| Cache the compiled runtime object (compile time) | done (0.58 s → 0.18 s at O2) | runtime C is recompiled per program | after semantics stream merges |
| Cranelift backend | deprioritized (ADR-003) | placeholder | revisit after MIR is sound |

| Hosted cross-compilation to Linux x86_64/aarch64 (gnu, musl) | done | `TestCrossELF`, `TestCrossDocker` (56/56 runs match in containers) | via zig cc; Windows blocked on POSIX-only runtime |

## P2: language maturity

| Task | Status | Notes |
|---|---|---|
| Contextual typing of integer literals (`var x:long = 0`) | done | checker and builder must agree; VM/C must honour const types |
| `println` for `long`/`byte` | done | — |
| Async: currently synchronous; document or implement a real executor | todo | README overstates |
| Memory model / ownership of strings and arrays | todo | runtime leaks; no documented ownership |
| Double-printed diagnostics | done | repo-wide regression test (`a6273a2`) |
| Std library: no silent stubs; per-backend inventory | done | `docs/STDLIB.md`, `TestNoSilentStubs`; `@unimplemented` tags give compile errors, also for C runtime functions that ignore a parameter |

| Exceptions: try/catch/finally/throw on VM and hosted C | done | 7 differential programs incl. C -O2; runtime panics not catchable; frees skipped on unwind (leak) |
| Enums, char casts, multi-line strings, int->float widening as explicit casts | done | differential corpus |
| Source formatter `omnifmt` | done | idempotent, AST- and comment-preserving, fuzzed; repository not yet reformatted (226 files would change) |

| Bugs found by the docs refresh (Dec 2026) | done | unknown std functions, `len(map)`, alias fields, nested maps, `std.os` arguments, `mean`/`median`; each has a differential fixture |
| `docs/spec/language-tour.md` showed `match`, `Result`, multiple `catch`, overloading | done | rewritten; `TestDocPrograms` compiles every documented program |

### Known gaps, each one a compile error today

| Gap | Today | What it needs |
|---|---|---|
| Generic functions on the C backend | `the generic function f is not supported by the C backend` | monomorphization; the checker already infers the type arguments |
| `any` and unions on the C backend | `storing values of type … is not supported by the C backend` | a tagged representation |
| Optionals | `T?` is a synonym of `T`; `null` is refused | a representation of "no value", and narrowing |
| Lambdas that capture | can be called, not stored or passed | an environment, and who frees it (memory model) |
| Runtime-size arrays, `a + [x]` | `std.array.append` copies the array each time | capacity, or a builder |
| `m["k"]++`, `xs[i]++` | `++` takes a variable; there is no `+=` | lowering of a place that is evaluated once |
| Float literals as `double` | `let d:double = 1.5` needs a cast | contextual typing, as for integer literals |
| Modules: variables in an imported module | refused | initialization order |
| Modules: two modules with the same file name in one program | refused | full module paths in names, below |
| Modules: a module known by two names has two sets of types (`t.Duration`, `std.time.Duration`) | refused as a mismatch | the same |
| Name resolution | imported declarations are copied under the importer's alias, and std aliases are rewritten afterwards | one step that resolves every name to its full module path |
| `std.web` | no server; the functions that need one are tagged | sockets on both backends, HTTP parsing, then routes |
| `std.collections` set, queue, stack, tree types | tagged | generic structs of std on both backends |
| `std.network` HTTP and DNS clients | tagged (the VM used to answer 501 or 200 without a request) | sockets on both backends; the C runtime has an unused client |
| `std.time` conversions and layouts, `std.array.shuffle`, `std.file.read` | tagged | a calendar; random numbers; a byte buffer type |
| Async | runs synchronously; async I/O on the VM only | a real executor, or removal |

Dead code to remove with the next change there: MIR operations `file.*`,
`test.*`, `assert.*` and `std.log.*`, which the builder does not emit but both
backends and their unit tests still have.

## P3: engineering quality

| Task | Status | Notes |
|---|---|---|
| Benchmark harness | done (`936e7a0`) | `bench/run.py` |
| VM performance (map-based frames, 290–430× slower than C) | done for now: 9–12× faster; next step would be unboxed ints | — |
| Differential testing VM vs C, random program generator | done (`tests/differential`; 4 backends, spec oracle, ASan/UBSan mode) | — |
| MIR optimizations behind -O1+ | done (`bd16205`) | constant/branch folding, unreachable blocks, jump threading, DCE; O0-vs-O2 equivalence over 311 programs |
| LSP reusing the Go frontend instead of the TypeScript parser | done | `cmd/omnils`: diagnostics, symbols, definition, hover, formatting |
| Grammar spec (EBNF) matching the parser | done | — |
