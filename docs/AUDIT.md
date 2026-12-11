# OmniLang engineering audit (December 2026)

Baseline commit: `0bbb5bd` (main). Host: macOS 27 arm64 (Apple M4 Pro), Go
1.26.5, Apple clang 21.0.0, Rust via rustup, QEMU (Homebrew), Homebrew LLVM/lld 21.
Every claim below was checked by building and running code; commands are in
`docs/BACKLOG.md` or the referenced tests.

## Baseline

| Item | Result |
|---|---|
| Build (`make build`) | OK, 21 s cold (Go + Rust bridge) |
| Test suite (`go test ./...`) | 1215 passed, 0 failed, 7 skipped, about 10 s |
| Hello world executable (C backend) | 7,974,256 bytes, then **164,112** after the coverage-table fix (`e2e2b07`) |
| Compile time, small program, C backend | about 0.2 s at O0, 0.45 s at O2 (dominated by compiling the 7.5k-line runtime C file every time) |
| Repository hygiene | 49 compiled Mach-O executables (179 MB) were tracked in git, and every e2e run rewrote them |

The tests passing did not mean the compiler was correct. Several of the
miscompilations below are invisible to the existing suite.

## Subsystem classification

| Subsystem | Status | Evidence |
|---|---|---|
| Lexer | Partially functional | Validates escapes, reports positions; no literal range checks (fuzzing in progress). |
| Parser | Partially functional | Error recovery exists; `docs/spec/grammar.md` described a much smaller language than the parser accepts. |
| Type checker | Partially functional | Good diagnostics with source excerpts. Integer literals cannot initialize `long`/`byte` (`var x:long = 0` is an error). Unknown `std.*` identifiers are typed as `void`/`int` by a heuristic. Errors are printed twice. |
| MIR | Partially functional; **unsound** | Not SSA: `assign` overwrites registers. Builder bugs: (1) a variable assigned in one branch is read through a value that exists only on that branch; (2) `var b = a` aliases `a`'s register, so mutating `b` mutates `a` (wrong output on both backends). `&&`/`\|\|` evaluate both operands. The verifier only checks structure. Constant folding was disabled because of (1). |
| C backend (hosted) | Partially functional | Works for the tested subset. Nondeterministic output (fixed `97cca10`). `long`, `byte`, `char` mapped to `omni_struct_t*`. Signed overflow is C UB. Programs print an extra `OmniLang program result: N` line. About 60 compiler warnings per program, including returns of stack addresses in std stubs. |
| C backend (freestanding) | **Verified functional** (new) | `internal/backend/cfree`; boots in QEMU at all opt levels (`tests/freestanding`). |
| Cranelift | **Placeholder** | Rust side lowers about 6 opcodes. On macOS it wrote a text file named `.o` and reported success (fixed to error, `e2e2b07`). `-emit exe` deleted the object and built with the C backend (now rejected). |
| VM (`omnir`) | Partially functional | Reference interpreter but 64-bit `int`, different float formatting from C; 290–430× slower than C (`bench/`); frames are Go maps. |
| Runtime (`omni_rt.c`, 7.5k lines) | Partially functional | Compiled from source into every executable. 7.7 MB static table in the data segment (fixed). Global state; no ownership model; strings leak in loops. |
| Async/await | **Blocking wrapper** | Promises are created already resolved (`omni_promise_create_*` sets `done = 1`); no threads, scheduler or event loop. Nothing runs concurrently. |
| Exceptions | Partially functional | `try/catch/throw` lowered via runtime; not audited in depth. |
| Standard library | Partially functional | Many functions are name-matched intrinsics in the C generator (`std/io/print.omni` bodies are empty stubs). `println` cannot print `long`. See `omni/std/IMPLEMENTATION_STATUS.md`. |
| Package tool (`omnipkg`) | Functional for packing | Only creates archives (no extraction, so no path traversal). |
| CLI | Partially functional | Options after the input file were silently ignored (fixed `97cca10`). |
| VS Code extension | Experimental | Separate TypeScript parser (`vscode/omni/src/server/parser.ts`), so diagnostics can disagree with the compiler. |
| Freestanding / systems | **Verified functional** (new) | `extern func`, `core.mem` intrinsics, `-target <arch>-unknown-none`, QEMU demo. |
| Cross-compilation (hosted) | Unsupported | Host only; non-host hosted targets now produce a diagnostic. |
| Windows | Unknown | Code paths exist (`bridge_windows.go`, `-DWINDOWS`); not built or tested. |

## Documentation versus reality

- README "Async/Await" and "Async I/O": operations are synchronous.
- README "Backends": Cranelift described as a native backend; it is a placeholder.
- `docs/spec/language-tour.md` shows `let long_val:long = 9223372036854775807`; that
  does not type-check (literals are `int`). It now works as `(long)9223372036854775807`.
- `docs/spec/grammar.md` was outdated (no `while`, `async`, `try`, lambdas, generics,
  unions, optional types).

See `docs/BACKLOG.md` for the prioritized work list and its status.

## Status at the end of the initiative

The table above describes the baseline. Each item in it was fixed,
re-classified or documented; see `docs/REPORT-2026-12.md` for the closing
status by area with evidence. In short: MIR, the C backend, the VM,
freestanding, cross-compilation, exceptions, the std inventory and the
tooling are verified on the tested subset; async remains synchronous;
Cranelift remains a placeholder; Windows is blocked on POSIX runtime
dependencies.
