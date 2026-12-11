package differential

import (
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// This file holds a seeded random program generator together with an
// evaluator implementing docs/spec/semantics.md, so every generated program
// comes with the outcome the spec requires and no backend is blindly trusted.

type typ int

const (
	tInt typ = iota
	tLong
	tByte
	tFloat
	tBool
)

var typeNames = [...]string{"int", "long", "byte", "float", "bool"}

func (t typ) String() string { return typeNames[t] }

func (t typ) isInt() bool { return t == tInt || t == tLong || t == tByte }

func (t typ) bits() uint {
	switch t {
	case tInt:
		return 32
	case tLong:
		return 64
	case tByte:
		return 8
	}
	return 0
}

// value is a runtime value. Integers are kept sign-/zero-extended in i.
type value struct {
	t typ
	i int64
	f float64
	b bool
}

func wrap(t typ, x int64) int64 {
	switch t {
	case tInt:
		return int64(int32(x))
	case tByte:
		return int64(uint8(x))
	}
	return x
}

// floatToInt converts per spec: truncate, NaN -> 0, saturate.
func floatToInt(t typ, f float64) int64 {
	if math.IsNaN(f) {
		return 0
	}
	var lo, hi float64
	var min, max int64
	switch t {
	case tInt:
		lo, hi, min, max = -2147483648.0, 2147483648.0, math.MinInt32, math.MaxInt32
	case tLong:
		lo, hi, min, max = -9223372036854775808.0, 9223372036854775808.0, math.MinInt64, math.MaxInt64
	case tByte:
		lo, hi, min, max = 0, 256, 0, 255
	}
	if f <= lo {
		return min
	}
	if f >= hi {
		return max
	}
	return int64(f)
}

// formatFloat is the spec's float-to-string algorithm, written independently
// of the implementations under test.
func formatFloat(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Inf"
	case math.IsInf(f, -1):
		return "-Inf"
	}
	var s string
	for p := 15; p <= 17; p++ {
		s = strconv.FormatFloat(f, 'g', p, 64)
		if back, _ := strconv.ParseFloat(s, 64); back == f {
			break
		}
	}
	return s
}

func (v value) String() string {
	switch v.t {
	case tFloat:
		return formatFloat(v.f)
	case tBool:
		return strconv.FormatBool(v.b)
	}
	return strconv.FormatInt(v.i, 10)
}

// ---- AST ----

type exprKind int

const (
	eLit exprKind = iota
	eVar
	eBin
	eUn
	eCast
	eCall
)

type expr struct {
	kind exprKind
	t    typ
	op   string
	lit  value
	name string
	a, b *expr
	args []*expr
	fn   *fnDef
}

type stmtKind int

const (
	sDecl stmtKind = iota
	sAssign
	sPrint
	sIf
	sWhile
	sFor
	sReturn
)

type stmt struct {
	kind       stmtKind
	name       string
	t          typ
	e          *expr
	then, els  []*stmt
	body       []*stmt
	iterations int
}

type param struct {
	name string
	t    typ
}

type fnDef struct {
	name   string
	params []param
	ret    typ
	body   []*stmt
}

type program struct {
	fns  []*fnDef
	main []*stmt
}

// ---- rendering ----

func (e *expr) render() string {
	switch e.kind {
	case eLit:
		switch e.t {
		case tInt:
			return strconv.FormatInt(e.lit.i, 10)
		case tLong, tByte:
			return fmt.Sprintf("((%s)%d)", e.t, e.lit.i)
		case tFloat:
			s := strconv.FormatFloat(e.lit.f, 'f', -1, 64)
			if !strings.Contains(s, ".") {
				s += ".0"
			}
			return s
		case tBool:
			return strconv.FormatBool(e.lit.b)
		}
	case eVar:
		return e.name
	case eBin:
		l, r := e.a.render(), e.b.render()
		if (e.op == "<" || e.op == "<=") && (r[0] < '0' || r[0] > '9') {
			// Known parser issue: `x < (` and `x < y` are taken for the start
			// of generic type arguments, which later splits `>>` into two `>`
			// tokens. Render the mirrored comparison instead.
			return "(" + r + " " + strings.Replace(e.op, "<", ">", 1) + " " + l + ")"
		}
		return "(" + l + " " + e.op + " " + r + ")"
	case eUn:
		// Never parenthesize a bare identifier: the parser reads `(x)` after an
		// operator as a cast to type x.
		return "(" + e.op + e.a.render() + ")"
	case eCast:
		return "((" + e.t.String() + ")" + e.a.render() + ")"
	case eCall:
		args := make([]string, len(e.args))
		for i, a := range e.args {
			args[i] = a.render()
		}
		return e.fn.name + "(" + strings.Join(args, ", ") + ")"
	}
	panic("unreachable")
}

