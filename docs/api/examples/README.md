# OmniLang Examples

- [Getting Started](getting-started.md): hello world, variables, functions,
  control flow, strings, math. Each example is checked on both backends.

More runnable programs:

- `omni/examples/` (small demos) and `omni/examples/projects/` (larger
  programs, run by `examples/projects/run_all.sh`)
- `omni/examples/baremetal/`: freestanding kernels booted in QEMU
  ([`docs/freestanding.md`](../../freestanding.md))
- `omni/tests/differential/testdata/`: programs with golden output, run on
  every backend by the differential tests

## Running examples

```bash
cd omni
./bin/omnir examples/hello_std.omni                         # VM
./bin/omnic examples/hello_std.omni -o /tmp/hello && /tmp/hello   # native executable
./bin/omnic -backend vm -emit mir examples/hello_std.omni   # write MIR to examples/hello_std.mir
```

Building from source needs Go and a C compiler; see `omni/README.md`.
