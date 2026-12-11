package compiler

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/omni-lang/omni/internal/target"
)

// hostedToolchain is the C compiler driver used to build a hosted program
// (generated C + the OmniLang runtime) for a target. See docs/platforms.md.
type hostedToolchain struct {
	target  target.Target
	cc      []string // driver argv prefix, e.g. ["gcc"] or ["zig", "cc", "-target", "x86_64-linux-musl"]
	flags   []string // extra flags for every invocation (e.g. -static, --sysroot)
	verbose bool
}

// hostToolchain builds for the compiler host with the system C compiler.
func hostToolchain(verbose bool) hostedToolchain {
	return hostedToolchain{target: target.Host(), cc: []string{"gcc"}, verbose: verbose}
}

// resolveHostedToolchain picks the C toolchain for a hosted target:
//   - the host: the system compiler (gcc/clang);
//   - other targets with OMNI_SYSROOT set: clang --target=<triple> --sysroot;
//   - otherwise: zig cc -target <triple> (zig bundles libc for Linux gnu/musl).
//
// musl targets link statically by default; static requests -static.
func resolveHostedToolchain(t target.Target, static, verbose bool) (hostedToolchain, error) {
	tc := hostedToolchain{target: t, verbose: verbose}
	switch {
	case t.IsHost():
		tc.cc = []string{"gcc"}
	case t.OS == "windows":
		return tc, fmt.Errorf("target %s: hosted Windows is not supported yet: the OmniLang runtime needs POSIX headers (regex.h, sys/select.h, sys/socket.h, netdb.h) that MinGW does not provide (see docs/platforms.md)", t)
	case t.OS == "darwin" && target.Host().OS == "darwin":
		// Apple clang targets both macOS architectures with the host SDK.
		tc.cc = []string{"clang", "-target", t.Arch + "-apple-macos11"}
	case os.Getenv("OMNI_SYSROOT") != "":
		clang, err := exec.LookPath("clang")
		if err != nil {
			return tc, fmt.Errorf("target %s: OMNI_SYSROOT is set but clang was not found in PATH", t)
		}
		tc.cc = []string{clang, "--target=" + t.ClangTriple(), "--sysroot=" + os.Getenv("OMNI_SYSROOT"), "-fuse-ld=lld"}
	default:
		zig, err := exec.LookPath("zig")
		if err != nil {
			return tc, fmt.Errorf("cross-compiling for %s requires zig (https://ziglang.org, provides libc for Linux gnu/musl) or clang with a target sysroot in OMNI_SYSROOT; install zig or set OMNI_SYSROOT", t)
		}
		// zig cc defaults to UBSan traps in unoptimized builds; match the
		// host build, whose semantics are UB-free by construction.
		tc.cc = []string{zig, "cc", "-target", t.ZigTriple(), "-fno-sanitize=undefined"}
	}
	if static || t.Env == "musl" {
		if t.OS == "darwin" {
			return tc, fmt.Errorf("target %s: static linking is not supported on macOS", t)
		}
		if t.Env == "gnu" && t.OS == "linux" && !t.IsHost() {
			return tc, fmt.Errorf("target %s: static linking needs a static glibc, which zig does not provide; use %s-linux-musl for a static executable", t, t.Arch)
		}
		tc.flags = append(tc.flags, "-static")
	}
	return tc, nil
}

// platformDefines are the runtime's platform macros for the target (not the
// host).
func (tc hostedToolchain) platformDefines() []string {
	var d []string
	switch tc.target.OS {
	case "windows":
		d = append(d, "-DWINDOWS")
	case "darwin":
		d = append(d, "-DDARWIN")
	case "linux":
		d = append(d, "-DLINUX")
	}
	switch tc.target.Arch {
	case "x86_64":
		d = append(d, "-DARCH_X86_64")
	case "aarch64":
		d = append(d, "-DARCH_ARM64")
	}
	return d
}

// run invokes the C compiler. Extra flags from the OMNI_CFLAGS environment
// variable are appended (e.g. OMNI_CFLAGS="-fsanitize=address,undefined").
// The compiler's output is captured and only shown when compilation fails or
// verbose is set.
func (tc hostedToolchain) run(args []string) error {
	cc := tc.cc
	if len(cc) == 0 {
		cc = []string{"gcc"}
	}
	args = append(append(args, tc.flags...), strings.Fields(os.Getenv("OMNI_CFLAGS"))...)
	args = withCachedRuntime(cc, args, tc.verbose)
	out, err := exec.Command(cc[0], append(append([]string(nil), cc[1:]...), args...)...).CombinedOutput()
	if err != nil || tc.verbose {
		os.Stderr.Write(out)
	}
	if err != nil {
		return fmt.Errorf("%s (target %s): %w", cc[0], tc.target, err)
	}
	return nil
}