func renderBlock(b *strings.Builder, stmts []*stmt, indent string) {
	for _, s := range stmts {
		switch s.kind {
		case sDecl:
			fmt.Fprintf(b, "%svar %s:%s = %s\n", indent, s.name, s.t, s.e.render())
		case sAssign:
			fmt.Fprintf(b, "%s%s = %s\n", indent, s.name, s.e.render())
		case sPrint:
			fmt.Fprintf(b, "%sstd.io.println(%s)\n", indent, s.e.render())
		case sIf:
			fmt.Fprintf(b, "%sif %s {\n", indent, s.e.render())
			renderBlock(b, s.then, indent+"    ")
			if len(s.els) > 0 {
				fmt.Fprintf(b, "%s} else {\n", indent)
				renderBlock(b, s.els, indent+"    ")
			}
			fmt.Fprintf(b, "%s}\n", indent)
		case sWhile:
			fmt.Fprintf(b, "%svar %s:int = 0\n", indent, s.name)
			fmt.Fprintf(b, "%swhile (%s < %d) {\n", indent, s.name, s.iterations)
			renderBlock(b, s.body, indent+"    ")
			fmt.Fprintf(b, "%s    %s = (%s + 1)\n", indent, s.name, s.name)
			fmt.Fprintf(b, "%s}\n", indent)
		case sFor:
			fmt.Fprintf(b, "%sfor %s:int = 0; %s < %d; %s++ {\n", indent, s.name, s.name, s.iterations, s.name)
			renderBlock(b, s.body, indent+"    ")
			fmt.Fprintf(b, "%s}\n", indent)
		case sReturn:
			fmt.Fprintf(b, "%sreturn %s\n", indent, s.e.render())
		}
	}
}

func (p *program) render(header string) string {
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("import std.io\n\n")
	for _, f := range p.fns {
		ps := make([]string, len(f.params))
		for i, p := range f.params {
			ps[i] = p.name + ":" + p.t.String()
		}
		fmt.Fprintf(&b, "func %s(%s):%s {\n", f.name, strings.Join(ps, ", "), f.ret)
		renderBlock(&b, f.body, "    ")
		b.WriteString("}\n\n")
	}
	b.WriteString("func main():int {\n")
	renderBlock(&b, p.main, "    ")
	b.WriteString("}\n")
	return b.String()
}

// ---- evaluation ----

type divZero struct{}

// eagerHazard is raised when a short-circuited operand would panic. The MIR
// builder currently evaluates both operands of && and || (known issue), so
// such programs are regenerated rather than reported.
type eagerHazard struct{}

type returnSignal struct{ v value }

type evaluator struct {
	out strings.Builder
}

func (ev *evaluator) eval(e *expr, env map[string]value) value {
	switch e.kind {
	case eLit:
		return e.lit
	case eVar:
		v, ok := env[e.name]
		if !ok {
			panic("generator bug: unbound " + e.name)
		}
		return v
	case eUn:
		x := ev.eval(e.a, env)
		switch e.op {
		case "-":
			if e.t == tFloat {
				return value{t: tFloat, f: -x.f}
			}
			return value{t: e.t, i: wrap(e.t, -x.i)}
		case "~":
			return value{t: e.t, i: wrap(e.t, ^x.i)}
		case "!":
			return value{t: tBool, b: !x.b}
		}
	case eCast:
		x := ev.eval(e.a, env)
		switch {
		case e.t == tFloat && x.t == tFloat:
			return x
		case e.t == tFloat:
			return value{t: tFloat, f: float64(x.i)}
		case x.t == tFloat:
			return value{t: e.t, i: floatToInt(e.t, x.f)}
		default:
			return value{t: e.t, i: wrap(e.t, x.i)}
		}
	case eCall:
		args := make([]value, len(e.args))
		for i, a := range e.args {
			args[i] = ev.eval(a, env)
		}
		return ev.call(e.fn, args)
	case eBin:
		if e.op == "&&" || e.op == "||" {
			l := ev.eval(e.a, env)
			if (e.op == "&&" && !l.b) || (e.op == "||" && l.b) {
				ev.probe(e.b, env)
				return l
			}
			return ev.eval(e.b, env)
		}
		return binop(e.op, ev.eval(e.a, env), ev.eval(e.b, env))
	}
	panic("unreachable")
}

