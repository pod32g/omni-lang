#!/bin/sh
# Build the OmniLang bare-metal demo and boot it in QEMU.
#
#   ./run.sh            build, boot, compare serial output with expected_output.txt
#   OPT=O2 ./run.sh     choose the optimization level (default O2)
#
# Requires: omnic (../../../bin/omnic or OMNIC), clang, ld.lld, llvm-objcopy
# (or a GNU objcopy that supports elf32-i386) and qemu-system-x86_64.
# Tool locations can be overridden with OMNIC, CC, LD, OBJCOPY and QEMU.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
build="$here/build"
mkdir -p "$build"

find_tool() {
    # find_tool <name> [extra dirs...]: print the first match or nothing.
    name=$1; shift
    if command -v "$name" >/dev/null 2>&1; then command -v "$name"; return; fi
    for d in "$@"; do
        for cand in $d/$name; do
            if [ -x "$cand" ]; then echo "$cand"; return; fi
        done
    done
}

OMNIC=${OMNIC:-$here/../../../bin/omnic}
CC=${CC_FREESTANDING:-$(find_tool clang)}
LD=${LD:-$(find_tool ld.lld /opt/homebrew/opt/lld/bin '/opt/homebrew/opt/lld@*/bin' /usr/local/opt/lld/bin /usr/lib/llvm-*/bin)}
OBJCOPY=${OBJCOPY:-$(find_tool llvm-objcopy /opt/homebrew/opt/llvm/bin '/opt/homebrew/opt/llvm@*/bin' /usr/local/opt/llvm/bin /usr/lib/llvm-*/bin)}
[ -n "$OBJCOPY" ] || OBJCOPY=$(find_tool objcopy)
QEMU=${QEMU:-$(find_tool qemu-system-x86_64)}
OPT=${OPT:-O2}

for t in OMNIC CC LD OBJCOPY QEMU; do
    eval "v=\${$t:-}"
    if [ -z "$v" ] || [ ! -x "$v" ]; then
        echo "run.sh: required tool $t not found (set $t=/path/to/tool)" >&2
        exit 2
    fi
done

"$OMNIC" -q -O "$OPT" -target x86_64-unknown-none -o "$build/kernel.o" "$here/kernel.omni"
"$CC" -target x86_64-unknown-none-elf -c "$here/boot.S" -o "$build/boot.o"
"$LD" -T "$here/linker.ld" -nostdlib -static "$build/boot.o" "$build/kernel.o" -o "$build/kernel.elf"
# QEMU's Multiboot loader only accepts 32-bit ELF images; the bootstrap starts
# in 32-bit mode and all addresses are below 4 GiB, so re-wrap the image.
"$OBJCOPY" -O elf32-i386 "$build/kernel.elf" "$build/kernel32.elf"

set +e
perl -e 'alarm shift; exec @ARGV' 30 "$QEMU" -kernel "$build/kernel32.elf" \
    -serial stdio -display none -no-reboot \
    -device isa-debug-exit,iobase=0xf4,iosize=0x04 > "$build/serial.txt"
status=$?
set -e

cat "$build/serial.txt"
# isa-debug-exit makes QEMU exit with (code << 1) | 1; kmain returns 0 on success.
if [ "$status" -ne 1 ]; then
    echo "run.sh: QEMU exited with status $status (expected 1 = kmain returned 0)" >&2
    exit 1
fi
if ! diff -u "$here/expected_output.txt" "$build/serial.txt"; then
    echo "run.sh: serial output differs from expected_output.txt" >&2
    exit 1
fi
echo "run.sh: OK"
