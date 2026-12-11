package passes

import (
	"strconv"
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/mir"
	"github.com/omni-lang/omni/internal/mir/printer"
)

// parseMIR parses the textual form produced by internal/mir/printer, which
// keeps the before/after tests below readable. It supports exactly what the
// tests need: params, typed instructions, value/literal operands, ret/br/cbr.
func parseMIR(t *testing.T, src string) *mir.Module {
	t.Helper()
	mod := &mir.Module{}
	var fn *mir.Function
	var block *mir.BasicBlock
	for lineNo, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		fail := func(msg string) { t.Fatalf("parseMIR line %d %q: %s", lineNo+1, line, msg) }
		switch {
		case strings.HasPrefix(line, "global "):
			// global var @name:type = init   (init "<zero>" for none)
			f := strings.Fields(line)
			nt := strings.SplitN(strings.TrimPrefix(f[2], "@"), ":", 2)
			init := strings.Join(f[4:], " ")
			if init == "<zero>" {
				init = ""
			}
			mod.Globals = append(mod.Globals, mir.Global{Name: nt[0], Type: nt[1], Mutable: f[1] == "var", Init: init})
		case strings.HasPrefix(line, "func "):
			open := strings.Index(line, "(")
			closeIdx := strings.LastIndex(line, "):")
			if open < 0 || closeIdx < 0 {
				fail("bad func header")
			}
			fn = &mir.Function{Name: line[5:open], ReturnType: line[closeIdx+2:]}
			if params := line[open+1 : closeIdx]; params != "" {
				for i, p := range strings.Split(params, ",") {
					nt := strings.SplitN(p, ":", 2)
					fn.Params = append(fn.Params, mir.Param{Name: nt[0], Type: nt[1], ID: mir.ValueID(i)})
				}
			}
			mod.Functions = append(mod.Functions, fn)
			block = nil
		case strings.HasPrefix(line, "block "):
			block = &mir.BasicBlock{Name: strings.TrimSuffix(line[6:], ":")}
			fn.Blocks = append(fn.Blocks, block)
		default:
			if block == nil {
				fail("instruction outside block")
			}
			id := mir.InvalidValue
			if strings.HasPrefix(line, "%") {
				eq := strings.Index(line, " = ")
				n, err := strconv.Atoi(line[1:eq])
				if err != nil {
					fail("bad value id")
				}
				id = mir.ValueID(n)
				line = line[eq+3:]
			}
			head, rest, _ := strings.Cut(line, " ")
			var operands []mir.Operand
			if rest != "" {
				for _, o := range strings.Split(rest, ", ") {
					operands = append(operands, parseOperand(t, o))
				}
			}
			switch head {
			case "ret", "br", "cbr", "throw":
				block.Terminator = mir.Terminator{Op: head, Operands: operands}
				continue
			}
			op, typ := splitOpType(head)
			if op == "" {
				fail("unknown op")
			}
			block.Instructions = append(block.Instructions, mir.Instruction{ID: id, Op: op, Type: typ, Operands: operands})
		}
	}
	return mod
}

func splitOpType(head string) (string, string) {
	best := ""
	for op := range opShapes {
		if (head == op || strings.HasPrefix(head, op+".")) && len(op) > len(best) {
			best = op
		}
	}
	if best == "" {
		return "", ""
	}
	return best, strings.TrimPrefix(head[len(best):], ".")
}

func parseOperand(t *testing.T, s string) mir.Operand {
	if strings.HasPrefix(s, "@") {
		return mir.Operand{Kind: mir.OperandLiteral, Literal: s[1:]}
	}
	if strings.HasPrefix(s, "%") {
		n, err := strconv.Atoi(s[1:])
		if err != nil {
			t.Fatalf("bad operand %q", s)
		}
		return mir.Operand{Kind: mir.OperandValue, Value: mir.ValueID(n)}
	}
	if i := strings.LastIndex(s, ":"); i > 0 {
		return mir.Operand{Kind: mir.OperandLiteral, Literal: s[:i], Type: s[i+1:]}
	}
	return mir.Operand{Kind: mir.OperandLiteral, Literal: s}
}

func formatMIR(mod *mir.Module) string { return printer.Format(mod) }

// normalize strips indentation differences so expectations can be written
// with any indentation.
func normalize(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

func TestParseMIRRoundTrip(t *testing.T) {
	src := `
func f(a:int):int
  block entry:
    %1 = const.int 2:int
    %2 = cmp.lt.bool %0, %1
    cbr %2, then_0, merge_1
  block then_0:
    %3 = assign.int %0, %1
    br merge_1
  block merge_1:
    ret %0
`
	mod := parseMIR(t, src)
	if got := normalize(formatMIR(mod)); got != normalize(src) {
		t.Fatalf("round trip mismatch:\n%s", got)
	}
	if err := Verify(mod); err != nil {
		t.Fatal(err)
	}
}
