# omni/: the OmniLang toolchain

Go module with the compiler, the VM, the C runtime and the standard
library. Project overview and documentation: the repository
[README](../README.md) and [`docs/`](../docs/).

## Build

Needs Go and a C compiler (clang or gcc).

```bash
make build-runtime                       # runtime/posix/libomni_rt.so
go build -o bin/omnic ./cmd/omnic
go build -o bin/omnir ./cmd/omnir
# or: make build   (also omnils, omnifmt, omnipkg; builds native/clift if cargo is present)
export DYLD_LIBRARY_PATH=$PWD/runtime/posix LD_LIBRARY_PATH=$PWD/runtime/posix
```

## Use

```bash
./bin/omnir examples/hello_std.omni                       # run on the VM
./bin/omnic examples/hello_std.omni -o /tmp/hello && /tmp/hello   # native executable via C
./bin/omnic -target x86_64-linux-musl prog.omni -o prog   # cross-compile (needs zig)
./bin/omnic -target x86_64-unknown-none kernel.omni -o kernel.o   # freestanding object
```

See [`docs/api/c-backend.md`](../docs/api/c-backend.md),
[`docs/platforms.md`](../docs/platforms.md),
[`docs/freestanding.md`](../docs/freestanding.md) and
[`docs/tooling.md`](../docs/tooling.md) (`omnils`, `omnifmt`).

## Test

```bash
make test                                   # go test ./... with a summary
go test ./tests/differential                # VM vs C against docs/spec/semantics.md
go test ./tests/stdlib                      # std no-stub policy
examples/projects/run_all.sh                # larger example programs
```

## Layout

| Path | Contents |
|---|---|
| `cmd/` | `omnic` (compiler), `omnir` (VM runner), `omnils` (language server), `omnifmt` (formatter), `omnipkg` (packager), `omnicover` |
| `internal/lexer`, `parser`, `ast`, `types` | frontend |
| `internal/mir`, `passes` | MIR builder, verifier and optimizations (`docs/spec/mir.md`) |
| `internal/vm` | MIR interpreter used by `omnir` |
| `internal/backend/c`, `cfree`, `cranelift` | hosted C backend, freestanding C emitter, experimental Cranelift bridge |
| `internal/compiler`, `target` | driver, toolchain and target selection |
| `runtime/` | C runtime (`omni_rt.c`, `omni_rt.h`) linked into compiled programs |
| `std/` | standard library sources (status: [`docs/STDLIB.md`](../docs/STDLIB.md)) |
| `examples/`, `tests/` | example programs, e2e/golden/differential/freestanding tests |
| `native/clift` | Rust Cranelift bridge (placeholder) |
