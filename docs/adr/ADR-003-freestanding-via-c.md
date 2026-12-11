# ADR-003: Freestanding code generation through a dedicated C emitter and clang

Status: accepted (2026-12)

## Context

OmniLang should be usable for bare-metal work (TacOS). Generated code must not
depend on libc, the OmniLang runtime (`omni_rt.c`) or the OS. Existing
backends, as found in the audit:

- **Hosted C backend** (`internal/backend/c`, 6.4k lines): mature but tied to
  the runtime. Every program includes `omni_rt.h`, std stubs are emitted into
  each file, types such as structs are runtime objects (`omni_struct_t*`),
  `long`/`byte` were mapped to `omni_struct_t*`, and behaviour is selected by
  matching function names.
- **Cranelift** (`native/clift`): handles about six MIR opcodes; on macOS it
  wrote a text placeholder instead of an object; executables were silently
  built by the C backend.
- **VM**: an interpreter, not a code generator.

## Alternatives

1. Add a freestanding mode to the hosted C generator. Rejected: the runtime
   assumptions are spread through thousands of lines of name-based special
   cases. Guaranteeing that no runtime call leaks into the output would require
   auditing all of them, and any miss becomes a link error rather than a
   diagnostic.
2. Finish Cranelift and emit objects directly. Rejected for now: it needs
   complete MIR coverage, ABI lowering, object writing for ELF/Mach-O and
   runtime integration. That is a long project with no working base today.
3. **A small, strict MIR→C emitter (`internal/backend/cfree`) compiled by clang
   for `<arch>-unknown-none-elf`.** It supports an explicit subset and rejects
   everything else by name.
4. Emit assembly directly. Rejected: one backend per architecture plus
   register allocation, for no benefit over clang at this stage.

## Evidence

- Apple clang 21 produces x86-64 and AArch64 ELF relocatable objects from
  macOS without extra components; `ld.lld` (Homebrew) links them.
- The emitter is about 600 lines. The QEMU demo boots and passes all 17
  self-checks at O0/O1/O2/O3/Os, and the object's undefined symbols are
  exactly its `extern` declarations (`tests/freestanding`).

## Decision

Option 3. Freestanding targets use `cfree` + clang. Raw memory access is
provided by compiler intrinsics (`import core.mem`) rather than new syntax,
because the type system has no pointer dereference yet and intrinsics can be
replaced by typed pointers later without breaking programs. Calls into
assembly use a new `extern func` declaration.

## Trade-offs and consequences

- Two C emitters exist. They share MIR and the semantics specification, and the
  freestanding one is small enough to audit. Future work should move the hosted
  backend towards the same disciplined lowering, not the other way round.
- clang is required for freestanding builds (GCC would need per-target cross
  compilers). `OMNI_CC` allows overriding it.
- C is an intermediate language, so OmniLang semantics must be encoded without
  undefined behaviour: unsigned arithmetic, explicit division helpers, masked
  shifts, and `-fwrapv` as a second line of defence.
- Floating point is excluded until FPU/SSE initialization is part of the
  bootstrap contract.

## Migration

None. Hosted compilation is unchanged. `extern` becomes a keyword; no
existing source in the repository used it as an identifier.
