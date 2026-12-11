package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWithCachedRuntime(t *testing.T) {
	if _, err := exec.LookPath("gcc"); err != nil {
		t.Skip("no C compiler")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	rt := t.TempDir()
	src := filepath.Join(rt, "omni_rt.c")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(src, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("int omni_rt_answer(void) { return 1; }\n")
	if err := os.WriteFile(filepath.Join(rt, "omni_rt.h"), []byte("int omni_rt_answer(void);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := func(extra ...string) []string {
		return append([]string{"-o", "prog", "main.c", src, "-I", rt, "-std=c99", "-lm"}, extra...)
	}

	first := withCachedRuntime([]string{"gcc"}, link(), false)
	obj := first[3]
	if filepath.Ext(obj) != ".o" {
		t.Fatalf("runtime source not replaced: %v", first)
	}
	if _, err := os.Stat(obj); err != nil {
		t.Fatalf("cached object missing: %v", err)
	}
	if again := withCachedRuntime([]string{"gcc"}, link(), false); again[3] != obj {
		t.Errorf("same inputs must reuse %s, got %s", obj, again[3])
	}
	if other := withCachedRuntime([]string{"gcc"}, link("-O2"), false); other[3] == obj {
		t.Error("different flags must not share a cached object")
	}
	if cross := withCachedRuntime([]string{"gcc", "-m64"}, link(), false); cross[3] == obj {
		t.Error("a different compiler driver (e.g. another target) must not share a cached object")
	}
	write("int omni_rt_answer(void) { return 2; }\n")
	if changed := withCachedRuntime([]string{"gcc"}, link(), false); changed[3] == obj {
		t.Error("a changed runtime source must not reuse the old object")
	}
	if asm := withCachedRuntime([]string{"gcc"}, []string{"-S", "-o", "x.s", src}, false); asm[3] != src {
		t.Error("non-link invocations must be left alone")
	}
	t.Setenv("OMNI_NO_RUNTIME_CACHE", "1")
	if off := withCachedRuntime([]string{"gcc"}, link(), false); off[3] != src {
		t.Error("OMNI_NO_RUNTIME_CACHE=1 must disable the cache")
	}
}
