package types

import (
	"fmt"
	"strconv"
	"strings"
)

// IntBits returns the width of an integer type and whether it is signed.
// ok is false for non-integer types.
func IntBits(typ string) (bits int, signed bool, ok bool) {
	switch typ {
	case "int":
		return 32, true, true
	case "long":
		return 64, true, true
	case "byte":
		return 8, false, true
	}
	return 0, false, false
}

// IntLiteralValue evaluates an integer literal (as written in source, without
// a sign) for the integer type typ and returns its value as typ would hold it.
//
// Decimal literals must lie in typ's range. Hexadecimal (0x), binary (0b) and
// octal (0o) literals denote bit patterns: any value in [0, 2^N) is accepted
// and reinterpreted as an N-bit two's complement value for signed types, so
// (int)0xFFFFFFFF == -1. negate applies a leading unary minus, which is only
// range-checked for decimal literals (-2147483648 is a valid int).
func IntLiteralValue(lit string, typ string, negate bool) (int64, error) {
	bits, signed, ok := IntBits(typ)
	if !ok {
		return 0, fmt.Errorf("%s is not an integer type", typ)
	}
	clean := strings.ReplaceAll(lit, "_", "")
	lower := strings.ToLower(clean)
	if strings.HasPrefix(lower, "0x") || strings.HasPrefix(lower, "0b") || strings.HasPrefix(lower, "0o") {
		base := map[byte]int{'x': 16, 'b': 2, 'o': 8}[lower[1]]
		u, err := strconv.ParseUint(lower[2:], base, 64)
		if err != nil || (bits < 64 && u >= 1<<uint(bits)) {
			return 0, fmt.Errorf("integer literal %s does not fit in %d-bit type %s", lit, bits, typ)
		}
		v := int64(u)
		if signed && bits < 64 && u >= 1<<uint(bits-1) {
			v -= 1 << uint(bits)
		}
		if negate {
			v = wrap(-v, bits, signed)
		}
		return v, nil
	}
	u, err := strconv.ParseUint(clean, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("integer literal %s does not fit in %s", lit, typ)
	}
	var lo, hi uint64 // magnitude limits for negative / positive values
	if signed {
		hi = 1<<uint(bits-1) - 1
		lo = 1 << uint(bits-1)
	} else {
		hi = 1<<uint(bits) - 1
	}
	if (!negate && u > hi) || (negate && u > lo) {
		sign := ""
		if negate {
			sign = "-"
		}
		return 0, fmt.Errorf("integer literal %s%s does not fit in %s", sign, lit, typ)
	}
	if negate {
		return int64(-u), nil
	}
	return int64(u), nil
}

func wrap(v int64, bits int, signed bool) int64 {
	if bits == 64 {
		return v
	}
	m := uint64(v) & (1<<uint(bits) - 1)
	if signed && m >= 1<<uint(bits-1) {
		return int64(m) - 1<<uint(bits)
	}
	return int64(m)
}
