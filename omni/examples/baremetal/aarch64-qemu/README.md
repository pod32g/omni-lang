# OmniLang on bare metal (AArch64, QEMU virt)

The AArch64 counterpart of `../x86_64-qemu`. `boot.S` sets up a stack and
calls `kmain`. The kernel drives the PL011 UART at `0x09000000` purely
through `core.mem` memory-mapped I/O, checks integer semantics and AAPCS64
argument passing (ten arguments, two on the stack), and uses a heap region
from the linker script. `kmain`'s return value is passed to QEMU through Arm
semihosting, so QEMU's exit status is the number of failed checks.

```sh
omnic -target aarch64-unknown-none -O O2 kernel.omni -o kernel.o
clang -target aarch64-unknown-none-elf -c boot.S -o boot.o
ld.lld -T linker.ld -nostdlib -static boot.o kernel.o -o kernel.elf
qemu-system-aarch64 -machine virt -cpu cortex-a57 -kernel kernel.elf \
    -serial stdio -display none -semihosting-config enable=on,target=native -no-reboot
```

Automated by `go test ./tests/freestanding -run TestBootInQEMU`.
