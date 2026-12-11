// Package freestanding tests the freestanding compilation profile:
// object generation, binary inspection, diagnostics, and (when the tools are
// installed) booting the bare-metal example in QEMU.
package freestanding

import (
	"bytes"
	"context"
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/omni-lang/omni/internal/compiler"
)

const exampleDir = "../../examples/baremetal/x86_64-qemu"

func requireClang(t *testing.T) {
	t.Helper()
	if os.Getenv("OMNI_CC") != "" {
		return
	}
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not found; freestanding compilation requires clang")
	}
}

func compileObj(t *testing.T, src, triple, emit string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	in := filepath.Join(dir, "prog.omni")
	if err := os.WriteFile(in, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	ext := map[string]string{"obj": ".o", "c": ".c", "asm": ".s"}[emit]
	out := filepath.Join(dir, "prog"+ext)
	err := compiler.Compile(compiler.Config{InputPath: in, OutputPath: out, Backend: "c", Emit: emit, OptLevel: "O2", Target: triple})
	return out, err
}

type objInfo struct {
	machine   elf.Machine
	typ       elf.Type
	undefined []string
	defined   map[string]bool
	sections  map[string]bool
}

func inspect(t *testing.T, path string) objInfo {
	t.Helper()
	f, err := elf.Open(path)
	if err != nil {
		t.Fatalf("not an ELF file: %v", err)
	}
	defer f.Close()
	info := objInfo{machine: f.Machine, typ: f.Type, defined: map[string]bool{}, sections: map[string]bool{}}
	for _, s := range f.Sections {
		info.sections[s.Name] = true
	}
	syms, err := f.Symbols()
	if err != nil {
		t.Fatalf("symbols: %v", err)
	}
	for _, s := range syms {
		if elf.ST_BIND(s.Info) != elf.STB_GLOBAL || s.Name == "" {
			continue
		}
		if s.Section == elf.SHN_UNDEF {
			info.undefined = append(info.undefined, s.Name)
		} else {
			info.defined[s.Name] = true
		}
	}
	sort.Strings(info.undefined)
	return info
}

// The kernel object must only depend on the symbols it declares extern: no
// libc (memcpy/memset/printf...), no OmniLang runtime (omni_*), no dynamic
// linking sections.
func TestKernelObjectHasNoHiddenDependencies(t *testing.T) {
	requireClang(t)
	src, err := os.ReadFile(filepath.Join(exampleDir, "kernel.omni"))
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{"O0", "O2", "Os"} {
		dir := t.TempDir()
		in := filepath.Join(dir, "kernel.omni")
		os.WriteFile(in, src, 0o644)
		out := filepath.Join(dir, "kernel.o")
		if err := compiler.Compile(compiler.Config{InputPath: in, OutputPath: out, Backend: "c", Emit: "obj", OptLevel: opt, Target: "x86_64-unknown-none"}); err != nil {
			t.Fatalf("%s: compile: %v", opt, err)
		}
		info := inspect(t, out)
		if info.machine != elf.EM_X86_64 || info.typ != elf.ET_REL {
			t.Errorf("%s: got machine %v type %v, want x86-64 relocatable", opt, info.machine, info.typ)
		}
		want := []string{"asm_call_sum8", "heap_base", "heap_limit", "inb", "outb"}
		if strings.Join(info.undefined, ",") != strings.Join(want, ",") {
			t.Errorf("%s: undefined symbols = %v, want exactly the extern declarations %v", opt, info.undefined, want)
		}
		for _, sym := range []string{"kmain", "sum8", "puts", "alloc"} {
			if !info.defined[sym] {
				t.Errorf("%s: expected exported symbol %s", opt, sym)
			}
		}
		for _, sec := range []string{".interp", ".dynamic", ".dynsym", ".got.plt"} {
			if info.sections[sec] {
				t.Errorf("%s: unexpected section %s in freestanding object", opt, sec)
			}
		}
	}
}

func TestAArch64Object(t *testing.T) {
	requireClang(t)
	out, err := compileObj(t, `
import core.mem
extern func uart_base():long
func put(c:int) { mem.store32(uart_base(), c) }
func kmain():int {
    put(79)
    return (int)((long)7 << (long)33 >> (long)32)
}
`, "aarch64-unknown-none", "obj")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	info := inspect(t, out)
	if info.machine != elf.EM_AARCH64 || info.typ != elf.ET_REL {
		t.Errorf("got machine %v type %v, want aarch64 relocatable", info.machine, info.typ)
	}
	if strings.Join(info.undefined, ",") != "uart_base" {
		t.Errorf("undefined = %v, want [uart_base]", info.undefined)
	}
}

// Generated C is part of the user-visible output (-emit c); it must be stable.
func TestEmitCIsDeterministic(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(exampleDir, "kernel.omni"))
	if err != nil {
		t.Fatal(err)
	}
	var first []byte
	for i := 0; i < 5; i++ {
		out, err := compileObj(t, string(src), "x86_64-unknown-none", "c")
		if err != nil {
			t.Fatalf("compile: %v", err)
		}
		got, _ := os.ReadFile(out)
		if i == 0 {
			first = got
		} else if !bytes.Equal(first, got) {
			t.Fatal("generated C differs between runs")
		}
	}
	if !bytes.Contains(first, []byte("#include <stdint.h>")) || bytes.Contains(first, []byte("omni_rt.h")) {
		t.Error("freestanding C must only include freestanding headers")
	}
}

