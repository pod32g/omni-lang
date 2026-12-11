# Platforms

`omnic` runs on a **host** and compiles for a **target**. `-target <triple>`
selects the target; the default is the host. The VM (`omnir`) only runs on the
host. This page lists what is implemented and how each combination was
verified. "Executed" means programs were run and compared with the expected
output. "Inspected" means the binary was checked structurally (ELF headers,
program headers, symbols) without running it. "Untested" means it is expected
to work but nobody has run it.

## Targets

| Target (`-target`) | Kind | Toolchain used | Object format | Linking | libc |
|---|---|---|---|---|---|
| host (default) | hosted | system `gcc` (Apple clang on macOS) | host | host default (dynamic) | host |
| `x86_64-linux-gnu`, `aarch64-linux-gnu` | hosted, cross | `zig cc -target <arch>-linux-gnu` | ELF64, ET_EXEC (non-PIE) | dynamic, interpreter `/lib64/ld-linux-x86-64.so.2` / `/lib/ld-linux-aarch64.so.1` | glibc (symbols up to GLIBC_2.29) |
| `x86_64-linux-musl`, `aarch64-linux-musl` | hosted, cross | `zig cc -target <arch>-linux-musl` | ELF64, ET_EXEC | **static** (always) | musl, linked in |
| `x86_64-apple-darwin` (on arm64 macOS) | hosted, cross | Apple `clang -target x86_64-apple-macos11` | Mach-O x86_64 | dynamic (libSystem) | macOS SDK |
| `x86_64-unknown-none`, `aarch64-unknown-none` | freestanding | `clang` | ELF relocatable object | user-provided linker script | none (see `docs/freestanding.md`) |
| `x86_64-windows-gnu` | hosted | (rejected with a diagnostic) | n/a | n/a | n/a |

Triple syntax is `<arch>-[<vendor>-]<os>[-<env>]`. `arch` is `x86_64`
(alias `amd64`) or `aarch64` (alias `arm64`). `os` is `linux`, `darwin`
(alias `macos`), `windows` or `none`. `env` is `gnu` (the default on Linux)
or `musl`.

### Toolchain selection (hosted)

1. The target is the host: the system C compiler (`gcc` on PATH).
2. Otherwise, if `OMNI_SYSROOT` is set: `clang --target=<triple>
   --sysroot=$OMNI_SYSROOT -fuse-ld=lld` (untested).
3. Otherwise: `zig cc -target <zig triple>`. zig ships libc headers and
   libraries for Linux glibc and musl, so nothing else is needed. If zig is
   missing, `omnic` stops with "cross-compiling for <target> requires zig
   ... or clang with a target sysroot in OMNI_SYSROOT".

The runtime (`runtime/omni_rt.c`) is compiled for the target with that
target's platform macros (`-DLINUX`/`-DDARWIN`, `-DARCH_X86_64`/
`-DARCH_ARM64`), not the host's. The cached runtime object
(`os.UserCacheDir()/omni/runtime`) is keyed by the compiler driver
(including the target triple), its version, the runtime source and the
flags.

### Static and dynamic linking

* `*-linux-musl`: static by default (`-static`). Executables have no
  `PT_INTERP` and no `DT_NEEDED`, and they run on any Linux kernel of that
  architecture.
* `*-linux-gnu`: dynamic, needs glibc ≥ 2.29 at run time. `-static` is
  rejected because zig provides no static glibc; use musl instead.
* host: `-static` is passed to the system compiler. macOS rejects it.

### Not available on cross targets

The runtime is always compiled without `HAVE_LIBCURL`, on the host too, so
the `std.network` HTTP client functions are stubs in compiled programs on
every target. The VM is unaffected.

## Verification (2026-12, macOS 27.0.1 arm64 host, zig 0.16.0, Docker 29.9)

| Target | Verified by | Details |
|---|---|---|
| host aarch64-apple-darwin | executed | full test suite, differential tests (`tests/differential`) |
| x86_64-linux-gnu | executed + inspected | 14 corpus programs in `debian:stable-slim` (linux/amd64, emulated) match the golden outputs, including panics (exit 101). ELF: EM_X86_64, PT_INTERP, needs libc.so.6 |
| aarch64-linux-gnu | executed + inspected | same programs in `debian:stable-slim` (linux/arm64, native) |
| x86_64-linux-musl | executed + inspected | same programs in `alpine` (linux/amd64). ELF: no PT_INTERP, no shared libraries, no undefined symbols except the linker-defined `_DYNAMIC` |
| aarch64-linux-musl | executed + inspected | same programs in `alpine` (linux/arm64) |
| x86_64-apple-darwin | executed | same programs under Rosetta 2 (`arch -x86_64`) |
| `OMNI_SYSROOT` + clang | untested | |
| native Linux host (`omnic` running on Linux) | untested here | building `omnic` for Linux needs cgo and the Rust Cranelift bridge |
| x86_64-windows-gnu | does not build | `zig cc -target x86_64-windows-gnu` fails on the runtime: no `regex.h`, `sys/select.h`, `sys/socket.h`, `netdb.h`, ... (POSIX-only code paths). `omnic` rejects the target with that explanation. Porting needs `#ifdef _WIN32` alternatives (Winsock, a regex implementation). No Windows execution environment (wine) was available. |

How to re-run:

```bash
cd omni
go test ./tests/differential -run 'TestCross(ELF|Diagnostics|DarwinX86)'  # needs zig; Darwin test needs Rosetta
OMNI_TEST_DOCKER=1 go test ./tests/differential -run TestCrossDocker     # needs docker (pulls alpine, debian:stable-slim)
```

The first build for each zig target takes 10–50 s while zig builds its libc.
Later builds use zig's cache.
