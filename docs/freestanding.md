# Freestanding compilation

Status: **implemented and verified** for `x86_64-unknown-none` and
`aarch64-unknown-none`. Both example kernels boot in QEMU and pass their
self-checks (`omni/tests/freestanding`, `TestBootInQEMU`).

A freestanding program has no operating system, no libc, no OmniLang runtime
and no implicit entry point. The compiler still runs on a normal host; only the
generated code is freestanding.

```sh
omnic -target x86_64-unknown-none kernel.omni -o kernel.o   # ELF relocatable object
omnic -target x86_64-unknown-none -emit asm kernel.omni     # assembly
omnic -target x86_64-unknown-none -emit c   kernel.omni     # inspect the generated C
omnic -freestanding kernel.omni                             # <host-arch>-unknown-none
```

`-emit exe` is rejected: a bare-metal program needs a bootstrap and a linker
script that only you can provide. Link the object yourself (see
`omni/examples/baremetal/x86_64-qemu`).

## Toolchain

`omnic` lowers MIR to C with a dedicated emitter (`internal/backend/cfree`) and
invokes **clang** with `-target <arch>-unknown-none-elf -ffreestanding
-fno-builtin -nostdlib -fno-stack-protector -fno-pic -mgeneral-regs-only
-fwrapv` (+ `-mno-red-zone` on x86-64). Apple clang works. Override the
compiler with `OMNI_CC`. Linking needs `ld.lld`; booting the example needs
`llvm-objcopy` and `qemu-system-x86_64` (`brew install lld llvm qemu`).

The emitted C includes only `<stdint.h>` and `<stdbool.h>`, which clang
provides in freestanding mode. Every non-extern function becomes a global
symbol with its OmniLang name; the generated object's undefined symbols are
exactly the `extern` functions the program calls (verified by
`TestKernelObjectHasNoHiddenDependencies`). C compilers lower struct copies
and zero-initialisation to `memcpy`/`memset` calls even in freestanding mode,
so when a program uses structs the generated C also defines **weak**
byte-loop `memcpy` and `memset`; link a strong definition to replace them.

## Language subset

| Feature | Freestanding | Notes |
|---|---|---|
| `int` (32-bit), `long` (64-bit), `byte` (8-bit unsigned), `bool` | yes | two's complement wrapping |
| `+ - * / % & \| ^ << >>`, comparisons, `! && \|\|` | yes | see semantics below |
| `if`/`else`, `while`, `for`, `break`, `continue`, recursion | yes | |
| functions, `=>` bodies, direct calls | yes | C ABI of the target |
| `extern func` | yes | resolved by the linker |
| string literals | yes | pointer to static NUL-terminated bytes; only pass, `mem.str_addr` |
| casts between integer types / bool | yes | |
| `import core.mem` intrinsics | yes | freestanding only |
| `float`, `double` | no | no FPU/SSE state is assumed (`-mgeneral-regs-only`) |
| structs | yes | values with C layout, see below |
| string operations, arrays (incl. arrays of structs), maps, closures | no | need the runtime; compile-time error |
| `async`/`await`, `try`/`throw` | no | need a hosted executor / runtime |
| `import std...` | no | compile-time error |
| globals (top-level `let`/`var`) | yes | `static` storage (`omni_g_<name>`, not exported); constant initializers only |

Each unsupported construct produces a diagnostic naming the function and the
feature, e.g. `function f: arrays require the OmniLang runtime and are not
available on freestanding targets yet; use core.mem loads/stores on a memory
region`.

### Integer semantics

Identical to the language specification (`docs/spec/semantics.md`):
`+ - *` and unary `-` wrap; `/` and `%` truncate toward zero; `MIN / -1 ==
MIN`, `MIN % -1 == 0`; shift counts are masked to the type width; `>>` is
arithmetic for signed types. The generated C performs arithmetic in unsigned
types so it contains no signed-overflow undefined behaviour. Division by zero
executes `__builtin_trap()` (`ud2` on x86-64, `brk` on AArch64) because there
is no runtime to print a panic message.

