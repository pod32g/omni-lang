/*
 * Minimal x86-64 bootstrap for OmniLang freestanding programs.
 *
 * Loaded by QEMU's built-in Multiboot (v1) loader (-kernel). Multiboot hands
 * over in 32-bit protected mode, so we: set up a stack, identity-map the first
 * 1 GiB with 2 MiB pages, enable PAE + long mode + paging, load a 64-bit GDT,
 * far-jump to 64-bit code and call kmain (written in OmniLang).
 *
 * Exports for OmniLang (System V AMD64 ABI):
 *   outb(port:int, value:int)      inb(port:int):int
 *   heap_base():long               heap_limit():long
 *   halt()
 *   asm_call_sum8():long           (calls OmniLang sum8 with 8 args)
 *   asm_pair_combine(p:Pair):long  (struct Pair {a,b:long} by value: rdi, rsi)
 *   asm_call_make_pair():long      (calls OmniLang make_pair, result in rax:rdx)
 */
    .set MB_MAGIC,    0x1BADB002
    .set MB_FLAGS,    0x0
    .set MB_CHECKSUM, -(MB_MAGIC + MB_FLAGS)

    .section .multiboot, "a"
    .align 4
    .long MB_MAGIC
    .long MB_FLAGS
    .long MB_CHECKSUM

    .section .bss
    .align 4096
pml4:   .skip 4096
pdpt:   .skip 4096
pd:     .skip 4096
stack_bottom:
    .skip 65536
stack_top:

    .section .rodata
    .align 8
gdt64:
    .quad 0                                   /* null */
    .quad (1<<43)|(1<<44)|(1<<47)|(1<<53)     /* 0x08: 64-bit code */
    .quad (1<<41)|(1<<44)|(1<<47)             /* 0x10: data */
gdt64_end:
gdt64_ptr:
    .word gdt64_end - gdt64 - 1
    .quad gdt64

    .section .text
    .code32
    .global _start
_start:
    cli
    mov $stack_top, %esp

    /* PML4[0] -> PDPT, PDPT[0] -> PD */
    mov $pdpt, %eax
    or  $0x3, %eax
    mov %eax, pml4
    mov $pd, %eax
    or  $0x3, %eax
    mov %eax, pdpt

    /* PD[i] = i * 2MiB | present | writable | huge, for i in 0..511 */
    xor %ecx, %ecx
1:  mov $0x200000, %eax
    mul %ecx
    or  $0x83, %eax
    mov %eax, pd(,%ecx,8)
    inc %ecx
    cmp $512, %ecx
    jne 1b

    mov $pml4, %eax
    mov %eax, %cr3

    mov %cr4, %eax              /* PAE */
    or  $(1<<5), %eax
    mov %eax, %cr4

    mov $0xC0000080, %ecx       /* EFER.LME */
    rdmsr
    or  $(1<<8), %eax
    wrmsr

    mov %cr0, %eax              /* PG | PE */
    or  $((1<<31)|1), %eax
    mov %eax, %cr0

    lgdt gdt64_ptr
    ljmp $0x08, $long_mode

    .code64
long_mode:
    mov $0x10, %ax
    mov %ax, %ds
    mov %ax, %es
    mov %ax, %ss
    xor %ax, %ax
    mov %ax, %fs
    mov %ax, %gs
    mov $stack_top, %rsp
    xor %rbp, %rbp

    call kmain                  /* OmniLang entry point; returns int in %eax */

    /* isa-debug-exit: QEMU exits with status (value << 1) | 1 */
    mov %eax, %edi
    call qemu_exit
    jmp halt

    .global qemu_exit
qemu_exit:
    mov %edi, %eax
    mov $0xf4, %dx
    outl %eax, %dx
    ret

    .global halt
halt:
    cli
2:  hlt
    jmp 2b

    .global outb
outb:                           /* outb(port=%edi, value=%esi) */
    mov %edi, %edx
    mov %esi, %eax
    outb %al, %dx
    ret

    .global inb
inb:                            /* inb(port=%edi) -> %eax */
    mov %edi, %edx
    xor %eax, %eax
    inb %dx, %al
    ret

    .global heap_base
heap_base:
    lea __heap_start(%rip), %rax
    ret

    .global heap_limit
heap_limit:
    lea __heap_end(%rip), %rax
    ret

    /* Calls the OmniLang function sum8(1,2,...,8): six args in registers,
     * two on the stack, exercising the full SysV argument-passing path. */
    .global asm_call_sum8
asm_call_sum8:
    push %rbp
    mov %rsp, %rbp
    push $8                     /* arg 8 (stack, pushed last-to-first) */
    push $7                     /* arg 7 */
    mov $1, %edi
    mov $2, %esi
    mov $3, %edx
    mov $4, %ecx
    mov $5, %r8d
    mov $6, %r9d
    call sum8
    leave
    ret

    /* asm_pair_combine(p:Pair):long. A 16-byte struct of two INTEGER-class
     * eightbytes is passed in two registers: p.a in %rdi, p.b in %rsi.
     * Returns p.a * 3 + p.b. */
    .global asm_pair_combine
asm_pair_combine:
    lea (%rdi,%rdi,2), %rax
    add %rsi, %rax
    ret

    /* Calls the OmniLang function make_pair(20), which returns a Pair by
     * value in %rax (a) and %rdx (b). Returns a * 1000 + b. */
    .global asm_call_make_pair
asm_call_make_pair:
    push %rbp
    mov %rsp, %rbp
    mov $20, %edi
    call make_pair
    imul $1000, %rax, %rax
    add %rdx, %rax
    leave
    ret
