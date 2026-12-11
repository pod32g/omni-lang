package lexer_test

import (
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/lexer"
)

// Diagnostics on huge single-line inputs show a window around the error
// instead of the whole line.
func TestDiagnosticClipsLongLines(t *testing.T) {
	line := strings.Repeat("a", 5000) + "$" + strings.Repeat("b", 5000)
	_, err := lexer.LexAll("long.omni", line)
	if err == nil {
		t.Fatal("expected an error")
	}
	msg := err.Error()
	if len(msg) > 1000 {
		t.Fatalf("diagnostic not clipped (%d bytes):\n%s", len(msg), msg)
	}
	if !strings.Contains(msg, "long.omni:1:5001:") || !strings.Contains(msg, "...aaa") || !strings.Contains(msg, "$bbb") {
		t.Fatalf("unexpected excerpt:\n%s", msg)
	}
	// The caret still points at the offending character.
	lines := strings.Split(msg, "\n")
	for i, l := range lines {
		if strings.Contains(l, "$bbb") && i+1 < len(lines) {
			col := strings.Index(l, "$")
			caret := strings.Index(lines[i+1], "^")
			if col != caret {
				t.Fatalf("caret at %d, '$' at %d:\n%s\n%s", caret, col, l, lines[i+1])
			}
			return
		}
	}
	t.Fatalf("excerpt line not found:\n%s", msg)
}
