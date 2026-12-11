// Package target describes the machine a program is compiled for, which is
// distinct from the host the compiler runs on.
package target

import (
	"fmt"
	"runtime"
	"strings"
)

// Target identifies the architecture and operating environment of generated
// code.
type Target struct {
	Arch string // "x86_64" or "aarch64"
	OS   string // "none" (freestanding), "darwin", "linux", "windows"
	// Env is the C library / ABI: "gnu" or "musl" on Linux, "gnu" (MinGW)
	// on Windows, "" on Darwin and freestanding targets.
	Env string
}

// Freestanding reports whether the target has no operating system: no libc, no
// OmniLang runtime, no implicit entry point.
func (t Target) Freestanding() bool { return t.OS == "none" }

// Triple renders the canonical OmniLang triple, e.g. "x86_64-unknown-none"
// or "aarch64-unknown-linux-musl".
func (t Target) Triple() string {
	vendor := "unknown"
	switch t.OS {
	case "darwin":
		vendor = "apple"
	case "windows":
		vendor = "pc"
	}
	s := t.Arch + "-" + vendor + "-" + t.OS
	if t.Env != "" {
		s += "-" + t.Env
	}
	return s
}

// ClangTriple is the triple passed to clang's -target option.
func (t Target) ClangTriple() string {
	if t.Freestanding() {
		return t.Arch + "-unknown-none-elf"
	}
	return t.Triple()
}

// ZigTriple is the triple passed to `zig cc -target`.
func (t Target) ZigTriple() string {
	switch t.OS {
	case "none":
		return t.Arch + "-freestanding-none"
	case "darwin":
		return t.Arch + "-macos"
	}
	return t.Arch + "-" + t.OS + "-" + t.Env
}

func (t Target) String() string { return t.Triple() }

// Host returns the target describing the machine running the compiler. A
// Linux host is assumed to use glibc.
func Host() Target {
	return Target{Arch: normalizeArch(runtime.GOARCH), OS: runtime.GOOS, Env: defaultEnv(runtime.GOOS)}
}

// IsHost reports whether t matches the compiler host.
func (t Target) IsHost() bool { return t == Host() }

func normalizeArch(a string) string {
	switch a {
	case "amd64", "x86_64", "x86-64", "x64":
		return "x86_64"
	case "arm64", "aarch64":
		return "aarch64"
	}
	return a
}

func defaultEnv(osName string) string {
	switch osName {
	case "linux", "windows":
		return "gnu"
	}
	return ""
}

var supportedFreestandingArchs = map[string]bool{"x86_64": true, "aarch64": true}
var supportedHostedArchs = map[string]bool{"x86_64": true, "aarch64": true}

// Parse accepts "<arch>-[<vendor>-]<os>[-<env>]" (e.g. x86_64-linux-gnu,
// aarch64-unknown-linux-musl, x86_64-unknown-none) or "<arch>-elf" (an alias
// for freestanding). An empty string selects the host. The env defaults to
// gnu on Linux and Windows.
func Parse(s string) (Target, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" || s == "native" || s == "host" {
		return Host(), nil
	}
	parts := strings.Split(s, "-")
	arch := normalizeArch(parts[0])
	if arch == "" || len(parts) < 2 {
		return Target{}, fmt.Errorf("invalid target %q: expected <arch>-<os>[-<env>], e.g. x86_64-linux-gnu or x86_64-unknown-none", s)
	}
	var osName, env string
	for _, p := range parts[1:] {
		switch p {
		case "unknown", "pc", "apple":
			// vendor
		case "none", "elf", "freestanding":
			osName = "none"
		case "macos", "macosx", "darwin":
			osName = "darwin"
		case "linux", "windows":
			osName = p
		case "gnu", "musl":
			env = p
		default:
			return Target{}, fmt.Errorf("unsupported target component %q in %q (OS: none, linux, darwin, windows; env: gnu, musl)", p, s)
		}
	}
	if osName == "" {
		return Target{}, fmt.Errorf("invalid target %q: missing OS (none, linux, darwin, windows)", s)
	}
	if env == "" {
		env = defaultEnv(osName)
	}
	t := Target{Arch: arch, OS: osName, Env: env}
	switch {
	case t.Freestanding() && env != "":
		return Target{}, fmt.Errorf("invalid target %q: freestanding targets have no C library (%s)", s, env)
	case t.Freestanding() && !supportedFreestandingArchs[arch]:
		return Target{}, fmt.Errorf("unsupported freestanding architecture %q (supported: x86_64, aarch64)", arch)
	case !t.Freestanding() && !supportedHostedArchs[arch]:
		return Target{}, fmt.Errorf("unsupported architecture %q (supported: x86_64, aarch64)", arch)
	case osName == "darwin" && env != "":
		return Target{}, fmt.Errorf("invalid target %q: darwin has no %s environment", s, env)
	case osName == "windows" && env != "gnu":
		return Target{}, fmt.Errorf("invalid target %q: only windows-gnu (MinGW) is supported", s)
	}
	return t, nil
}
