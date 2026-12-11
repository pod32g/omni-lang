package target

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	cases := []struct {
		in, triple, zig string
	}{
		{"x86_64-linux-gnu", "x86_64-unknown-linux-gnu", "x86_64-linux-gnu"},
		{"x86_64-linux", "x86_64-unknown-linux-gnu", "x86_64-linux-gnu"},
		{"aarch64-unknown-linux-musl", "aarch64-unknown-linux-musl", "aarch64-linux-musl"},
		{"arm64-linux-musl", "aarch64-unknown-linux-musl", "aarch64-linux-musl"},
		{"x86_64-unknown-none", "x86_64-unknown-none", "x86_64-freestanding-none"},
		{"aarch64-elf", "aarch64-unknown-none", "aarch64-freestanding-none"},
		{"x86_64-apple-darwin", "x86_64-apple-darwin", "x86_64-macos"},
		{"x86_64-windows-gnu", "x86_64-pc-windows-gnu", "x86_64-windows-gnu"},
	}
	for _, c := range cases {
		got, err := Parse(c.in)
		if err != nil {
			t.Errorf("Parse(%q): %v", c.in, err)
			continue
		}
		if got.Triple() != c.triple || got.ZigTriple() != c.zig {
			t.Errorf("Parse(%q) = %s / zig %s, want %s / zig %s", c.in, got.Triple(), got.ZigTriple(), c.triple, c.zig)
		}
	}
	for in, msg := range map[string]string{
		"riscv64-linux-gnu":       "unsupported architecture",
		"x86_64-unknown-none-gnu": "no C library",
		"x86_64-darwin-musl":      "no musl",
		"x86_64-windows-musl":     "windows-gnu",
		"x86_64-linux-uclibc":     "unsupported target component",
		"x86_64":                  "expected <arch>-<os>",
	} {
		if _, err := Parse(in); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("Parse(%q) error = %v, want %q", in, err, msg)
		}
	}
	if h, _ := Parse(""); !h.IsHost() {
		t.Error("empty target must be the host")
	}
}
