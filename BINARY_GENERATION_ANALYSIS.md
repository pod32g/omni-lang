# Binary generation

> Updated December 2026. An earlier version of this file (an analysis from
> before the 2026 work) described Windows support, a working Cranelift
> backend on Linux and missing cross-compilation; those statements are no
> longer accurate and were removed. See git history for the old text.

Current references: [`docs/api/c-backend.md`](docs/api/c-backend.md),
[`docs/platforms.md`](docs/platforms.md),
[`docs/freestanding.md`](docs/freestanding.md),
[`docs/BENCHMARKS.md`](docs/BENCHMARKS.md).

## Backends and outputs

| Backend | Output (`-emit`) | Status |
|---|---|---|
| C (`-backend c`, default), hosted targets | `exe` (default), `c`, `asm` | primary backend; `obj`/`binary` are rejected for hosted targets |
| C, freestanding (`*-unknown-none`) | `obj` (default) | ELF relocatable object, no libc or runtime |
| VM (`-backend vm`) | `mir` | MIR text; programs run with `omnir` |
| Cranelift (`-backend clift`) | `obj` | experimental placeholder (a handful of opcodes, ADR-003); not available on macOS |

Pipeline: source → AST → type checker → MIR → MIR passes → C → system C
compiler (or zig/clang for cross targets) + runtime → executable.

## Hosted executables

* **Size**: a hello world is about 164–180 KB at `-O O0` and about 130 KB
  at `-O O2`/`Os` on arm64 macOS (it was 7.97 MB before a 7.7 MB table was
  removed from the data segment).
* **Dependencies**: the runtime is linked statically into every executable;
  on macOS the only dynamic dependency is `libSystem`.
* **Compile time**: about 0.1 s per executable, because the runtime object
  is compiled once and cached in `os.UserCacheDir()/omni/runtime`
  (`OMNI_NO_RUNTIME_CACHE=1` disables the cache).
* **Optimization**: `-O O0` (default) to `O3`, `Os`; passed to the C
  compiler and to the MIR optimizer.
* **Debug info**: `-g` passes `-g` to the C compiler.
* **Static linking**: `-static` on Linux; always on for `*-linux-musl`;
  rejected on macOS.
* **Cross-compilation**: `-target x86_64-linux-gnu|aarch64-linux-gnu|
  x86_64-linux-musl|aarch64-linux-musl|x86_64-apple-darwin` (needs zig, or
  clang with `OMNI_SYSROOT`); verified by running the binaries in Docker and
  under Rosetta.
* **Windows**: not supported (the runtime needs POSIX headers).
* **Shared libraries**: not supported.

## Freestanding objects

`omnic -target x86_64-unknown-none` / `aarch64-unknown-none` (or
`-freestanding`) produce ELF objects whose only undefined symbols are the
program's `extern` declarations. Example kernels boot in QEMU on both
architectures (`omni/examples/baremetal`).