// Features that need the runtime must be rejected at compile time with a
// message naming the feature, not fail at link time.
func TestFreestandingDiagnostics(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{"std import", "import std\nfunc f():int { return 1 }", "standard library requires an operating system"},
		{"string concat", `func f(a:string):string { return a + "x" }`, "string concatenation requires the OmniLang runtime"},
		{"array", "func f():int { let a:array<int> = [1, 2]\n return a[0] }", "arrays require the OmniLang runtime"},
		{"float", "func f(x:float):float { return x }", "floating-point type float"},
		{"unknown core module", "import core.io\nfunc f():int { return 1 }", "unknown core module"},
		{"bad symbol name", "func omni_init():int { return 1 }", "reserved prefix omni_"},
		{"literal range", "func f():long { return (long)0x1_0000_0000_0000_0000 }", "does not fit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := compileObj(t, tc.src, "x86_64-unknown-none", "c")
			if err == nil {
				t.Fatalf("expected an error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

func TestTargetAndEmitValidation(t *testing.T) {
	src := "func f():int { return 1 }"
	if _, err := compileObj(t, src, "x86_64-unknown-none", "exe"); err == nil || !strings.Contains(err.Error(), "use -emit obj") {
		t.Errorf("emit exe for freestanding: got %v", err)
	}
	if _, err := compileObj(t, src, "riscv64-unknown-none", "obj"); err == nil {
		t.Error("expected unsupported architecture error")
	}
	if _, err := compileObj(t, "import core.mem\nfunc main():int { return 0 }", "", "c"); err == nil || !strings.Contains(err.Error(), "only available for freestanding targets") {
		t.Errorf("core import on hosted target: got %v", err)
	}
}

func findTool(names []string, globs ...string) string {
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	for _, g := range globs {
		matches, _ := filepath.Glob(g)
		sort.Sort(sort.Reverse(sort.StringSlice(matches)))
		for _, m := range matches {
			if st, err := os.Stat(m); err == nil && !st.IsDir() {
				return m
			}
		}
	}
	return ""
}

// TestBootInQEMU links kernel.omni with boot.S and boots it under QEMU,
// comparing the serial console with expected_output.txt.
func TestBootInQEMU(t *testing.T) {
	requireClang(t)
	clang := os.Getenv("OMNI_CC")
	if clang == "" {
		clang, _ = exec.LookPath("clang")
	}
	lld := findTool([]string{"ld.lld"}, "/opt/homebrew/opt/lld*/bin/ld.lld", "/usr/local/opt/lld*/bin/ld.lld", "/usr/lib/llvm-*/bin/ld.lld")
	objcopy := findTool([]string{"llvm-objcopy"}, "/opt/homebrew/opt/llvm*/bin/llvm-objcopy", "/usr/local/opt/llvm*/bin/llvm-objcopy", "/usr/lib/llvm-*/bin/llvm-objcopy")
	qemu := findTool([]string{"qemu-system-x86_64"})
	if lld == "" || objcopy == "" || qemu == "" {
		t.Skipf("QEMU boot test needs ld.lld, llvm-objcopy and qemu-system-x86_64 (found ld.lld=%q llvm-objcopy=%q qemu=%q)", lld, objcopy, qemu)
	}

	dir := t.TempDir()
	kernelObj := filepath.Join(dir, "kernel.o")
	if err := compiler.Compile(compiler.Config{InputPath: filepath.Join(exampleDir, "kernel.omni"), OutputPath: kernelObj, Backend: "c", Emit: "obj", OptLevel: "O2", Target: "x86_64-unknown-none"}); err != nil {
		t.Fatalf("compile kernel: %v", err)
	}
	run := func(timeout time.Duration, name string, args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, name, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if ctx.Err() != nil {
			t.Fatalf("%s timed out after %s; output so far:\n%s", filepath.Base(name), timeout, stdout.String())
		}
		if err != nil && stderr.Len() > 0 {
			t.Logf("%s stderr: %s", filepath.Base(name), stderr.String())
		}
		return stdout.Bytes(), err
	}
	steps := [][]string{
		{clang, "-target", "x86_64-unknown-none-elf", "-c", filepath.Join(exampleDir, "boot.S"), "-o", filepath.Join(dir, "boot.o")},
		{lld, "-T", filepath.Join(exampleDir, "linker.ld"), "-nostdlib", "-static", filepath.Join(dir, "boot.o"), kernelObj, "-o", filepath.Join(dir, "kernel.elf")},
		{objcopy, "-O", "elf32-i386", filepath.Join(dir, "kernel.elf"), filepath.Join(dir, "kernel32.elf")},
	}
	for _, s := range steps {
		if _, err := run(time.Minute, s[0], s[1:]...); err != nil {
			t.Fatalf("%s failed: %v", filepath.Base(s[0]), err)
		}
	}

	// The linked image must be a static executable with no interpreter.
	f, err := elf.Open(filepath.Join(dir, "kernel.elf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range f.Progs {
		if p.Type == elf.PT_INTERP || p.Type == elf.PT_DYNAMIC {
			t.Errorf("linked kernel has program header %v", p.Type)
		}
	}
	f.Close()

	out, err := run(30*time.Second, qemu, "-kernel", filepath.Join(dir, "kernel32.elf"),
		"-serial", "stdio", "-display", "none", "-no-reboot",
		"-device", "isa-debug-exit,iobase=0xf4,iosize=0x04")
	exitErr, ok := err.(*exec.ExitError)
	if !ok || exitErr.ExitCode() != 1 {
		t.Fatalf("QEMU exit = %v, want status 1 (kmain returned 0)\nserial output:\n%s", err, out)
	}
	want, err := os.ReadFile(filepath.Join(exampleDir, "expected_output.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, want) {
		t.Fatalf("serial output mismatch\n--- got ---\n%s\n--- want ---\n%s", out, want)
	}
}
