# Standard Library Implementation Status

This file is superseded by [`docs/STDLIB.md`](../../docs/STDLIB.md), which
lists every public std function with its status on the VM and the C backend
and is generated from the sources:

```bash
cd omni
OMNI_STDLIB_INVENTORY=1 go test ./tests/stdlib
```

The previous hand-maintained list described stubs that silently returned
default values; that no longer happens (unimplemented functions are a
compile-time error, see `std/README.md`).
