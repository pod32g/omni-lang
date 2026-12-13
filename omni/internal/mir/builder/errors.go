package builder

import (
	"fmt"

	"github.com/omni-lang/omni/internal/lexer"
)

// Error reports a construct the type checker accepts but that cannot be
// lowered to MIR. The compiler turns it into a diagnostic quoting the source.
type Error struct {
	Span    lexer.Span
	Message string
	Hint    string
	// Func is the function being lowered. Its name is qualified
	// (std.string.trim) when it comes from an imported module, whose file
	// Span then refers to.
	Func string
}

func (e *Error) Error() string {
	in := ""
	if e.Func != "" {
		in = " in " + e.Func
	}
	return fmt.Sprintf("mir builder: %d:%d: %s%s", e.Span.Start.Line, e.Span.Start.Column, e.Message, in)
}

// unsupported returns an Error at span; hint says what to write instead.
func unsupported(span lexer.Span, hint, format string, args ...interface{}) error {
	return &Error{Span: span, Message: fmt.Sprintf(format, args...), Hint: hint}
}
