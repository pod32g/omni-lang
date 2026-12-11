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

// pointerSrc exercises typed pointers: loads and stores of every pointee
// kind, p[i], p + n, fields through pointers, &global, &p.f, pointers to
// pointers, null comparisons, integer/pointer casts and sizeof.
const pointerSrc = `struct Node {
    value:long
    next:*Node
}

struct Rec {
    tag:byte
    ok:bool
    id:int
    pos:Node
}

var cursor:long = 0
var limit:long = 0
var hits:int = 0

func heap_init(base:*byte, size:long) {
    cursor = (long)base
    limit = (long)base + size
}

// A bump allocator over caller-provided memory; 0 when exhausted.
func alloc(size:long, align:long):*byte {
    let start:long = (cursor + align - 1) & (0 - align)
    if start + size > limit {
        return (*byte)0
    }
    cursor = start + size
    return (*byte)start
}

func push(head:*Node, v:long):*Node {
    let n:*Node = (*Node)alloc(sizeof(Node), 8)
    if n == (*Node)0 {
        return head
    }
    n.value = v
    n.next = head
    return n
}

func list_sum(head:*Node):long {
    var s:long = 0
    var p:*Node = head
    while p != (*Node)0 {
        s = s + p.value
        p = p.next
    }
    return s
}

func fill(xs:*int, n:int) {
    var i:int = 0
    while i < n {
        xs[i] = i * i
        i = i + 1
    }
}

func sum_ints(xs:*int, n:long):long {
    var s:long = 0
    let end:*int = xs + n
    var p:*int = xs
    while p != end {
        s = s + (long)*p
        p = p + 1
    }
    return s
}

func set_rec(r:*Rec, id:int) {
    r.tag = (byte)7
    r.ok = true
    r.id = id
    r.pos.value = (long)id * 10
    let pv:*long = &r.pos.value
    *pv = *pv + 1
    let h:*int = &hits
    *h = *h + 1
}

func swap_ptrs(a:**Node, b:**Node) {
    let t:*Node = *a
    *a = *b
    *b = t
}

func bump_byte(p:*byte):int {
    *p = *p + (byte)1
    return (int)p[0]
}

func hits_count():int => hits

func layout():long => sizeof(Node) * 1000 + sizeof(Rec) * 10 + sizeof(*Rec)
`

// TestPointersGenerateAndCompile checks the emitted C for the pointer
// operations and that it compiles for both freestanding targets at O0 and
// O2 with no external dependencies.
func TestPointersGenerateAndCompile(t *testing.T) {
	requireClang(t)
	out, err := compileObj(t, pointerSrc, "x86_64-unknown-none", "c")
	if err != nil {
		t.Fatalf("emit c: %v", err)
	}
	c, _ := os.ReadFile(out)
	text := string(c)
	for _, want := range []string{
		"struct omni_s_Node {\n  int64_t value;\n  struct omni_s_Node* next;\n};",
		"void swap_ptrs(struct omni_s_Node** omni_v0, struct omni_s_Node** omni_v1);",
		"= &omni_g_hits;",
		"->pos;",
		"(int64_t)sizeof(struct omni_s_Node)",
		"(uintptr_t)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("generated C lacks %q", want)
		}
	}
	if strings.Contains(text, "volatile") {
		t.Error("pointer accesses must be plain, not volatile")
	}
	for _, triple := range []string{"x86_64-unknown-none", "aarch64-unknown-none"} {
		for _, opt := range []string{"O0", "O2"} {
			dir := t.TempDir()
			in := filepath.Join(dir, "p.omni")
			os.WriteFile(in, []byte(pointerSrc), 0o644)
			obj := filepath.Join(dir, "p.o")
			if err := compiler.Compile(compiler.Config{InputPath: in, OutputPath: obj, Backend: "c", Emit: "obj", OptLevel: opt, Target: triple}); err != nil {
				t.Fatalf("%s %s: %v", triple, opt, err)
			}
			if info := inspect(t, obj); len(info.undefined) != 0 {
				t.Errorf("%s %s: undefined symbols %v", triple, opt, info.undefined)
			}
		}
	}
}

