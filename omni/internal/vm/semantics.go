package vm

import (
	"math"
	"strconv"
	"strings"
)

// Numeric semantics shared with the C backend; see docs/spec/semantics.md.

// PanicExitCode is the process exit status of a runtime panic.
const PanicExitCode = 101

// PanicError is a runtime panic. Runners print "panic: <Msg>" to stderr and
// exit with PanicExitCode.
type PanicError struct {
	Msg string
}

func (e PanicError) Error() string {
	return "panic: " + e.Msg
}

var errIntDivZero = PanicError{Msg: "integer division by zero"}

// intWidth returns the bit width and signedness of an OmniLang integer type,
// or 0 if typ is not a fixed-width integer type.
func intWidth(typ string) (bits uint, signed bool) {
	switch typ {
	case "int":
		return 32, true
	case "long":
		return 64, true
	case "byte":
		return 8, false
	}
	return 0, false
}

// WrapInt truncates v to the width of the integer type typ (two's complement).
// Values of other types are returned unchanged.
func WrapInt(typ string, v int) int {
	switch typ {
	case "int":
		return int(int32(v))
	case "long":
		return int(int64(v))
	case "byte":
		return int(uint8(v))
	}
	return v
}

// shiftMask returns the mask applied to shift counts for typ.
func shiftMask(typ string) int {
	if bits, _ := intWidth(typ); bits != 0 {
		return int(bits - 1)
	}
	return 63
}

// FloatToInt converts f to the integer type typ: truncation toward zero,
// NaN converts to 0 and out-of-range values saturate.
func FloatToInt(typ string, f float64) int {
	if math.IsNaN(f) {
		return 0
	}
	bits, signed := intWidth(typ)
	if bits == 0 {
		bits, signed = 64, true
	}
	var lo, hi float64
	if signed {
		lo = -math.Ldexp(1, int(bits-1))
		hi = math.Ldexp(1, int(bits-1))
	} else {
		lo = 0
		hi = math.Ldexp(1, int(bits))
	}
	if f <= lo {
		if signed {
			return -1 << (bits - 1)
		}
		return 0
	}
	if f >= hi {
		if signed {
			return 1<<(bits-1) - 1
		}
		return 1<<bits - 1
	}
	return int(f)
}

// FormatFloat renders f as the shortest of %.15g, %.16g and %.17g that
// round-trips, and NaN, Inf, -Inf for the special values. The C runtime's
// omni_float_to_string implements the identical algorithm.
func FormatFloat(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Inf"
	case math.IsInf(f, -1):
		return "-Inf"
	}
	var s string
	for prec := 15; prec <= 17; prec++ {
		s = strconv.FormatFloat(f, 'g', prec, 64)
		if back, err := strconv.ParseFloat(s, 64); err == nil && back == f {
			break
		}
	}
	return s
}

// printable converts a value for std.io.print/println: floats use
// FormatFloat, chars print as their UTF-8 encoding.
func printable(res Result) interface{} {
	if c, ok := res.Value.(int); ok && res.Type == "char" {
		return string(rune(c))
	}
	switch v := res.Value.(type) {
	case float64:
		return FormatFloat(v)
	case float32:
		return FormatFloat(float64(v))
	}
	return res.Value
}

// charLiteralValue returns the code point of a char literal such as 'A' or
// '\n' (same escapes as string literals).
func charLiteralValue(lit string) int {
	if len(lit) >= 2 && lit[0] == '\'' && lit[len(lit)-1] == '\'' {
		lit = lit[1 : len(lit)-1]
	}
	for _, r := range decodeStringLiteral("\"" + lit + "\"") {
		return int(r)
	}
	return 0
}

// decodeStringLiteral decodes a quoted string literal with the lexer's escape
// sequences: \n \t \r \\ \" \' \0 \xHH \uHHHH. Unquoted input is returned
// as is (minus stray quotes).
func decodeStringLiteral(lit string) string {
	if len(lit) < 2 || lit[0] != '"' || lit[len(lit)-1] != '"' {
		return strings.Trim(lit, "\"")
	}
	body := lit[1 : len(lit)-1]
	if !strings.Contains(body, "\\") {
		return body
	}
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c != '\\' || i+1 >= len(body) {
			b.WriteByte(c)
			continue
		}
		i++
		switch body[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '0':
			b.WriteByte(0)
		case 'x':
			if i+2 < len(body) {
				if v, err := strconv.ParseUint(body[i+1:i+3], 16, 8); err == nil {
					b.WriteByte(byte(v))
					i += 2
					continue
				}
			}
			b.WriteString("\\x")
		case 'u':
			if i+4 < len(body) {
				if v, err := strconv.ParseUint(body[i+1:i+5], 16, 32); err == nil {
					b.WriteRune(rune(v))
					i += 4
					continue
				}
			}
			b.WriteString("\\u")
		default: // \\ \" \'
			b.WriteByte(body[i])
		}
	}
	return b.String()
}
