# OmniLang on bare metal (x86-64, QEMU)

A kernel written in OmniLang and booted by QEMU, with no operating system, libc
or OmniLang runtime involved.

| File | Purpose |
|---|---|
| `boot.S` | Multiboot header; 32→64-bit switch, identity paging, stack; calls `kmain`; exits QEMU via `isa-debug-exit`. Also exports `outb`, `inb`, `heap_base`, `heap_limit`, `asm_call_sum8`. |
| `linker.ld` | Loads at 1 MiB; defines a 1 MiB heap `__heap_start..__heap_end`. |
| `kernel.omni` | Serial driver, VGA MMIO, bump allocator, ABI and integer-semantics self-checks. |
| `expected_output.txt` | Serial console output of a successful boot. |
| `run.sh` | Build, boot (30 s timeout) and compare. |

```sh
make -C ../../.. build   # or: go build -o ../../../bin/omnic ../../../cmd/omnic
./run.sh                 # OPT=O0|O1|O2|O3|Os, default O2
```

Requirements: clang, ld.lld, llvm-objcopy (or a GNU objcopy that supports
`elf32-i386`), qemu-system-x86_64. On macOS: `brew install lld llvm qemu`.

The build is:

```sh
omnic -target x86_64-unknown-none -O O2 kernel.omni -o kernel.o
clang -target x86_64-unknown-none-elf -c boot.S -o boot.o
ld.lld -T linker.ld -nostdlib -static boot.o kernel.o -o kernel.elf
llvm-objcopy -O elf32-i386 kernel.elf kernel32.elf   # QEMU's Multiboot loader wants ELF32
qemu-system-x86_64 -kernel kernel32.elf -serial stdio -display none -no-reboot \
    -device isa-debug-exit,iobase=0xf4,iosize=0x04
```

QEMU exits with status `(kmain() << 1) | 1`, so 1 means every check passed.