// probe evaluates a short-circuited operand and turns a panic into eagerHazard.
func (ev *evaluator) probe(e *expr, env map[string]value) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(divZero); ok {
				panic(eagerHazard{})
			}
			panic(r)
		}
	}()
	shadow := &evaluator{}
	shadow.eval(e, env)
}

func binop(op string, l, r value) value {
	if l.t == tFloat {
		switch op {
		case "+":
			return value{t: tFloat, f: l.f + r.f}
		case "-":
			return value{t: tFloat, f: l.f - r.f}
		case "*":
			return value{t: tFloat, f: l.f * r.f}
		case "/":
			return value{t: tFloat, f: l.f / r.f}
		case "%":
			return value{t: tFloat, f: math.Mod(l.f, r.f)}
		case "<":
			return value{t: tBool, b: l.f < r.f}
		case "<=":
			return value{t: tBool, b: l.f <= r.f}
		case ">":
			return value{t: tBool, b: l.f > r.f}
		case ">=":
			return value{t: tBool, b: l.f >= r.f}
		case "==":
			return value{t: tBool, b: l.f == r.f}
		case "!=":
			return value{t: tBool, b: l.f != r.f}
		}
	}
	if l.t == tBool {
		switch op {
		case "==":
			return value{t: tBool, b: l.b == r.b}
		case "!=":
			return value{t: tBool, b: l.b != r.b}
		}
	}
	t := l.t
	mask := uint64(t.bits() - 1)
	switch op {
	case "+":
		return value{t: t, i: wrap(t, l.i+r.i)}
	case "-":
		return value{t: t, i: wrap(t, l.i-r.i)}
	case "*":
		return value{t: t, i: wrap(t, l.i*r.i)}
	case "/":
		if r.i == 0 {
			panic(divZero{})
		}
		return value{t: t, i: wrap(t, l.i/r.i)} // Go: MinInt64 / -1 == MinInt64
	case "%":
		if r.i == 0 {
			panic(divZero{})
		}
		return value{t: t, i: wrap(t, l.i%r.i)}
	case "&":
		return value{t: t, i: l.i & r.i}
	case "|":
		return value{t: t, i: l.i | r.i}
	case "^":
		return value{t: t, i: wrap(t, l.i^r.i)}
	case "<<":
		return value{t: t, i: wrap(t, l.i<<(uint64(r.i)&mask))}
	case ">>":
		return value{t: t, i: l.i >> (uint64(r.i) & mask)}
	case "<":
		return value{t: tBool, b: l.i < r.i}
	case "<=":
		return value{t: tBool, b: l.i <= r.i}
	case ">":
		return value{t: tBool, b: l.i > r.i}
	case ">=":
		return value{t: tBool, b: l.i >= r.i}
	case "==":
		return value{t: tBool, b: l.i == r.i}
	case "!=":
		return value{t: tBool, b: l.i != r.i}
	}
	panic("unknown op " + op)
}

func (ev *evaluator) call(f *fnDef, args []value) (ret value) {
	env := map[string]value{}
	for i, p := range f.params {
		env[p.name] = args[i]
	}
	defer func() {
		if r := recover(); r != nil {
			if rs, ok := r.(returnSignal); ok {
				ret = rs.v
				return
			}
			panic(r)
		}
	}()
	ev.exec(f.body, env)
	panic("generator bug: function without return")
}

func (ev *evaluator) exec(stmts []*stmt, env map[string]value) {
	for _, s := range stmts {
		switch s.kind {
		case sDecl, sAssign:
			env[s.name] = ev.eval(s.e, env)
		case sPrint:
			ev.out.WriteString(ev.eval(s.e, env).String() + "\n")
		case sIf:
			if ev.eval(s.e, env).b {
				ev.exec(s.then, env)
			} else {
				ev.exec(s.els, env)
			}
		case sWhile, sFor:
			for i := 0; i < s.iterations; i++ {
				env[s.name] = value{t: tInt, i: int64(i)}
				ev.exec(s.body, env)
			}
		case sReturn:
			panic(returnSignal{ev.eval(s.e, env)})
		}
	}
}

