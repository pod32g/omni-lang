package lexer

import (
	"errors"
	"fmt"
	"strings"
)

// Diagnostic conveys a lexing failure with caret formatted context.
type Diagnostic struct {
	File             string
	Message          string
	Hint             string
	Span             Span
	Line             string
	Context          []string
	ContextStartLine int
	Severity         Severity
	Category         string
}

// NewDiagnostic builds a diagnostic for span in the file whose lines are
// given, quoting the source around it.
func NewDiagnostic(file string, lines []string, span Span, message, hint string, severity Severity, category string) Diagnostic {
	if span.Start.Line < 1 || span.Start.Line > len(lines) {
		span.Start.Line = 1
		span.Start.Column = 1
	}
	lineText := ""
	if span.Start.Line-1 < len(lines) {
		lineText = lines[span.Start.Line-1]
	}
	context, contextStart := BuildContext(lines, span)
	return Diagnostic{
		File:             file,
		Message:          message,
		Hint:             hint,
		Span:             span,
		Line:             lineText,
		Context:          context,
		ContextStartLine: contextStart,
		Severity:         severity,
		Category:         category,
	}
}

// MaxDiagnostics is how many diagnostics a compiler stage reports before it
// stops collecting more; this keeps output bounded for garbage input.
const MaxDiagnostics = 100

// TooManyDiagnostics builds the note that replaces the first diagnostic over
// MaxDiagnostics; next is that diagnostic, used for its position.
func TooManyDiagnostics(file string, next error) Diagnostic {
	d := Diagnostic{
		File:     file,
		Message:  fmt.Sprintf("too many errors; stopped after %d", MaxDiagnostics),
		Severity: Error,
	}
	var nd Diagnostic
	if errors.As(next, &nd) {
		d.Span = Span{Start: nd.Span.Start, End: nd.Span.Start}
	}
	return d
}

// Severity represents the severity level of a diagnostic.
type Severity int

const (
	Error Severity = iota
	Warning
	Info
)

// Error satisfies the error interface using the canonical OmniLang diagnostic
// format.
func (d Diagnostic) Error() string {
	var b strings.Builder

	// Set default severity if not specified
	severity := d.Severity
	if severity == 0 {
		severity = Error
	}

	// Format severity string
	severityStr := "error"
	switch severity {
	case Warning:
		severityStr = "warning"
	case Info:
		severityStr = "info"
	}

	// Add category if specified
	categoryStr := ""
	if d.Category != "" {
		categoryStr = " [" + d.Category + "]"
	}

	fmt.Fprintf(&b, "%s:%d:%d: %s%s: %s\n", d.File, d.Span.Start.Line, d.Span.Start.Column, severityStr, categoryStr, d.Message)

	// Prefer multi-line context if available
	if len(d.Context) > 0 {
		for idx, line := range d.Context {
			lineNo := d.ContextStartLine + idx
			span := d.Span
			if lineNo == d.Span.Start.Line {
				line, span = clipLine(line, d.Span)
			} else {
				line, _ = clipLine(line, Span{Start: Position{Line: lineNo, Column: 1}})
			}
			fmt.Fprintf(&b, "%6d | %s\n", lineNo, line)
			if lineNo == d.Span.Start.Line {
				highlight := buildHighlightLine(line, span)
				fmt.Fprintf(&b, "%6s | %s\n", "", highlight)
			}
		}
	} else if d.Line != "" {
		// Backwards compatibility: single-line context
		line, span := clipLine(d.Line, d.Span)
		b.WriteString("  ")
		b.WriteString(line)
		b.WriteByte('\n')

		b.WriteString("  ")
		caretPos := span.Start.Column
		if caretPos < 1 {
			caretPos = 1
		}
		for i := 1; i < caretPos; i++ {
			b.WriteByte(' ')
		}

		if span.End.Column > span.Start.Column {
			width := span.End.Column - span.Start.Column
			for i := 0; i < width; i++ {
				b.WriteByte('~')
			}
		} else {
			b.WriteString("^~~")
		}
	}

	if strings.TrimSpace(d.Hint) != "" {
		b.WriteString("  hint: ")
		b.WriteString(d.Hint)
		b.WriteByte('\n')
	}

	return b.String()
}

// maxExcerptWidth bounds how many characters of a source line are shown in a
// diagnostic, so errors in huge single-line inputs stay readable and cheap.
const maxExcerptWidth = 160

// clipLine shortens lines longer than maxExcerptWidth to a window around the
// span start, marking cut ends with "...", and shifts the span to match.
func clipLine(line string, span Span) (string, Span) {
	if len(line) <= maxExcerptWidth {
		return line, span
	}
	runes := []rune(line)
	if len(runes) <= maxExcerptWidth {
		return line, span
	}
	start := span.Start.Column - 1 - maxExcerptWidth/2
	if start > len(runes)-maxExcerptWidth {
		start = len(runes) - maxExcerptWidth
	}
	if start < 0 {
		start = 0
	}
	end := start + maxExcerptWidth
	prefix, suffix := "", ""
	if start > 0 {
		prefix = "..."
	}
	if end < len(runes) {
		suffix = "..."
	}
	shift := start - len(prefix)
	span.Start.Column -= shift
	if span.End.Line != span.Start.Line {
		span.End = span.Start
	} else {
		span.End.Column -= shift
		if span.End.Column > maxExcerptWidth+len(prefix)+1 {
			span.End.Column = maxExcerptWidth + len(prefix) + 1
		}
	}
	return prefix + string(runes[start:end]) + suffix, span
}

func buildHighlightLine(line string, span Span) string {
	caretPos := span.Start.Column
	if caretPos < 1 {
		caretPos = 1
	}
	width := span.End.Column - span.Start.Column
	if width <= 0 {
		width = 1
	}
	if caretPos-1 > len(line) {
		caretPos = len(line) + 1
	}
	if caretPos-1+width > len(line) {
		width = len(line) - (caretPos - 1)
		if width < 1 {
			width = 1
		}
	}
	return strings.Repeat(" ", caretPos-1) + strings.Repeat("^", width)
}

// BuildContext extracts a small snippet of lines around the diagnostic span for display.
func BuildContext(lines []string, span Span) ([]string, int) {
	if span.Start.Line <= 0 || len(lines) == 0 {
		return nil, 0
	}
	start := span.Start.Line - 2
	if start < 0 {
		start = 0
	}
	end := span.End.Line + 1
	if end <= span.Start.Line {
		end = span.Start.Line + 1
	}
	if end > len(lines) {
		end = len(lines)
	}
	if start >= len(lines) {
		return nil, 0
	}
	if end <= start {
		end = start + 1
		if end > len(lines) {
			end = len(lines)
		}
	}
	context := append([]string{}, lines[start:end]...)
	return context, start + 1
}
