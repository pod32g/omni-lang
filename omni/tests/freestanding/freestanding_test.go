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
		skipOrFail(t, "clang not found; freestanding compilation requires clang")
	}
}

// skipOrFail skips a test whose tools are missing, unless OMNI_REQUIRE_QEMU=1
// (set in CI, where the tools are installed) turns the skip into a failure.
func skipOrFail(t *testing.T, format string, args ...interface{}) {
	t.Helper()
	if os.Getenv("OMNI_REQUIRE_QEMU") == "1" {
		t.Fatalf("OMNI_REQUIRE_QEMU=1: "+format, args...)
	}
	t.Skipf(format, args...)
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
		want := []string{"asm_call_make_pair", "asm_call_sum8", "asm_pair_combine", "heap_base", "heap_limit", "inb", "outb"}
		if strings.Join(info.undefined, ",") != strings.Join(want, ",") {
			t.Errorf("%s: undefined symbols = %v, want exactly the extern declarations %v", opt, info.undefined, want)
		}
		for _, sym := range []string{"kmain", "sum8", "puts", "alloc", "make_pair"} {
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
		{"stdint name", "func INT32_MAX():int { return 1 }", "is defined by <stdint.h>"},
		{"memcpy signature", "func memcpy(a:int):int { return a }", "must be declared as memcpy(dst:*byte, src:*byte, n:long):*byte"},
		{"new", "func f() {\n let p = new int\n delete p\n}", "heap allocation (new/delete) is not available on freestanding targets"},
		{"exceptions", "func f(x:int):int {\n if x > 0 { throw \"no\" }\n return 1\n}", "exceptions require the OmniLang runtime"},
		{"literal range", "func f():long { return (long)0x1_0000_0000_0000_0000 }", "overflows"},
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

type bootConfig struct {
	arch, dir  string
	qemu       string
	qemuArgs   []string
	needs32Bit bool // QEMU's x86 Multiboot loader only accepts ELF32 images
	exitOK     int  // QEMU exit status when kmain returns 0
}

var bootConfigs = []bootConfig{
	{
		arch: "x86_64", dir: "../../examples/baremetal/x86_64-qemu", qemu: "qemu-system-x86_64",
		qemuArgs:   []string{"-serial", "stdio", "-display", "none", "-no-reboot", "-device", "isa-debug-exit,iobase=0xf4,iosize=0x04"},
		needs32Bit: true, exitOK: 1,
	},
	{
		arch: "aarch64", dir: "../../examples/baremetal/aarch64-qemu", qemu: "qemu-system-aarch64",
		qemuArgs: []string{"-machine", "virt", "-cpu", "cortex-a57", "-serial", "stdio", "-display", "none",
			"-semihosting-config", "enable=on,target=native", "-no-reboot"},
		exitOK: 0,
	},
}

// TestBootInQEMU links each example kernel.omni with its boot.S, boots it
// under QEMU and compares the serial console with expected_output.txt.
func TestBootInQEMU(t *testing.T) {
	requireClang(t)
	clang := os.Getenv("OMNI_CC")
	if clang == "" {
		clang, _ = exec.LookPath("clang")
	}
	lld := findTool([]string{"ld.lld"}, "/opt/homebrew/opt/lld*/bin/ld.lld", "/usr/local/opt/lld*/bin/ld.lld", "/usr/lib/llvm-*/bin/ld.lld")
	objcopy := findTool([]string{"llvm-objcopy"}, "/opt/homebrew/opt/llvm*/bin/llvm-objcopy", "/usr/local/opt/llvm*/bin/llvm-objcopy", "/usr/lib/llvm-*/bin/llvm-objcopy")
	for _, cfg := range bootConfigs {
		cfg := cfg
		t.Run(cfg.arch, func(t *testing.T) {
			qemu := findTool([]string{cfg.qemu})
			if lld == "" || qemu == "" || (cfg.needs32Bit && objcopy == "") {
				skipOrFail(t, "needs ld.lld, %s and (x86 only) llvm-objcopy (found ld.lld=%q qemu=%q llvm-objcopy=%q)", cfg.qemu, lld, qemu, objcopy)
			}
			bootKernel(t, cfg, clang, lld, objcopy, qemu)
		})
	}
}

func bootKernel(t *testing.T, cfg bootConfig, clang, lld, objcopy, qemu string) {
	dir := t.TempDir()
	kernelObj := filepath.Join(dir, "kernel.o")
	if err := compiler.Compile(compiler.Config{InputPath: filepath.Join(cfg.dir, "kernel.omni"), OutputPath: kernelObj, Backend: "c", Emit: "obj", OptLevel: "O2", Target: cfg.arch + "-unknown-none"}); err != nil {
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
	elfPath := filepath.Join(dir, "kernel.elf")
	steps := [][]string{
		{clang, "-target", cfg.arch + "-unknown-none-elf", "-c", filepath.Join(cfg.dir, "boot.S"), "-o", filepath.Join(dir, "boot.o")},
		{lld, "-T", filepath.Join(cfg.dir, "linker.ld"), "-nostdlib", "-static", filepath.Join(dir, "boot.o"), kernelObj, "-o", elfPath},
	}
	bootImage := elfPath
	if cfg.needs32Bit {
		bootImage = filepath.Join(dir, "kernel32.elf")
		steps = append(steps, []string{objcopy, "-O", "elf32-i386", elfPath, bootImage})
	}
	for _, s := range steps {
		if _, err := run(time.Minute, s[0], s[1:]...); err != nil {
			t.Fatalf("%s failed: %v", filepath.Base(s[0]), err)
		}
	}

	// The linked image must be a static executable with no interpreter.
	f, err := elf.Open(elfPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range f.Progs {
		if p.Type == elf.PT_INTERP || p.Type == elf.PT_DYNAMIC {
			t.Errorf("linked kernel has program header %v", p.Type)
		}
	}
	f.Close()

	out, err := run(30*time.Second, qemu, append([]string{"-kernel", bootImage}, cfg.qemuArgs...)...)
	status := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		status = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("running QEMU: %v", err)
	}
	if status != cfg.exitOK {
		t.Fatalf("QEMU exit status %d, want %d (kmain returned 0)\nserial output:\n%s", status, cfg.exitOK, out)
	}
	want, err := os.ReadFile(filepath.Join(cfg.dir, "expected_output.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, want) {
		t.Fatalf("serial output mismatch\n--- got ---\n%s\n--- want ---\n%s", out, want)
	}
}

// Module-level variables become file-local statics with constant
// initialisers under a reserved C name, so they cannot clash with functions.
func TestGlobals(t *testing.T) {
	requireClang(t)
	src := `
let LIMIT:int = 5
let BANNER:string = "hi"
var counter:int = 0
var wide:long = (long)-3
var ready:bool = false

func counter_fn():int => counter

func kmain():int {
    var i:int = 0
    while i < LIMIT && !ready {
        counter = counter + 1
        i++
    }
    ready = true
    wide++
    return counter_fn()
}
`
	out, err := compileObj(t, src, "x86_64-unknown-none", "c")
	if err != nil {
		t.Fatalf("emit c: %v", err)
	}
	c, _ := os.ReadFile(out)
	for _, want := range []string{
		"static const int32_t omni_g_LIMIT = INT32_C(5);",
		`static const char* const omni_g_BANNER = "hi";`,
		"static int32_t omni_g_counter = INT32_C(0);",
		"static int64_t omni_g_wide = INT64_C(-3);",
		"static bool omni_g_ready = false;",
		"omni_g_counter = omni_v",
	} {
		if !bytes.Contains(c, []byte(want)) {
			t.Errorf("generated C lacks %q:\n%s", want, c)
		}
	}
	for _, opt := range []string{"O0", "O2"} {
		dir := t.TempDir()
		in := filepath.Join(dir, "g.omni")
		os.WriteFile(in, []byte(src), 0o644)
		obj := filepath.Join(dir, "g.o")
		if err := compiler.Compile(compiler.Config{InputPath: in, OutputPath: obj, Backend: "c", Emit: "obj", OptLevel: opt, Target: "x86_64-unknown-none"}); err != nil {
			t.Fatalf("%s: compile: %v", opt, err)
		}
		info := inspect(t, obj)
		if len(info.undefined) != 0 || !info.defined["kmain"] || !info.defined["counter_fn"] {
			t.Errorf("%s: undefined %v, defined %v", opt, info.undefined, info.defined)
		}
		for sym := range info.defined {
			if strings.HasPrefix(sym, "omni_g_") {
				t.Errorf("%s: global %s must not be exported", opt, sym)
			}
		}
	}
	// Floats stay unsupported on freestanding targets, globals included.
	if _, err := compileObj(t, "let F:float = 1.5\nfunc f():int => 1", "x86_64-unknown-none", "c"); err == nil || !strings.Contains(err.Error(), "global F has floating-point type") {
		t.Errorf("float global: got %v", err)
	}
}
