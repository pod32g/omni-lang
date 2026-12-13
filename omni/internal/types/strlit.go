package types

import (
	"fmt"
	"strconv"
	"strings"
)

// DecodeString returns the bytes of a quoted string literal, with the escapes
// the lexer accepts: \n \t \r \\ \" \' \0 \xHH \uHHHH. \xHH is one byte,
// \uHHHH the UTF-8 encoding of a code point.
func DecodeString(lit string) (string, error) {
	if len(lit) < 2 || lit[0] != '"' || lit[len(lit)-1] != '"' {
		return "", fmt.Errorf("not a quoted string")
	}
	return unescape(lit[1:len(lit)-1], func(b *strings.Builder, v byte) { b.WriteByte(v) })
}

// DecodeChar returns the code point of a char literal such as 'A', '\n' or
// '\xe9'. Here \xHH is the code point HH, not a byte.
func DecodeChar(lit string) (rune, error) {
	if len(lit) < 3 || lit[0] != '\'' || lit[len(lit)-1] != '\'' {
		return 0, fmt.Errorf("not a quoted char")
	}
	s, err := unescape(lit[1:len(lit)-1], func(b *strings.Builder, v byte) { b.WriteRune(rune(v)) })
	if err != nil {
		return 0, err
	}
	runes := []rune(s)
	if len(runes) != 1 {
		return 0, fmt.Errorf("a char literal holds one character, got %d", len(runes))
	}
	return runes[0], nil
}

func unescape(body string, hex func(*strings.Builder, byte)) (string, error) {
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] != '\\' {
			b.WriteByte(body[i])
			continue
		}
		i++
		if i >= len(body) {
			return "", fmt.Errorf("trailing backslash")
		}
		switch body[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '\\', '"', '\'':
			b.WriteByte(body[i])
		case '0':
			b.WriteByte(0)
		case 'x', 'u':
			digits := 2
			if body[i] == 'u' {
				digits = 4
			}
			if i+digits >= len(body) {
				return "", fmt.Errorf("short \\%c escape", body[i])
			}
			v, err := strconv.ParseUint(body[i+1:i+1+digits], 16, 32)
			if err != nil {
				return "", err
			}
			if digits == 2 {
				hex(&b, byte(v))
			} else {
				b.WriteRune(rune(v))
			}
			i += digits
		default:
			return "", fmt.Errorf("unknown escape \\%c", body[i])
		}
	}
	return b.String(), nil
}

// CString renders bytes as a C string literal using only printable ASCII.
// Everything else becomes a three-digit octal escape, which, unlike \x,
// cannot swallow following hex digits.
func CString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '?':
			b.WriteString(`\?`) // avoid trigraphs
		case c >= 0x20 && c < 0x7f:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "\\%03o", c)
		}
	}
	b.WriteByte('"')
	return b.String()
}