Integer literals are `int` unless they are the direct operand of a cast:
`(long)5000000000`, `(byte)200`, `(int)0xFFFFFFFF` (hex/binary/octal literals
are bit patterns).

### `extern func`

```omni
extern func outb(port:int, value:int)
extern func inb(port:int):int
```

Declares a function implemented elsewhere (assembly, C) using the platform C
calling convention (System V AMD64 / AAPCS64). Parameter and return types must
have a C representation: `int`→`int32_t`, `long`→`int64_t`, `byte`→`uint8_t`,
`bool`→`bool`, `string`→`const char*`, `*T`→pointer, struct→`struct
omni_s_<Name>` by value. `extern` also works on
hosted targets with the C backend (e.g. `extern func abs(x:int):int` calls
libc); the VM reports an error if an extern function is called.

Conversely, every OmniLang function in a freestanding object can be called from
assembly or C under its own name with the same type mapping.

### Structs

Structs are **values** with C-compatible layout (ADR-004 item 1): a struct
becomes `struct omni_s_<Name>` with its fields in declaration order and the
target's natural alignment, so it matches the equivalent C struct:

```omni
struct Pair {            // struct omni_s_Pair { int64_t a; int64_t b; };
    a:long
    b:long
}
extern func combine(p:Pair):long          // passed by value per the C ABI
func make_pair(x:long):Pair => Pair{a: x, b: x * (long)2}
```

* Field types: `int`, `long`, `byte`, `bool`, `string`, pointers, and other
  structs by value (definitions are emitted in dependency order; a struct
  that contains itself by value is rejected — use a pointer).
* Assignment, `let`/`var` initialisation, argument passing and returns copy;
  `q.x = 1` changes only `q`, including nested fields (`q.inner.x = 1`).
* Structs may be parameters and results of `extern` functions and of
  functions called from assembly (SysV: a 16-byte struct of two integers is
  passed in two registers and returned in `rax:rdx`; checked by the x86-64
  example kernel and by a host-compiled ABI harness in `tests/freestanding`).
* Not yet: generic structs, float fields, arrays or maps as fields, arrays of
  structs, field access through pointers, struct globals. Each is a
  compile-time error.
* Field names that are C keywords get a trailing `_` in C (layout is
  unaffected).

### `core.mem` intrinsics

```omni
import core.mem          // or: import core.mem as m
mem.store16((long)0xB8000, 0x1F41)
let lsr:int = mem.load8(addr)
```

| Intrinsic | Effect |
|---|---|
| `load8/16/32(addr:long):int`, `load64(addr:long):long` | volatile load, zero-extended |
| `store8/16/32(addr:long, v:int)`, `store64(addr:long, v:long)` | volatile store of the low bits |
| `str_addr(s:string):long` | address of a string literal's bytes |
| `barrier()` | compiler barrier (`asm volatile("" ::: "memory")`) |
| `fence()` | full hardware fence (`__atomic_thread_fence(SEQ_CST)`) |

All loads and stores are volatile, which is correct for MMIO and conservative
(slower) for ordinary memory. Typed pointers with dereference are future work
(see `docs/BACKLOG.md`).

## Examples: booting in QEMU

`omni/examples/baremetal/aarch64-qemu` is the AArch64 counterpart: it runs on
QEMU `virt`, drives the PL011 UART only through `core.mem` MMIO, checks
AAPCS64 calls with stack-passed arguments, and reports `kmain`'s result as
QEMU's exit status through Arm semihosting.

`omni/examples/baremetal/x86_64-qemu` contains a Multiboot bootstrap
(`boot.S`, 32→64-bit transition, identity-mapped 1 GiB), a linker script with a
1 MiB heap region, and `kernel.omni`, which drives the serial port through
assembly `outb`/`inb`, writes the VGA text buffer through `core.mem`, runs a
bump allocator, is called from assembly with eight arguments (two on the
stack), passes a struct by value to assembly and returns one to it in
`rax:rdx`, and checks integer semantics. `./run.sh` builds and boots it and
compares the serial output with `expected_output.txt`; the same flow runs in
`go test ./tests/freestanding` (skipped when the tools are missing).
