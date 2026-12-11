package passes

import (
	"testing"

	"github.com/omni-lang/omni/internal/mir"
)

func c(typ, lit string) cval {
	v, ok := parseConst(typ, lit)
	if !ok {
		panic("bad test constant " + typ + " " + lit)
	}
	return v
}

func TestEvalOpSemantics(t *testing.T) {
	tests := []struct {
		op   string
		args []cval
		want string // "" means: must not fold
	}{
		// int: 32-bit two's complement, wrapping
		{"add", []cval{c("int", "2147483647"), c("int", "1")}, "-2147483648"},
		{"sub", []cval{c("int", "-2147483648"), c("int", "1")}, "2147483647"},
		{"mul", []cval{c("int", "65536"), c("int", "65536")}, "0"},
		{"mul", []cval{c("int", "-3"), c("int", "7")}, "-21"},
		{"div", []cval{c("int", "-7"), c("int", "2")}, "-3"},
		{"div", []cval{c("int", "7"), c("int", "-2")}, "-3"},
		{"mod", []cval{c("int", "-7"), c("int", "2")}, "-1"},
		{"mod", []cval{c("int", "7"), c("int", "-2")}, "1"},
		{"div", []cval{c("int", "-2147483648"), c("int", "-1")}, "-2147483648"},
		{"mod", []cval{c("int", "-2147483648"), c("int", "-1")}, "0"},
		{"div", []cval{c("int", "1"), c("int", "0")}, ""},
		{"mod", []cval{c("int", "1"), c("int", "0")}, ""},
		{"neg", []cval{c("int", "-2147483648")}, "-2147483648"},
		{"bitnot", []cval{c("int", "0")}, "-1"},
		{"bitand", []cval{c("int", "0xF0"), c("int", "0b111100")}, "48"},
		{"bitor", []cval{c("int", "8"), c("int", "1")}, "9"},
		{"bitxor", []cval{c("int", "-1"), c("int", "5")}, "-6"},
		{"lshift", []cval{c("int", "1"), c("int", "31")}, "-2147483648"},
		{"lshift", []cval{c("int", "3"), c("int", "30")}, "-1073741824"},
		{"lshift", []cval{c("int", "1"), c("int", "32")}, ""},
		{"lshift", []cval{c("int", "1"), c("int", "-1")}, ""},
		{"rshift", []cval{c("int", "-8"), c("int", "1")}, "-4"},
		{"cmp.lt", []cval{c("int", "-1"), c("int", "0")}, "true"},
		{"cmp.gte", []cval{c("int", "3"), c("int", "4")}, "false"},
		// long: 64-bit wrapping
		{"add", []cval{c("long", "9223372036854775807"), c("long", "1")}, "-9223372036854775808"},
		{"mul", []cval{c("long", "4294967296"), c("long", "4294967296")}, "0"},
		{"div", []cval{c("long", "-9223372036854775808"), c("long", "-1")}, "-9223372036854775808"},
		{"mod", []cval{c("long", "-9223372036854775808"), c("long", "-1")}, "0"},
		{"div", []cval{c("long", "5"), c("long", "0")}, ""},
		{"lshift", []cval{c("long", "1"), c("long", "63")}, "-9223372036854775808"},
		{"lshift", []cval{c("long", "1"), c("long", "64")}, ""},
		// byte: 8-bit unsigned
		{"add", []cval{c("byte", "255"), c("byte", "1")}, "0"},
		{"sub", []cval{c("byte", "0"), c("byte", "1")}, "255"},
		{"mul", []cval{c("byte", "200"), c("byte", "2")}, "144"},
		{"bitnot", []cval{c("byte", "0")}, "255"},
		{"neg", []cval{c("byte", "1")}, "255"},
		{"rshift", []cval{c("byte", "128"), c("byte", "7")}, "1"},
		{"lshift", []cval{c("byte", "1"), c("byte", "8")}, ""},
		{"div", []cval{c("byte", "255"), c("byte", "0")}, ""},
		// float: binary64, finite results only
		{"add", []cval{c("float", "0.1"), c("float", "0.2")}, "0.30000000000000004"},
		{"mul", []cval{c("float", "1.5"), c("float", "2")}, "3.0"},
		{"div", []cval{c("float", "1"), c("float", "3")}, "0.3333333333333333"},
		{"div", []cval{c("float", "1"), c("float", "0")}, ""},
		{"mul", []cval{c("float", "1e308"), c("float", "10")}, ""},
		{"neg", []cval{c("float", "0.0")}, "-0.0"},
		{"sub", []cval{c("double", "1e-300"), c("double", "1e-300")}, "0.0"},
		{"mod", []cval{c("float", "5.5"), c("float", "2")}, ""},
		{"cmp.lt", []cval{c("float", "0.1"), c("float", "0.2")}, "true"},
		// bool
		{"and", []cval{c("bool", "true"), c("bool", "false")}, "false"},
		{"or", []cval{c("bool", "true"), c("bool", "false")}, "true"},
		{"not", []cval{c("bool", "false")}, "true"},
		{"cmp.eq", []cval{c("bool", "true"), c("bool", "true")}, "true"},
		{"cmp.lt", []cval{c("bool", "true"), c("bool", "false")}, ""},
		{"add", []cval{c("bool", "true"), c("bool", "false")}, ""},
		// mixed operand types are never folded
		{"add", []cval{c("int", "1"), c("long", "1")}, ""},
		{"add", []cval{c("int", "1"), c("float", "1")}, ""},
		// ints are not logical values
		{"and", []cval{c("int", "1"), c("int", "1")}, ""},
	}
	for _, tt := range tests {
		got, ok := evalOp(tt.op, tt.args)
		if tt.want == "" {
			if ok {
				t.Errorf("%s %v: folded to %s, want no fold", tt.op, tt.args, got.literal())
			}
			continue
		}
		if !ok {
			t.Errorf("%s %v: not folded, want %s", tt.op, tt.args, tt.want)
			continue
		}
		if got.literal() != tt.want {
			t.Errorf("%s %v = %s, want %s", tt.op, tt.args, got.literal(), tt.want)
		}
	}
}

