package freestanding

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/omni-lang/omni/internal/compiler"
)

// structSrc exercises by-value structs: nesting, field reads and writes,
// copies, passing and returning, and an extern taking/returning structs.
const structSrc = `
struct Pair {
    a:long
    b:long
}

struct Inner {
    x:int
    on:bool
}

// Declared before Inner's user to check topological ordering.
struct Outer {
    tag:byte
    inner:Inner
    name:string
    p:Pair
}

struct Big {
    p:Pair
    q:Pair
    r:Pair
    s:Pair
    t:int
}

extern func ext_scale(p:Pair, k:long):Pair

func make_pair(a:long, b:long):Pair {
    return Pair{a: a, b: b}
}

func swap(p:Pair):Pair {
    let t:long = p.a
    p.a = p.b
    p.b = t
    return p
}

func pair_sum(p:Pair):long => p.a + p.b

func make_outer(x:int):Outer {
    return Outer{tag: (byte)7, inner: Inner{x: x, on: true}, name: "outer", p: make_pair((long)x, (long)(x * 2))}
}

// Nested field writes update a copy; the argument is unchanged.
func outer_bump(o:Outer):Outer {
    var q:Outer = o
    q.inner.x = q.inner.x + 1
    q.p.b = q.p.b + (long)1000
    return q
}

func big_sum(b:Big):long {
    var c:Big = b
    c.t = 0
    return b.p.a + b.q.a + b.r.a + b.s.a + (long)b.t + (long)c.t
}

func make_big(k:long):Big {
    return Big{p: make_pair(k, k), q: make_pair(k + (long)1, k), r: make_pair(k + (long)2, k), s: make_pair(k + (long)3, k), t: 5}
}

func copies_independent():int {
    let p:Pair = make_pair((long)1, (long)2)
    var q:Pair = p
    q.a = (long)100
    let r:Pair = p
    if p.a != (long)1 || q.a != (long)100 || r.a != (long)1 {
        return 1
    }
    let o:Outer = make_outer(3)
    let o2:Outer = outer_bump(o)
    if o.inner.x != 3 || o2.inner.x != 4 || o2.p.b != (long)1006 || o.p.b != (long)6 {
        return 2
    }
    return 0
}

func via_extern(a:long):long {
    let p:Pair = ext_scale(make_pair(a, a + (long)1), (long)10)
    return p.a * (long)1000 + p.b
}
`

// TestStructsGenerateAndCompile checks the emitted declarations and that the
// generated C compiles for both freestanding targets at O0 and O2 without
// external dependencies other than the extern declaration.
func TestStructsGenerateAndCompile(t *testing.T) {
	requireClang(t)
	out, err := compileObj(t, structSrc, "x86_64-unknown-none", "c")
	if err != nil {
		t.Fatalf("emit c: %v", err)
	}
	c, _ := os.ReadFile(out)
	text := string(c)
	for _, want := range []string{
		"struct omni_s_Pair {\n  int64_t a;\n  int64_t b;\n};",
		"struct omni_s_Outer {\n  uint8_t tag;\n  struct omni_s_Inner inner;\n  const char* name;\n  struct omni_s_Pair p;\n};",
		"struct omni_s_Pair ext_scale(struct omni_s_Pair omni_v0, int64_t omni_v1);",
		"(struct omni_s_Pair){ .a = ",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("generated C lacks %q", want)
		}
	}
	if strings.Index(text, "struct omni_s_Inner {") > strings.Index(text, "struct omni_s_Outer {") {
		t.Error("Inner must be defined before Outer, which contains it by value")
	}
	for _, triple := range []string{"x86_64-unknown-none", "aarch64-unknown-none"} {
		for _, opt := range []string{"O0", "O2"} {
			dir := t.TempDir()
			in := filepath.Join(dir, "s.omni")
			os.WriteFile(in, []byte(structSrc), 0o644)
			obj := filepath.Join(dir, "s.o")
			if err := compiler.Compile(compiler.Config{InputPath: in, OutputPath: obj, Backend: "c", Emit: "obj", OptLevel: opt, Target: triple}); err != nil {
				t.Fatalf("%s %s: %v", triple, opt, err)
			}
			info := inspect(t, obj)
			if strings.Join(info.undefined, ",") != "ext_scale" {
				t.Errorf("%s %s: undefined symbols %v, want only ext_scale", triple, opt, info.undefined)
			}
		}
	}
}

