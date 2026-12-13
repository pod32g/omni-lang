# ADR-004: Memory model and value semantics

Status: items 1 and 2 (struct values, arrays with a length) are implemented on
all backends, also for generic structs and for structs in arrays and maps. Item 3
(reference counting) is a proposal: nothing of it exists, and the hosted runtime
still frees almost nothing. The table below describes the state before the
decision.

## Context: what the implementation does today

Facts verified on the hosted C backend and the VM:

| Kind | C backend representation | Observed semantics |
|---|---|---|
| `int`/`long`/`byte`/`bool`/`float` | C scalars | values (but `var b = a` aliased `a` because of a MIR builder bug) |
| `string` | `const char*`, `malloc`ed by concatenation and conversions | immutable; freed only for some temporaries; leaks in loops |
| `array<T>` | bare `T*` (`omni_array_t` exists in the runtime but is unused by codegen) | length known only where the generator tracked a literal. **Passing an array to a function loses its length:** `len(xs)` returns -1 and `for x in xs` iterates wrongly (VM is also wrong) |
| `map<K,V>` | `omni_map_t*` (runtime hash map) | reference; never freed |
| `struct` | `omni_struct_t*`, a heap linked list of named fields | **reference** semantics: `var q = p; q.x = 5` changes `p`, and callees mutate callers' structs. The VM does not support field assignment at all. |
| closures / promises | heap objects | promises are already-resolved values |

There is no documented ownership rule. Nothing is reclaimed except a few
temporaries. Field access goes through a name lookup in a linked list.

## Requirements

1. Hosted programs: memory safety for ordinary code, predictable performance,
   no mandatory tracing GC (project goal).
2. Freestanding programs: no implicit heap at all; allocation is explicit and
   programmer-controlled (already true: `cfree` rejects every heap-using
   construct).
3. C interoperability: structs must be able to match C layout for `extern`
   functions and MMIO.

## Options considered

- **Tracing GC** (Go, Java): simple for users, but needs a runtime with stack
  maps, conflicts with requirement 2, and is unjustified for the current scale.
- **Ownership and borrowing** (Rust): strongest guarantees, but needs a borrow
  checker. That is a large type-system project on top of a checker that still
  types several constructs heuristically.
- **Automatic reference counting** (Swift): deterministic, no pauses, works with
  a pluggable allocator, but needs compiler-inserted retain/release in MIR and
  cannot collect cycles.
- **Manual memory management plus allocator interfaces** (C, Zig, Odin): simplest
  runtime and ideal for freestanding code, but unsafe by default for hosted
  application code.
- **Arenas/regions** (Odin context allocator, request arenas): cheap and safe for
  batch programs, but unbounded growth in long-running servers.

## Proposed decision

1. **Structs are value types.** Assignment, parameter passing and returns copy
   them. Layout is C-compatible (declaration order, natural alignment). This
   matches C, Go, Swift and Rust structs, enables by-value structs in
   freestanding code and `extern` calls, and removes the heap allocation and
   name lookup per field access. Reference semantics, when wanted, come from
   pointers (`*T`, future dereference syntax).
2. **Arrays carry their length.** `array<T>` becomes a fat value
   `{T* data; int64 len; int64 cap}` in generated code, with value-header /
   shared-buffer semantics like Go slices, documented explicitly. Bounds
   checks stay on (panic with exit status 101 per `docs/spec/semantics.md`).
3. **Hosted heap objects (strings, array buffers, maps, closures) are reference
   counted** by compiler-inserted retain/release once MIR has explicit
   ownership points (after the MIR builder fixes and verifier land).
   Strings stay immutable. Until then the runtime keeps its leak-on-exit
   behaviour, which is acceptable for short-lived CLI programs and is
   documented as a limitation.
   The current leak profile (AddressSanitizer/LeakSanitizer over the test
   corpus) is in [docs/MEMORY.md](../MEMORY.md).
4. **Freestanding has no implicit allocation.** The language core needs no
   allocator. Programs bring their own (see the bump allocator in
   `examples/baremetal`). A future `core.alloc` interface (allocate/free
   function pair) would let array/string features be enabled in freestanding
   mode with a user-supplied allocator.

## Consequences and migration

- Item 1 changes observable behaviour of programs that rely on struct
  aliasing. That behaviour came from the implementation, was never
  specified, and the VM disagrees with it. Ship behind a release note.
- Item 2 requires reworking array lowering in the hosted C backend. It fixes
  the length-loss miscompilation, so it is a P0 correctness item, not an
  optimization.
- Item 3 is sequenced after MIR soundness. Reference counting on unsound MIR
  would turn today's miscompilations into use-after-free bugs.