func TestParseConst(t *testing.T) {
	for _, tt := range []struct {
		typ, lit string
		ok       bool
	}{
		{"int", "2147483647", true},
		{"int", "2147483648", false}, // out of range: left to the backend
		{"int", "-2147483648", true},
		{"int", "0xFF", true},
		{"int", "0b101", true},
		{"int", "1_000", false},
		{"int", "abc", false},
		{"byte", "256", false},
		{"byte", "-1", false},
		{"long", "9223372036854775807", true},
		{"float", "1.5", true},
		{"float", "0x1p3", false},
		{"float", "1e400", false},
		{"bool", "true", true},
		{"bool", "1", false},
		{"string", `"x"`, false},
		{"char", "'a'", false},
	} {
		if _, ok := parseConst(tt.typ, tt.lit); ok != tt.ok {
			t.Errorf("parseConst(%s, %s) ok=%v, want %v", tt.typ, tt.lit, ok, tt.ok)
		}
	}
}

// runPass applies a single pass to the parsed input, verifies the result and
// compares it with the expected MIR text.
func runPass(t *testing.T, pass func(*mir.Function) bool, before, after string) {
	t.Helper()
	mod := parseMIR(t, before)
	if err := Verify(mod); err != nil {
		t.Fatalf("input does not verify: %v", err)
	}
	for _, fn := range mod.Functions {
		pass(fn)
	}
	if err := Verify(mod); err != nil {
		t.Fatalf("output does not verify: %v\n%s", err, formatMIR(mod))
	}
	if got, want := normalize(formatMIR(mod)), normalize(after); got != want {
		t.Fatalf("unexpected MIR\n--- got\n%s\n--- want\n%s", got, want)
	}
}

