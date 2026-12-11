package types

import "testing"

func TestIntLiteralValue(t *testing.T) {
	ok := []struct {
		lit, typ string
		neg      bool
		want     int64
	}{
		{"0", "int", false, 0},
		{"2147483647", "int", false, 2147483647},
		{"2147483648", "int", true, -2147483648},
		{"0xFFFFFFFF", "int", false, -1},
		{"0x80000000", "int", false, -2147483648},
		{"0xFF", "byte", false, 255},
		{"255", "byte", false, 255},
		{"1_000_000", "int", false, 1000000},
		{"0b1010", "int", false, 10},
		{"0o17", "int", false, 15},
		{"9223372036854775807", "long", false, 9223372036854775807},
		{"9223372036854775808", "long", true, -9223372036854775808},
		{"0xFFFFFFFFFFFFFFFF", "long", false, -1},
		{"1099511627776", "long", false, 1 << 40},
		{"0x1_0000_0005", "long", false, 0x100000005},
	}
	for _, tc := range ok {
		got, err := IntLiteralValue(tc.lit, tc.typ, tc.neg)
		if err != nil || got != tc.want {
			t.Errorf("IntLiteralValue(%q,%s,%v) = %d, %v; want %d", tc.lit, tc.typ, tc.neg, got, err, tc.want)
		}
	}
	bad := []struct {
		lit, typ string
		neg      bool
	}{
		{"2147483648", "int", false},
		{"2147483649", "int", true},
		{"0x100000000", "int", false},
		{"256", "byte", false},
		{"1", "byte", true},
		{"0x100", "byte", false},
		{"9223372036854775808", "long", false},
		{"18446744073709551616", "long", false},
		{"0x1_0000_0000_0000_0000", "long", false},
		{"12", "string", false},
	}
	for _, tc := range bad {
		if v, err := IntLiteralValue(tc.lit, tc.typ, tc.neg); err == nil {
			t.Errorf("IntLiteralValue(%q,%s,%v) = %d, want error", tc.lit, tc.typ, tc.neg, v)
		}
	}
}
