package types

import "testing"

func TestDecodeStringAndChar(t *testing.T) {
	for lit, want := range map[string]string{
		`""`:               "",
		`"a\n\t\r\\\"\'b"`: "a\n\t\r\\\"'b",
		`"\x41B"`:          "AB",
		`"\xe9"`:           "\xe9", // one byte
		`"café"`:           "café",
		`"\0"`:             "\x00",
	} {
		if got, err := DecodeString(lit); err != nil || got != want {
			t.Errorf("DecodeString(%s) = %q, %v; want %q", lit, got, err, want)
		}
	}
	for lit, want := range map[string]rune{`'A'`: 'A', `'é'`: 'é', `'\xe9'`: 'é', `'€'`: '€', `'\0'`: 0, `'\''`: '\''} {
		if got, err := DecodeChar(lit); err != nil || got != want {
			t.Errorf("DecodeChar(%s) = %q, %v; want %q", lit, got, err, want)
		}
	}
	for _, bad := range []string{``, `"`, `abc`, `"\`, `"\"`, `"\x4"`, `"\u12"`, `"\q"`} {
		if got, err := DecodeString(bad); err == nil {
			t.Errorf("DecodeString(%s) = %q, want an error", bad, got)
		}
	}
	for _, bad := range []string{`''`, `'ab'`, `A`, `"A"`} {
		if got, err := DecodeChar(bad); err == nil {
			t.Errorf("DecodeChar(%s) = %q, want an error", bad, got)
		}
	}
	if got, want := CString("é\x01B\"\\?"), `"\303\251\001B\"\\\?"`; got != want {
		t.Errorf("CString = %s, want %s", got, want)
	}
}