func TestConstFoldChains(t *testing.T) {
	runPass(t, ConstFoldFunction, `
func main():int
  block entry:
    %0 = const.int 40:int
    %1 = const.int 2:int
    %2 = add.int %0, %1
    %3 = mul.int %2, 3:int
    %4 = cmp.gt.bool %3, %0
    %5 = not.bool %4
    %6 = neg.int %3
    ret %6
`, `
func main():int
  block entry:
    %0 = const.int 40:int
    %1 = const.int 2:int
    %2 = const.int 42:int
    %3 = const.int 126:int
    %4 = const.bool true:bool
    %5 = const.bool false:bool
    %6 = const.int -126:int
    ret %6
`)
}

// TestConstFoldLoopCounterRegression reproduces the miscompile that got the
// old folder disabled: a mutable loop counter is defined by `const 0` and
// overwritten by `assign` in the loop body. The loop condition must not be
// folded (the old pass would only skip it when the assign targeted the
// const's value directly).
func TestConstFoldLoopCounterRegression(t *testing.T) {
	src := `
func main():int
  block entry:
    %0 = const.int 0:int
    %1 = const.int 0:int
    br while_header_0
  block while_header_0:
    %2 = const.int 10:int
    %3 = cmp.lt.bool %1, %2
    cbr %3, while_body_1, while_exit_2
  block while_body_1:
    %4 = add.int %0, %1
    %5 = assign.int %0, %4
    %6 = const.int 1:int
    %7 = add.int %1, %6
    %8 = assign.int %1, %7
    br while_header_0
  block while_exit_2:
    ret %0
`
	runPass(t, ConstFoldFunction, src, src)
	runPass(t, FoldBranches, src, src)
}

// A register's defining instruction may be folded in place, but its value is
// not propagated to readers because an assign may overwrite it.
func TestConstFoldRegisterNotPropagated(t *testing.T) {
	runPass(t, ConstFoldFunction, `
func f(c:bool):int
  block entry:
    %1 = const.int 1:int
    %2 = add.int %1, 2:int
    cbr %0, then_0, merge_1
  block then_0:
    %3 = assign.int %2, 7:int
    br merge_1
  block merge_1:
    %4 = mul.int %2, 2:int
    ret %4
`, `
func f(c:bool):int
  block entry:
    %1 = const.int 1:int
    %2 = const.int 3:int
    cbr %0, then_0, merge_1
  block then_0:
    %3 = assign.int %2, 7:int
    br merge_1
  block merge_1:
    %4 = mul.int %2, 2:int
    ret %4
`)
}

func TestConstFoldKeepsTrappingAndUntypedOps(t *testing.T) {
	src := `
func main():int
  block entry:
    %0 = const.int 1:int
    %1 = const.int 0:int
    %2 = div.int %0, %1
    %3 = mod.int %0, %1
    %4 = const.long 5:long
    %5 = add.long %4, %4
    %6 = const.string "a":string
    %7 = strcat.string %6, %6
    %8 = add.<infer> %0, %0
    ret %2
`
	runPass(t, ConstFoldFunction, src, src)
}

func TestConstFoldFloat(t *testing.T) {
	runPass(t, ConstFoldFunction, `
func main():float
  block entry:
    %0 = const.float 0.1:float
    %1 = const.float 0.2:float
    %2 = add.float %0, %1
    %3 = div.float %0, 0.0:float
    ret %2
`, `
func main():float
  block entry:
    %0 = const.float 0.1:float
    %1 = const.float 0.2:float
    %2 = const.float 0.30000000000000004:float
    %3 = div.float %0, 0.0:float
    ret %2
`)
}

func TestConstFoldModuleAPI(t *testing.T) {
	mod := parseMIR(t, `
func main():int
  block entry:
    %0 = add.int 40:int, 2:int
    ret %0
`)
	ConstFold(mod)
	if got := mod.Functions[0].Blocks[0].Instructions[0]; got.Op != "const" || got.Operands[0].Literal != "42" {
		t.Fatalf("got %+v", got)
	}
	ConstFold(nil)
}
