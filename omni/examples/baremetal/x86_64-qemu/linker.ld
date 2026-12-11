/* Physical == virtual: the bootstrap identity-maps the first 1 GiB. */
ENTRY(_start)

SECTIONS
{
    . = 1M;

    .text : ALIGN(4K)
    {
        KEEP(*(.multiboot))
        *(.text .text.*)
    }

    .rodata : ALIGN(4K) { *(.rodata .rodata.*) }
    .data   : ALIGN(4K) { *(.data .data.*) }
    .bss    : ALIGN(4K) { *(COMMON) *(.bss .bss.*) }

    . = ALIGN(4K);
    __heap_start = .;
    . += 1M;
    __heap_end = .;

    /DISCARD/ : { *(.comment) *(.note*) *(.eh_frame*) }
}
