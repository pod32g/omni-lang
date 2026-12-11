/* QEMU virt: RAM starts at 0x40000000 (the device tree is placed there). */
ENTRY(_start)

SECTIONS
{
    . = 0x40100000;
    .text : { KEEP(*(.text.boot)) *(.text .text.*) }
    .rodata : ALIGN(16) { *(.rodata .rodata.*) }
    .data : ALIGN(16) { *(.data .data.*) }
    .bss : ALIGN(16) { *(COMMON) *(.bss .bss.*) }
    . = ALIGN(4096);
    __heap_start = .;
    . += 1M;
    __heap_end = .;
    /DISCARD/ : { *(.comment) *(.note*) *(.eh_frame*) }
}