// TestPointerABIOnHost calls the OmniLang functions from C with pointers
// into C-owned memory: OmniLang writes through them and C reads the results,
// and the struct layouts must agree.
func TestPointerABIOnHost(t *testing.T) {
	requireClang(t)
	cc := os.Getenv("OMNI_CC")
	if cc == "" {
		cc = "clang"
	}
	if runtime.GOOS == "windows" {
		t.Skip("host ABI harness not set up for Windows")
	}
	out, err := compileObj(t, pointerSrc, "x86_64-unknown-none", "c")
	if err != nil {
		t.Fatalf("emit c: %v", err)
	}
	dir := filepath.Dir(out)
	harness := filepath.Join(dir, "harness.c")
	os.WriteFile(harness, []byte(`
#include <stdint.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdio.h>
struct omni_s_Node { int64_t value; struct omni_s_Node* next; };
struct omni_s_Rec { uint8_t tag; bool ok; int32_t id; struct omni_s_Node pos; };
void heap_init(uint8_t*, int64_t);
uint8_t* alloc(int64_t, int64_t);
struct omni_s_Node* push(struct omni_s_Node*, int64_t);
int64_t list_sum(struct omni_s_Node*);
void fill(int32_t*, int32_t);
int64_t sum_ints(int32_t*, int64_t);
void set_rec(struct omni_s_Rec*, int32_t);
void swap_ptrs(struct omni_s_Node**, struct omni_s_Node**);
int32_t bump_byte(uint8_t*);
int32_t hits_count(void);
int64_t layout(void);
#define CHECK(c) do { if (!(c)) { printf("FAIL line %d: %s\n", __LINE__, #c); return 1; } } while (0)
static _Alignas(16) uint8_t heap[256];
int main(void) {
  heap_init(heap + 1, sizeof heap - 1);
  struct omni_s_Node* head = 0;
  for (int i = 1; i <= 10; i++) head = push(head, i);
  CHECK(head != 0 && head->value == 10 && head->next->value == 9);
  CHECK(((uintptr_t)head & 7) == 0 && (uint8_t*)head >= heap + 1);
  CHECK(list_sum(head) == 55);
  /* 10 nodes of 16 bytes fill most of the heap; the rest is refused. */
  CHECK(alloc(200, 8) == 0);
  int32_t xs[6];
  fill(xs, 6);
  CHECK(xs[0] == 0 && xs[5] == 25);
  CHECK(sum_ints(xs, 6) == 55);
  struct omni_s_Rec r = {0};
  set_rec(&r, 4);
  CHECK(r.tag == 7 && r.ok && r.id == 4 && r.pos.value == 41 && r.pos.next == 0);
  set_rec(&r, 5);
  CHECK(hits_count() == 2);
  struct omni_s_Node a = {1, 0}, b = {2, 0};
  struct omni_s_Node *pa = &a, *pb = &b;
  swap_ptrs(&pa, &pb);
  CHECK(pa == &b && pb == &a);
  uint8_t byte = 255;
  CHECK(bump_byte(&byte) == 0 && byte == 0);
  CHECK(layout() == (int64_t)(sizeof(struct omni_s_Node) * 1000 + sizeof(struct omni_s_Rec) * 10 + sizeof(void*)));
  printf("OK\n");
  return 0;
}
`), 0o644)
	for _, opt := range []string{"-O0", "-O2"} {
		exe := filepath.Join(dir, "ptr"+opt)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		cmd := exec.CommandContext(ctx, cc, "-std=c11", "-fno-builtin", "-fwrapv", "-fno-strict-aliasing", opt, out, harness, "-o", exe)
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

func TestPointerDiagnostics(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"deref non-pointer", "func f(x:int):int => *x", "cannot dereference int"},
		{"address of local", "func f():int {\n var x:int = 1\n let p:*int = &x\n return *p\n}", `cannot take the address of local variable "x"`},
		{"address of parameter", "func f(x:int):*int => &x", `cannot take the address of local variable "x"`},
		{"address of immutable global", "let k:int = 1\nfunc f():*int => &k", `immutable global "k"`},
		{"address of value", "func f(x:int):*int => &(x + 1)", "cannot take the address of this expression"},
		{"pointer plus pointer", "func f(p:*int):*int => p + p", "operator + is not defined on *int and *int"},
		{"pointer times", "func f(p:*int):*int => p * 2", "operator * is not defined on pointers"},
		{"offset on left", "func f(p:*int):*int => 1 + p", "pointer + offset"},
		{"mixed compare", "func f(p:*int, q:*long):bool => p == q", "cannot compare *int with *long"},
		{"store wrong type", "func f(p:*int) {\n *p = true\n}", "cannot store bool through *int"},
		{"index non-int", "func f(p:*int, b:bool):int => p[b]", "pointer index must be int or long"},
		{"cast to int", "func f(p:*int):int => (int)p", "cannot cast"},
		{"sizeof value", "func f(x:int):long => sizeof(x + 1)", "sizeof expects a type"},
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