// expected computes the outcome the spec requires. ok is false if the program
// depends on a known, separately tracked issue and should be regenerated.
func (p *program) expected() (out outcome, ok bool) {
	ev := &evaluator{}
	defer func() {
		r := recover()
		switch r := r.(type) {
		case nil:
		case returnSignal:
			out = outcome{Stdout: ev.out.String(), Exit: int(r.v.i) & 0xff}
			ok = true
		case divZero:
			out = outcome{Stdout: ev.out.String(), Stderr: "panic: integer division by zero\n", Exit: 101}
			ok = true
		case eagerHazard:
			ok = false
		default:
			panic(r)
		}
	}()
	ev.exec(p.main, map[string]value{})
	panic("generator bug: main without return")
}

// ---- generation ----

type scope struct {
	vars map[typ][]string
}

type gen struct {
	r      *rand.Rand
	fns    []*fnDef
	nextID int
	// assigned holds variables already assigned in the current outermost
	// loop; branchAssign enables assignments inside if branches. Both work
	// around the MIR builder emitting reads of values defined on only one path
	// (known issue): at most one assignment per variable per loop, and none
	// inside branches unless OMNI_DIFF_BRANCH_ASSIGN=1.
	assigned     map[string]bool
	inLoop       bool
	branchAssign bool
}

var valueTypes = []typ{tInt, tInt, tLong, tByte, tFloat, tBool}

func (g *gen) fresh(prefix string) string {
	g.nextID++
	return fmt.Sprintf("%s%d", prefix, g.nextID)
}

func (g *gen) literal(t typ) *expr {
	e := &expr{kind: eLit, t: t, lit: value{t: t}}
	switch t {
	case tInt, tLong:
		switch g.r.Intn(4) {
		case 0:
			e.lit.i = int64(g.r.Intn(10))
		case 1:
			e.lit.i = int64(g.r.Intn(1000))
		case 2:
			e.lit.i = int64([]int{2147483647, 2147483646, 65535, 65536, 46341, 1 << 30}[g.r.Intn(6)])
		default:
			e.lit.i = int64(g.r.Int31())
		}
	case tByte:
		e.lit.i = int64(g.r.Intn(256))
	case tFloat:
		e.lit.f = []float64{0, 0.1, 0.2, 0.5, 1, 1.5, 2.25, 3, 10, 1e-3, 123.456, 1e10, 3.14159, 0.3}[g.r.Intn(14)]
	case tBool:
		e.lit.b = g.r.Intn(2) == 0
	}
	return e
}

