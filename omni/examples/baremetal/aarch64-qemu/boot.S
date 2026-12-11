/*
 * Minimal AArch64 bootstrap for OmniLang freestanding programs on QEMU's
 * "virt" machine. QEMU loads the ELF image and starts the CPU at _start in
 * EL1 with the MMU off. We set up a stack, call kmain (OmniLang) and report
 * its return value to QEMU through Arm semihosting (SYS_EXIT_EXTENDED), so
 * QEMU's exit status equals kmain's return value.
 *
 * Exports for OmniLang (AAPCS64):
 *   heap_base():long  heap_limit():long  asm_call_sum10():long
 */
    .section .text.boot, "ax"
    .global _start
_start:
    ldr x0, =stack_top
    mov sp, x0
    bl  kmain
    b   semihost_exit

/* semihost_exit(code = w0): SYS_EXIT_EXTENDED (0x20) with
 * ADP_Stopped_ApplicationExit (0x20026) and the exit code. */
semihost_exit:
    sxtw x2, w0
    ldr  x1, =0x20026
    adr  x3, exit_block
    stp  x1, x2, [x3]
    mov  x1, x3
    mov  w0, #0x20
    hlt  #0xf000
1:  wfe
    b    1b

    .text
    .global heap_base
heap_base:
    ldr x0, =__heap_start
    ret

    .global heap_limit
heap_limit:
    ldr x0, =__heap_end
    ret

/* Calls the OmniLang function sum10(1..10): eight arguments in w0-w7 and two
 * on the stack, exercising the full AAPCS64 argument-passing path. */
    .global asm_call_sum10
asm_call_sum10:
    stp x29, x30, [sp, #-32]!
    mov x29, sp
    mov w8, #9
    str w8, [sp, #16]
    mov w8, #10
    str w8, [sp, #24]
    add x9, sp, #16
    mov w0, #1
    mov w1, #2
    mov w2, #3
    mov w3, #4
    mov w4, #5
    mov w5, #6
    mov w6, #7
    mov w7, #8
    /* Outgoing stack arguments must be at the callee's incoming sp. */
    sub sp, sp, #16
    ldr w8, [x9]
    str w8, [sp]
    ldr w8, [x9, #8]
    str w8, [sp, #8]
    bl  sum10
    add sp, sp, #16
    ldp x29, x30, [sp], #32
    ret

    .data
    .balign 16
exit_block:
    .quad 0, 0

    .bss
    .balign 16
    .skip 65536
stack_top:
