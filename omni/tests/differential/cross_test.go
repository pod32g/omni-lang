package differential

import (
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// crossTargets are the hosted cross-compilation targets (docs/platforms.md)
// with the docker platform and image used to execute them.
var crossTargets = []struct {
	triple   string
	machine  elf.Machine
	static   bool
	platform string
	image    string
}{
	{"x86_64-linux-gnu", elf.EM_X86_64, false, "linux/amd64", "debian:stable-slim"},
	{"x86_64-linux-musl", elf.EM_X86_64, true, "linux/amd64", "alpine"},
	{"aarch64-linux-gnu", elf.EM_AARCH64, false, "linux/arm64", "debian:stable-slim"},
	{"aarch64-linux-musl", elf.EM_AARCH64, true, "linux/arm64", "alpine"},
}

// crossPrograms are corpus programs with golden outcomes that exercise the
// runtime: integer and float semantics, strings, chars, arrays, structs,
// globals and both panics (exit status 101).
var crossPrograms = []string{
	"int_wrap", "div_mod", "shifts", "float_format", "float_to_int", "string_escapes",
	"char_print", "long_byte_char", "array_params", "struct_values", "globals",
	"div_zero", "array_oob", "exit_status",
}

func requireZig(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("zig"); err != nil {
		t.Skip("zig not installed: hosted cross-compilation needs zig (or clang + OMNI_SYSROOT)")
	}
}

// crossTimeout limits one cross-compilation. With an empty cache (every fresh
// CI runner) the first `zig cc` for a target also builds its libc and
// compiler-rt, which takes longer than the per-process timeout.
const crossTimeout = 5 * time.Minute

// crossCompile builds testdata/<name>.omni for triple and returns the path.
func crossCompile(t *testing.T, dir, triple, name string) string {
	t.Helper()
	src, err := filepath.Abs(filepath.Join("testdata", name+".omni"))
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, name+"-"+triple)
	res, err := executeTimeout(max(runTimeout, crossTimeout), omniRoot, omnicBin, "-backend", "c", "-emit", "exe", "-O", "O2", "-target", triple, "-o", exe, src)
	if err != nil || res.Exit != 0 {
		t.Fatalf("omnic -target %s %s failed (%v):\n%s%s", triple, name, err, res.Stdout, res.Stderr)
	}
	return exe
}

// TestCrossELF inspects cross-compiled executables: ELF class and machine,
// an interpreter (PT_INTERP) for dynamically linked gnu targets and none for
// statically linked musl targets, and no undefined symbols in static ones.
func TestCrossELF(t *testing.T) {
	requireZig(t)
	dir := t.TempDir()
	for _, tg := range crossTargets {
		tg := tg
		t.Run(tg.triple, func(t *testing.T) {
			t.Parallel()
			f, err := elf.Open(crossCompile(t, dir, tg.triple, "struct_values"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if f.Class != elf.ELFCLASS64 || f.Data != elf.ELFDATA2LSB || f.Machine != tg.machine {
				t.Errorf("class %v data %v machine %v, want ELFCLASS64 LSB %v", f.Class, f.Data, f.Machine, tg.machine)
			}
			if f.Type != elf.ET_EXEC && f.Type != elf.ET_DYN {
				t.Errorf("type %v, want an executable (ET_EXEC or ET_DYN)", f.Type)
			}
			interp := false
			for _, p := range f.Progs {
				interp = interp || p.Type == elf.PT_INTERP
			}
			if interp == tg.static {
				t.Errorf("PT_INTERP present=%v, want %v (static=%v)", interp, !tg.static, tg.static)
			}
			if !tg.static {
				libs, _ := f.ImportedLibraries()
				if !contains(libs, "libc.so.6") {
					t.Errorf("dynamic gnu executable should need libc.so.6, needs %v", libs)
				}
				return
			}
			if libs, _ := f.ImportedLibraries(); len(libs) != 0 {
				t.Errorf("static executable needs shared libraries %v", libs)
			}
			syms, err := f.Symbols()
			if err != nil {
				t.Fatalf("symbols: %v", err)
			}
			for _, s := range syms {
				// _DYNAMIC is provided by the linker (musl's start code
				// references it; it resolves to 0 without a dynamic section).
				if s.Section == elf.SHN_UNDEF && s.Name != "" && s.Name != "_DYNAMIC" && elf.ST_BIND(s.Info) != elf.STB_WEAK {
					t.Errorf("undefined symbol %q in static executable", s.Name)
				}
			}
		})
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// TestCrossDocker runs cross-compiled corpus programs in Linux containers and
// compares them with the golden outcomes. Opt-in: OMNI_TEST_DOCKER=1 (needs
// docker with linux/amd64 and linux/arm64 support, and network access to pull
// alpine and debian:stable-slim the first time).
func TestCrossDocker(t *testing.T) {
	if os.Getenv("OMNI_TEST_DOCKER") != "1" {
		t.Skip("set OMNI_TEST_DOCKER=1 to run cross-compiled programs in docker")
	}
	requireZig(t)
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skipf("docker not available: %v", err)
	}
	dir := t.TempDir()
	var pull sync.Map
	for _, tg := range crossTargets {
		tg := tg
		t.Run(tg.triple, func(t *testing.T) {
			t.Parallel()
			key := tg.platform + " " + tg.image
			once, _ := pull.LoadOrStore(key, &sync.Once{})
			once.(*sync.Once).Do(func() {
				_ = exec.Command("docker", "pull", "-q", "--platform", tg.platform, tg.image).Run()
			})
			for _, name := range crossPrograms {
				name := name
				t.Run(name, func(t *testing.T) {
					exe := crossCompile(t, dir, tg.triple, name)
					srcPath, _ := filepath.Abs(filepath.Join("testdata", name+".omni"))
					src, err := os.ReadFile(srcPath)
					if err != nil {
						t.Fatal(err)
					}
					want := expectedOutcome(t, srcPath, string(src))
					if want == nil {
						t.Fatalf("%s has no golden output", name)
					}
					got, err := execute(dir, "docker", "run", "--rm", "--platform", tg.platform,
						"-v", dir+":/w:ro", tg.image, "/w/"+filepath.Base(exe))
					if err != nil {
						t.Fatalf("docker run: %v\n%s", err, got)
					}
					if got != *want {
						t.Errorf("%s on %s:\n%s\nwant:\n%s", name, tg.triple, got, *want)
					}
				})
			}
		})
	}
}

// TestCrossDiagnostics checks the error for an unsupported hosted target.
func TestCrossDiagnostics(t *testing.T) {
	src, _ := filepath.Abs(filepath.Join("testdata", "exit_status.omni"))
	res, err := execute(omniRoot, omnicBin, "-target", "riscv64-linux-gnu", "-o", filepath.Join(t.TempDir(), "x"), src)
	if err != nil {
		t.Fatal(err)
	}
	if res.Exit == 0 || !strings.Contains(res.Stderr, "unsupported architecture") {
		t.Errorf("riscv64 should be rejected with a clear message, got exit %d:\n%s", res.Exit, res.Stderr)
	}
}

// TestCrossDarwinX86 builds x86_64 macOS executables on an arm64 Mac and runs
// them under Rosetta 2, comparing with the golden outcomes.
func TestCrossDarwinX86(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("needs an arm64 macOS host")
	}
	if err := exec.Command("arch", "-x86_64", "/usr/bin/true").Run(); err != nil {
		t.Skip("Rosetta 2 is not installed")
	}
	dir := t.TempDir()
	for _, name := range crossPrograms {
		name := name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			exe := crossCompile(t, dir, "x86_64-apple-darwin", name)
			srcPath, _ := filepath.Abs(filepath.Join("testdata", name+".omni"))
			src, err := os.ReadFile(srcPath)
			if err != nil {
				t.Fatal(err)
			}
			want := expectedOutcome(t, srcPath, string(src))
			got, err := execute(dir, "arch", "-x86_64", exe)
			if err != nil {
				t.Fatal(err)
			}
			if got != *want {
				t.Errorf("%s:\n%s\nwant:\n%s", name, got, *want)
			}
		})
	}
}
