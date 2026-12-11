<div align="center">
  <img src="assets/logo.png" alt="OmniLang Logo" width="150"/>

  # OmniLang Documentation
</div>

Start with the [Language Tour](spec/language-tour.md). For the exact rules,
read the [semantics specification](spec/semantics.md). For the current state
of the project, read the [December 2026 report](REPORT-2026-12.md).

## Language

| Document | Contents |
|---|---|
| [spec/language-tour.md](spec/language-tour.md) | Guided overview of the language |
| [spec/semantics.md](spec/semantics.md) | **Normative**: integer/float semantics, conversions, panics (exit status 101), exceptions, enums, structs as values, arrays, pointers |
| [spec/grammar.md](spec/grammar.md) | EBNF grammar matching the parser, including known parser rules (casts, statement headers) |
| [quick-reference.md](quick-reference.md) | Syntax cheat sheet |
| [ADVANCED_FEATURES.md](ADVANCED_FEATURES.md), [EXAMPLES.md](EXAMPLES.md) | Feature walkthroughs and examples |
| [STDLIB.md](STDLIB.md) | **Every std function and its status per backend** (implemented / not implemented) |
| [api/](api/) | API reference pages per std module |
| [UNIT_TESTING.md](UNIT_TESTING.md) | `std.testing` / `std.test` |

## Compiler, platforms and tooling

| Document | Contents |
|---|---|
| [platforms.md](platforms.md) | Host vs target support matrix (macOS, Linux gnu/musl, bare metal, Windows status) |
| [freestanding.md](freestanding.md) | Bare-metal compilation, `extern`, `core.mem`, pointers, QEMU examples |
| [spec/mir.md](spec/mir.md) | Intermediate representation, verifier rules, optimization passes |
| [tooling.md](tooling.md) | `omnils` language server, `omnifmt` formatter, editor setup |
| [MEMORY.md](MEMORY.md) | Memory audit (ASan/LSan) and known leaks |
| [BENCHMARKS.md](BENCHMARKS.md) | Benchmark method and results |

## Project status and decisions

| Document | Contents |
|---|---|
| [REPORT-2026-12.md](REPORT-2026-12.md) | What works, with evidence; remaining debt; roadmap |
| [AUDIT.md](AUDIT.md) | Baseline audit (December 2026) |
| [BACKLOG.md](BACKLOG.md) | Living prioritized backlog |
| [VALIDATION_FINDINGS.md](VALIDATION_FINDINGS.md) | Bugs found by real-world programs and their status |
| [adr/](adr/) | Architecture decisions (ADR-003 freestanding via C, ADR-004 memory model) |
| [ROADMAP.md](ROADMAP.md), [roadmap-visual.md](roadmap-visual.md), [RECENT_IMPROVEMENTS.md](RECENT_IMPROVEMENTS.md) | Historical (pre-December 2026); superseded by the report and backlog |

## Known limitations (summary)

- `async`/`await` run synchronously; there is no concurrency.
- The hosted runtime mostly never frees heap memory (see ADR-004).
- The Cranelift backend is a placeholder; use the C backend.
- Windows is not supported yet.
- Pointers are not supported by the VM backend.
- Missing language features: `match`, generic `array<T>` parameters,
  runtime-sized arrays.

## Common errors

- `undefined identifier "io"`: add `import std.io as io` (or `import std` and
  call `std.io.println`). The compiler suggests close names for typos.
- `string concatenation requires a string on the left-hand side`: write
  `"" + n + " items"` or use interpolation, `"${n} items"`.
- `cannot assign float to int`: there is no implicit narrowing; write `(int)x`.
- `std.x.y is not implemented yet (on the C backend)`: see
  [STDLIB.md](STDLIB.md) for which backend supports the function.