func (g *gen) expr(t typ, sc *scope, depth int) *expr {
	if depth <= 0 || g.r.Intn(4) == 0 {
		if vs := sc.vars[t]; len(vs) > 0 && g.r.Intn(3) != 0 {
			return &expr{kind: eVar, t: t, name: vs[g.r.Intn(len(vs))]}
		}
		return g.literal(t)
	}
	switch t {
	case tBool:
		switch g.r.Intn(5) {
		case 0, 1:
			ot := []typ{tInt, tLong, tByte, tFloat}[g.r.Intn(4)]
			op := []string{"<", "<=", ">", ">=", "==", "!="}[g.r.Intn(6)]
			return &expr{kind: eBin, t: tBool, op: op, a: g.expr(ot, sc, depth-1), b: g.expr(ot, sc, depth-1)}
		case 2:
			op := []string{"&&", "||", "==", "!="}[g.r.Intn(4)]
			return &expr{kind: eBin, t: tBool, op: op, a: g.expr(tBool, sc, depth-1), b: g.expr(tBool, sc, depth-1)}
		case 3:
			return &expr{kind: eUn, t: tBool, op: "!", a: g.expr(tBool, sc, depth-1)}
		}
	case tFloat:
		switch g.r.Intn(6) {
		case 0, 1, 2:
			op := []string{"+", "-", "*", "/", "%"}[g.r.Intn(5)]
			return &expr{kind: eBin, t: t, op: op, a: g.expr(t, sc, depth-1), b: g.expr(t, sc, depth-1)}
		case 3:
			return &expr{kind: eUn, t: t, op: "-", a: g.expr(t, sc, depth-1)}
		case 4:
			from := []typ{tInt, tLong, tByte}[g.r.Intn(3)]
			return &expr{kind: eCast, t: t, a: g.expr(from, sc, depth-1)}
		}
	default: // integer types
		switch g.r.Intn(8) {
		case 0, 1, 2:
			op := []string{"+", "-", "*", "+", "-", "*", "/", "%"}[g.r.Intn(8)]
			e := &expr{kind: eBin, t: t, op: op, a: g.expr(t, sc, depth-1), b: g.expr(t, sc, depth-1)}
			if (op == "/" || op == "%") && g.r.Intn(8) != 0 {
				// Mostly keep divisors non-zero so programs run to the end.
				one := &expr{kind: eLit, t: t, lit: value{t: t, i: 1}}
				e.b = &expr{kind: eBin, t: t, op: "|", a: e.b, b: one}
			}
			return e
		case 3:
			op := []string{"&", "|", "^", "<<", ">>"}[g.r.Intn(5)]
			e := &expr{kind: eBin, t: t, op: op, a: g.expr(t, sc, depth-1), b: g.expr(t, sc, depth-1)}
			if op == "|" && e.a.kind == eVar && e.b.kind == eVar {
				// Known parser issue: `(a | b)` parses as a cast to a union type.
				e.b = g.literal(t)
			}
			return e
		case 4:
			return &expr{kind: eUn, t: t, op: []string{"-", "~"}[g.r.Intn(2)], a: g.expr(t, sc, depth-1)}
		case 5:
			from := []typ{tInt, tLong, tByte, tFloat}[g.r.Intn(4)]
			if from == t {
				from = tFloat
			}
			return &expr{kind: eCast, t: t, a: g.expr(from, sc, depth-1)}
		}
	}
	// Function call, if one returns t.
	var cands []*fnDef
	for _, f := range g.fns {
		if f.ret == t {
			cands = append(cands, f)
		}
	}
	if len(cands) > 0 {
		f := cands[g.r.Intn(len(cands))]
		e := &expr{kind: eCall, t: t, fn: f}
		for _, p := range f.params {
			e.args = append(e.args, g.expr(p.t, sc, depth-1))
		}
		return e
	}
	return g.literal(t)
}

func (g *gen) function() *fnDef {
	f := &fnDef{name: g.fresh("h"), ret: valueTypes[g.r.Intn(len(valueTypes))]}
	sc := &scope{vars: map[typ][]string{}}
	for i := 0; i < 1+g.r.Intn(3); i++ {
		p := param{name: g.fresh("p"), t: valueTypes[g.r.Intn(len(valueTypes))]}
		f.params = append(f.params, p)
		sc.vars[p.t] = append(sc.vars[p.t], p.name)
	}
	if g.r.Intn(2) == 0 {
		f.body = append(f.body, &stmt{kind: sIf, e: g.expr(tBool, sc, 2),
			then: []*stmt{{kind: sReturn, e: g.expr(f.ret, sc, 3)}}})
	}
	f.body = append(f.body, &stmt{kind: sReturn, e: g.expr(f.ret, sc, 3)})
	return f
}

func (sc *scope) clone() *scope {
	c := &scope{vars: map[typ][]string{}}
	for t, vs := range sc.vars {
		c.vars[t] = append([]string(nil), vs...)
	}
	return c
}

