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
	OS   string // "none" (freestanding), "darwin", "linux", "windows", ...
}

// Freestanding reports whether the target has no operating system: no libc, no
// OmniLang runtime, no implicit entry point.
func (t Target) Freestanding() bool { return t.OS == "none" }

// Triple renders the canonical OmniLang triple, e.g. "x86_64-unknown-none".
func (t Target) Triple() string {
	vendor := "unknown"
	if t.OS == "darwin" {
		vendor = "apple"
	}
	return t.Arch + "-" + vendor + "-" + t.OS
}

// ClangTriple is the triple passed to clang's -target option.
func (t Target) ClangTriple() string {
	if t.Freestanding() {
		return t.Arch + "-unknown-none-elf"
	}
	return t.Triple()
}

func (t Target) String() string { return t.Triple() }

// Host returns the target describing the machine running the compiler.
func Host() Target {
	return Target{Arch: normalizeArch(runtime.GOARCH), OS: runtime.GOOS}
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

var supportedFreestandingArchs = map[string]bool{"x86_64": true, "aarch64": true}

// Parse accepts "<arch>-<vendor>-<os>[-<env>]", "<arch>-<os>" or "<arch>-elf"
// (an alias for freestanding). An empty string selects the host.
func Parse(s string) (Target, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" || s == "native" || s == "host" {
		return Host(), nil
	}
	parts := strings.Split(s, "-")
	arch := normalizeArch(parts[0])
	if arch == "" {
		return Target{}, fmt.Errorf("invalid target %q", s)
	}
	var osName string
	switch len(parts) {
	case 1:
		return Target{}, fmt.Errorf("invalid target %q: expected <arch>-<os>, e.g. x86_64-unknown-none", s)
	case 2:
		osName = parts[1]
	default:
		osName = parts[2]
	}
	switch osName {
	case "none", "elf", "freestanding":
		osName = "none"
	case "macos", "macosx", "darwin":
		osName = "darwin"
	case "linux", "windows":
	default:
		return Target{}, fmt.Errorf("unsupported target OS %q in %q (supported: none, linux, darwin, windows)", osName, s)
	}
	t := Target{Arch: arch, OS: osName}
	if t.Freestanding() && !supportedFreestandingArchs[arch] {
		return Target{}, fmt.Errorf("unsupported freestanding architecture %q (supported: x86_64, aarch64)", arch)
	}
	return t, nil
}