// TestStructABIOnHost compiles the generated C for the host together with a
// C harness that calls the OmniLang functions with structs by value and
// implements the extern. Host and generated code are compiled by the same
// clang, so this checks C-ABI compatibility (AAPCS64 on Apple silicon, SysV
// on x86-64 hosts) without QEMU.
func TestStructABIOnHost(t *testing.T) {
	requireClang(t)
	cc := os.Getenv("OMNI_CC")
	if cc == "" {
		cc = "clang"
	}
	if runtime.GOOS == "windows" {
		t.Skip("host ABI harness not set up for Windows")
	}
	out, err := compileObj(t, structSrc, "x86_64-unknown-none", "c")
	if err != nil {
		t.Fatalf("emit c: %v", err)
	}
	dir := filepath.Dir(out)
	harness := filepath.Join(dir, "harness.c")
	os.WriteFile(harness, []byte(`
#include <stdint.h>
#include <stdbool.h>
#include <stdio.h>
struct omni_s_Pair { int64_t a; int64_t b; };
struct omni_s_Inner { int32_t x; bool on; };
struct omni_s_Outer { uint8_t tag; struct omni_s_Inner inner; const char* name; struct omni_s_Pair p; };
struct omni_s_Big { struct omni_s_Pair p, q, r, s; int32_t t; };
struct omni_s_Pair make_pair(int64_t, int64_t);
struct omni_s_Pair swap(struct omni_s_Pair);
int64_t pair_sum(struct omni_s_Pair);
struct omni_s_Outer make_outer(int32_t);
struct omni_s_Outer outer_bump(struct omni_s_Outer);
int64_t big_sum(struct omni_s_Big);
struct omni_s_Big make_big(int64_t);
int32_t copies_independent(void);
int64_t via_extern(int64_t);
struct omni_s_Pair ext_scale(struct omni_s_Pair p, int64_t k) {
  struct omni_s_Pair r = { p.a * k, p.b * k };
  return r;
}
#define CHECK(c) do { if (!(c)) { printf("FAIL line %d: %s\n", __LINE__, #c); return 1; } } while (0)
int main(void) {
  struct omni_s_Pair p = make_pair(3, -4);
  CHECK(p.a == 3 && p.b == -4);
  struct omni_s_Pair s = swap(p);
  CHECK(s.a == -4 && s.b == 3 && p.a == 3);
  CHECK(pair_sum((struct omni_s_Pair){ 40, 2 }) == 42);
  struct omni_s_Outer o = make_outer(5);
  CHECK(o.tag == 7 && o.inner.x == 5 && o.inner.on && o.name[0] == 'o' && o.p.a == 5 && o.p.b == 10);
  struct omni_s_Outer o2 = outer_bump(o);
  CHECK(o2.inner.x == 6 && o2.p.b == 1010 && o.inner.x == 5 && o.p.b == 10);
  struct omni_s_Big b = make_big(10);
  CHECK(b.t == 5 && b.s.a == 13);
  CHECK(big_sum(b) == 10 + 11 + 12 + 13 + 5);
  CHECK(copies_independent() == 0);
  CHECK(via_extern(4) == 40 * 1000 + 50);
  printf("OK\n");
  return 0;
}
`), 0o644)
	for _, opt := range []string{"-O0", "-O2"} {
		exe := filepath.Join(dir, "abi"+opt)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		cmd := exec.CommandContext(ctx, cc, "-std=c11", "-fno-builtin", "-fwrapv", opt, out, harness, "-o", exe)
		if b, err := cmd.CombinedOutput(); err != nil {
			cancel()
			t.Fatalf("%s: host compile failed: %v\n%s", opt, err, b)
		}
		run := exec.CommandContext(ctx, exe)
		b, err := run.CombinedOutput()
		cancel()
		if err != nil || !bytes.Equal(b, []byte("OK\n")) {
			t.Fatalf("%s: harness failed: %v\n%s", opt, err, b)
		}
	}
}

// TestFieldAndParameterNames: names with a meaning in C are ordinary names.
func TestFieldAndParameterNames(t *testing.T) {
	requireClang(t)
	src := `
struct S { register:int register_:int INT32_MAX:int size_t:int }
func f(v3:int, int32_t:int, short:int, omni_v0:int):int { return (v3 + int32_t) * short + omni_v0 }
func g():int {
    let s = S{register: 1, register_: 2, INT32_MAX: 3, size_t: 4}
    return f(s.register, s.register_, s.INT32_MAX, s.size_t)
}
`
	if _, err := compileObj(t, src, "x86_64-unknown-none", "obj"); err != nil {
		t.Error(err)
	}
}

// TestOwnMemcpy: a program that defines memcpy gets no second, weak one.
func TestOwnMemcpy(t *testing.T) {
	requireClang(t)
	src := `
struct Big { a:long b:long c:long d:long e:long }
func memcpy(dst:*byte, src:*byte, n:long):*byte {
    for i:long = 0; i < n; i++ { dst[i] = src[i] }
    return dst
}
func copy(b:Big):Big { return b }
`
	for _, triple := range []string{"x86_64-unknown-none", "aarch64-unknown-none"} {
		if _, err := compileObj(t, src, triple, "obj"); err != nil {
			t.Errorf("%s: %v", triple, err)
		}
	}
}

func TestStructDiagnostics(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"recursive by value", "struct A {\n b:B\n}\nstruct B {\n a:A\n}\nfunc f(a:A):int => 1", "contains itself by value"},
		{"generic", "struct Box<T> {\n v:T\n}\nfunc f(b:Box<int>):int => 1", "generic structs are not supported"},
		{"float field", "struct F {\n x:float\n}\nfunc f(v:F):int => 1", "field F.x has floating-point type float"},
		{"array field", "struct A {\n xs:array<int>\n}\nfunc f(v:A):int => 1", "field A.xs has type array<int>"},
		{"array of structs", "struct P {\n x:int\n}\nfunc f():int {\n let ps:array<P> = [P{x: 1}]\n return 0\n}", "arrays require the OmniLang runtime"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := compileObj(t, tc.src, "x86_64-unknown-none", "c")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want error containing %q", err, tc.want)
			}
		})
	}
}