func (g *gen) block(sc *scope, n, nest int, inBranch bool) []*stmt {
	var out []*stmt
	for i := 0; i < n; i++ {
		switch k := g.r.Intn(10); {
		case k < 3:
			t := valueTypes[g.r.Intn(len(valueTypes))]
			name := g.fresh("v")
			init := g.expr(t, sc, 3)
			if init.kind == eVar {
				// Known MIR builder issue: `var x = y` aliases y's value instead
				// of copying it, so a later `x = ...` also changes y.
				init = g.literal(t)
			}
			out = append(out, &stmt{kind: sDecl, name: name, t: t, e: init})
			sc.vars[t] = append(sc.vars[t], name)
		case k < 5:
			if inBranch && !g.branchAssign {
				break
			}
			t := valueTypes[g.r.Intn(len(valueTypes))]
			var cands []string
			for _, v := range sc.vars[t] {
				if strings.HasPrefix(v, "v") && !(g.inLoop && g.assigned[v]) {
					cands = append(cands, v)
				}
			}
			if len(cands) == 0 {
				break
			}
			name := cands[g.r.Intn(len(cands))]
			if g.inLoop {
				g.assigned[name] = true
			}
			out = append(out, &stmt{kind: sAssign, name: name, t: t, e: g.expr(t, sc, 3)})
		case k < 8:
			t := valueTypes[g.r.Intn(len(valueTypes))]
			out = append(out, &stmt{kind: sPrint, e: g.expr(t, sc, 3)})
		case k < 9:
			if nest <= 0 {
				break
			}
			s := &stmt{kind: sIf, e: g.expr(tBool, sc, 3)}
			s.then = g.block(sc.clone(), 1+g.r.Intn(3), nest-1, true)
			if g.r.Intn(2) == 0 {
				s.els = g.block(sc.clone(), 1+g.r.Intn(3), nest-1, true)
			}
			out = append(out, s)
		default:
			if nest <= 0 || inBranch {
				break
			}
			// Loops always run at least once (see gen.assigned).
			s := &stmt{kind: []stmtKind{sWhile, sFor}[g.r.Intn(2)], name: g.fresh("i"), iterations: 1 + g.r.Intn(4)}
			outer := !g.inLoop
			if outer {
				g.inLoop = true
				g.assigned = map[string]bool{}
			}
			inner := sc.clone()
			inner.vars[tInt] = append(inner.vars[tInt], s.name)
			s.body = g.block(inner, 1+g.r.Intn(4), nest-1, false)
			if outer {
				g.inLoop = false
			}
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		out = append(out, &stmt{kind: sPrint, e: g.expr(tInt, sc, 2)})
	}
	return out
}

func generate(seed int64) *program {
	g := &gen{r: rand.New(rand.NewSource(seed)), branchAssign: os.Getenv("OMNI_DIFF_BRANCH_ASSIGN") == "1"}
	p := &program{}
	for i := 0; i < g.r.Intn(4); i++ {
		f := g.function()
		g.fns = append(g.fns, f)
		p.fns = append(p.fns, f)
	}
	sc := &scope{vars: map[typ][]string{}}
	p.main = g.block(sc, 6+g.r.Intn(10), 2, false)
	p.main = append(p.main, &stmt{kind: sReturn, e: g.expr(tInt, sc, 2)})
	return p
}

// generateValid returns the first program for seed (or derived seeds) that
// does not depend on a known issue, with its expected outcome.
func generateValid(seed int64) (*program, outcome, int64) {
	for s := seed; ; s += 1_000_000 {
		p := generate(s)
		if want, ok := p.expected(); ok {
			return p, want, s
		}
	}
}

func envInt(name string, def int) int {
	if v := os.Getenv(name); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// TestRandomPrograms generates OMNI_DIFF_N programs from consecutive seeds,
// runs them on every backend and compares against the spec-computed outcome.
// Mismatching programs are written to OMNI_DIFF_FAILDIR.
func TestRandomPrograms(t *testing.T) {
	n := envInt("OMNI_DIFF_N", 50)
	first := int64(envInt("OMNI_DIFF_SEED", 1))
	if testing.Short() {
		n = min(n, 10)
	}
	dir := t.TempDir()
	for i := 0; i < n; i++ {
		seed := first + int64(i)
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			t.Parallel()
			p, want, used := generateValid(seed)
			header := fmt.Sprintf("// Generated by tests/differential (seed %d).\n", used)
			src := p.render(header)
			path := filepath.Join(dir, fmt.Sprintf("gen_%d.omni", used))
			if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
			outs, errs := runAll(t, path)
			if diff := diffOutcomes(outs, errs, &want); diff != "" {
				saved := saveFailure(t, used, src, want, diff)
				t.Errorf("seed %d: mismatch (program saved to %s):\n%s", used, saved, diff)
			}
		})
	}
}

func saveFailure(t *testing.T, seed int64, src string, want outcome, diff string) string {
	dir := failDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Logf("cannot create %s: %v", dir, err)
		return "(not saved)"
	}
	base := filepath.Join(dir, fmt.Sprintf("gen_%d", seed))
	_ = os.WriteFile(base+".omni", []byte(src), 0o644)
	_ = os.WriteFile(base+".stdout", []byte(want.Stdout), 0o644)
	_ = os.WriteFile(base+".diff", []byte(diff), 0o644)
	return base + ".omni"
}

// TestGeneratorDeterministic guards reproducibility of reported seeds.
func TestGeneratorDeterministic(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		a, _, _ := generateValid(seed)
		b, _, _ := generateValid(seed)
		if a.render("") != b.render("") {
			t.Fatalf("seed %d: generator is not deterministic", seed)
		}
	}
}
