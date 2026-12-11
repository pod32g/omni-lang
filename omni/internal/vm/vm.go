package vm

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	urlpkg "net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/omni-lang/omni/internal/logging"
	"github.com/omni-lang/omni/internal/mir"
)

// instructionHandler defines the signature for instruction execution functions
type instructionHandler func(map[string]*mir.Function, *frame, mir.Instruction) (Result, error)

// instructionHandlers maps instruction names to their execution functions
var instructionHandlers map[string]instructionHandler

var (
	fileHandleMu      sync.Mutex
	fileHandleCounter = 3
	fileHandleTable   = make(map[int]*os.File)

	testingSuitesMu     sync.Mutex
	testingSuiteCounter int
	testingSuites       = make(map[int]*testingSuite)

	cliArgsMu sync.RWMutex
	cliArgs   []string

	stdinReader = bufio.NewReader(os.Stdin)

	// Async/Promise support
	promiseMu      sync.RWMutex
	promiseCounter int
	promises       = make(map[int]*Promise)
	eventLoop      = make(chan func(), 100) // Event loop channel

	// Coverage tracking
	coverageMu      sync.RWMutex
	coverageEnabled bool
	coverageData    = make(map[string]*coverageEntry)
)

// coverageEntry tracks coverage for a function
type coverageEntry struct {
	FunctionName string `json:"function"`
	FilePath     string `json:"file"`
	LineNumber   int    `json:"line"`
	CallCount    int    `json:"count"`
}

// Promise represents an async operation that may complete in the future
type Promise struct {
	ID      int
	Value   Result
	Error   error
	Done    bool
	Waiters []chan Result // Channels waiting for this promise to resolve
	mu      sync.Mutex
}

type testingSuite struct {
	total  int
	failed int
}

func newTestingSuiteID() int {
	testingSuitesMu.Lock()
	defer testingSuitesMu.Unlock()
	testingSuiteCounter++
	id := testingSuiteCounter
	testingSuites[id] = &testingSuite{}
	return id
}

func ensureTestingSuiteLocked(id int) *testingSuite {
	suite, ok := testingSuites[id]
	if !ok {
		suite = &testingSuite{}
		testingSuites[id] = suite
	}
	return suite
}

func recordTestingResultLocked(suite *testingSuite, name string, passed bool, message string) {
	fmt.Printf("Running test: %s\n", name)
	if passed {
		fmt.Printf("✓ %s PASSED\n", name)
	} else {
		fmt.Printf("✗ %s FAILED\n", name)
		if message != "" {
			fmt.Printf("  %s\n", message)
		}
		suite.failed++
	}
	suite.total++
}

func suiteIDFromResult(res Result) (int, bool) {
	if res.Type == "std.testing.Suite" {
		if data, ok := res.Value.(map[string]interface{}); ok {
			switch v := data["id"].(type) {
			case int:
				return v, true
			case int64:
				return int(v), true
			case int32:
				return int(v), true
			case uint64:
				return int(v), true
			case uint32:
				return int(v), true
			case float64:
				return int(v), true
			}
		}
	}
	id, err := toInt(res)
	if err != nil {
		return 0, false
	}
	return id, true
}

func stringFromResult(res Result) string {
	if str, err := toString(res); err == nil {
		return str
	}
	return fmt.Sprint(res.Value)
}

func boolFromResult(res Result) bool {
	b, err := toBool(res)
	return err == nil && b
}

func SetCLIArgs(args []string) {
	cliArgsMu.Lock()
	defer cliArgsMu.Unlock()
	if len(args) == 0 {
		cliArgs = nil
		return
	}
	cliArgs = append([]string(nil), args...)
}

func cloneCLIArgs() []string {
	cliArgsMu.RLock()
	defer cliArgsMu.RUnlock()
	if len(cliArgs) == 0 {
		return nil
	}
	out := make([]string, len(cliArgs))
	copy(out, cliArgs)
	return out
}

func readLineFromStdin() (string, error) {
	line, err := stdinReader.ReadString('\n')
	if errors.Is(err, io.EOF) {
		if len(line) == 0 {
			return "", io.EOF
		}
	} else if err != nil {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// newPromise creates a new promise and returns its ID
func newPromise() int {
	promiseMu.Lock()
	defer promiseMu.Unlock()
	promiseCounter++
	id := promiseCounter
	promises[id] = &Promise{
		ID:      id,
		Waiters: make([]chan Result, 0),
	}
	return id
}

// resolvePromise resolves a promise with a value
func resolvePromise(id int, value Result) {
	promiseMu.Lock()
	promise, ok := promises[id]
	if !ok {
		promiseMu.Unlock()
		return
	}
	promiseMu.Unlock()

	promise.mu.Lock()
	promise.Value = value
	promise.Done = true
	waiters := promise.Waiters
	promise.Waiters = nil
	promise.mu.Unlock()

	// Notify all waiters
	for _, ch := range waiters {
		select {
		case ch <- value:
		default:
		}
	}
}

// rejectPromise rejects a promise with an error
func rejectPromise(id int, err error) {
	promiseMu.Lock()
	promise, ok := promises[id]
	if !ok {
		promiseMu.Unlock()
		return
	}
	promiseMu.Unlock()

	promise.mu.Lock()
	promise.Error = err
	promise.Done = true
	waiters := promise.Waiters
	promise.Waiters = nil
	promise.mu.Unlock()

	// Notify all waiters with error result
	errorResult := Result{Type: "error", Value: err.Error()}
	for _, ch := range waiters {
		select {
		case ch <- errorResult:
		default:
		}
	}
}

// awaitPromise waits for a promise to resolve
func awaitPromise(id int) (Result, error) {
	promiseMu.RLock()
	promise, ok := promises[id]
	promiseMu.RUnlock()

	if !ok {
		return Result{}, fmt.Errorf("promise %d not found", id)
	}

	promise.mu.Lock()
	if promise.Done {
		value := promise.Value
		err := promise.Error
		promise.mu.Unlock()
		if err != nil {
			return Result{}, err
		}
		return value, nil
	}

	// Create a channel to wait for resolution
	ch := make(chan Result, 1)
	promise.Waiters = append(promise.Waiters, ch)
	promise.mu.Unlock()

	// Wait for the promise to resolve
	result := <-ch
	if result.Type == "error" {
		return Result{}, fmt.Errorf("%v", result.Value)
	}
	return result, nil
}

// execAwait handles await instructions
func execAwait(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) == 0 {
		return Result{}, fmt.Errorf("await instruction requires operand")
	}

	operand := operandValue(fr, inst.Operands[0])

	// Check if operand is a Promise
	if operand.Type == "Promise" {
		// Extract promise ID from value
		if promiseID, ok := operand.Value.(int); ok {
			result, err := awaitPromise(promiseID)
			if err != nil {
				return Result{}, err
			}
			return result, nil
		}
		// If value is a map with promise data, extract ID
		if promiseMap, ok := operand.Value.(map[string]interface{}); ok {
			if idVal, ok := promiseMap["id"]; ok {
				if promiseID, ok := idVal.(int); ok {
					result, err := awaitPromise(promiseID)
					if err != nil {
						return Result{}, err
					}
					return result, nil
				}
			}
		}
		return Result{}, fmt.Errorf("await: invalid promise value")
	}

	// If not a Promise, return as-is (for now - this allows awaiting non-promises for compatibility)
	return operand, nil
}

func hasFlag(name string) bool {
	args := cloneCLIArgs()
	if len(args) == 0 {
		return false
	}
	bare := "--" + name
	withValue := bare + "="
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, withValue) || arg == bare {
			return true
		}
	}
	return false
}

func getFlagValue(name, defaultValue string) string {
	args := cloneCLIArgs()
	if len(args) == 0 {
		return defaultValue
	}
	bare := "--" + name
	withValue := bare + "="
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, withValue) {
			return arg[len(withValue):]
		}
		if arg == bare {
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
				return args[i+1]
			}
			return "true"
		}
	}
	return defaultValue
}

func positionalArgValue(index int, defaultValue string) string {
	if index < 0 {
		return defaultValue
	}
	args := cloneCLIArgs()
	if len(args) == 0 {
		return defaultValue
	}
	positionals := 0
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "--") {
			if !strings.Contains(arg, "=") && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
				i++
			}
			continue
		}
		if positionals == index {
			return arg
		}
		positionals++
	}
	return defaultValue
}

func buildTestingSuiteStruct(id int) map[string]interface{} {
	return map[string]interface{}{
		"id": id,
	}
}

func execTestingEqualFloat(fr *frame, operands []mir.Operand, precision int) (Result, bool) {
	if len(operands) < 4 {
		return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
	}
	if precision < 0 {
		precision = 6
	}
	suiteIDRes := operandValue(fr, operands[0])
	id, ok := suiteIDFromResult(suiteIDRes)
	if !ok {
		return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
	}
	name := stringFromResult(operandValue(fr, operands[1]))
	expectedRes := operandValue(fr, operands[2])
	actualRes := operandValue(fr, operands[3])
	expectedVal, expErr := toFloat(expectedRes)
	actualVal, actErr := toFloat(actualRes)

	passed := expErr == nil && actErr == nil
	if passed {
		tolerance := math.Pow10(-precision)
		if tolerance == 0 {
			tolerance = math.SmallestNonzeroFloat64
		}
		passed = math.Abs(expectedVal-actualVal) <= tolerance
	}

	format := fmt.Sprintf("%%.%df", precision)
	var message string
	if expErr != nil || actErr != nil {
		message = fmt.Sprintf("expected %v, got %v", expectedRes.Value, actualRes.Value)
	} else {
		message = fmt.Sprintf("expected "+format+", got "+format, expectedVal, actualVal)
	}

	testingSuitesMu.Lock()
	suite := ensureTestingSuiteLocked(id)
	recordTestingResultLocked(suite, name, passed, message)
	testingSuitesMu.Unlock()

	return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(id)}, true
}

type exitSignal struct {
	code int
}

// ExitError represents a VM-triggered process exit (e.g. std.os.exit).
type ExitError struct {
	Code int
}

func (e ExitError) Error() string {
	return fmt.Sprintf("vm exit with code %d", e.Code)
}

func init() {
	instructionHandlers = map[string]instructionHandler{
		"const":           execConst,
		"add":             execArithmetic,
		"sub":             execArithmetic,
		"mul":             execArithmetic,
		"div":             execArithmetic,
		"mod":             execArithmetic,
		"bitand":          execBitwise,
		"bitor":           execBitwise,
		"bitxor":          execBitwise,
		"lshift":          execBitwise,
		"rshift":          execBitwise,
		"strcat":          execStringConcat,
		"neg":             execUnary,
		"not":             execUnary,
		"bitnot":          execUnary,
		"cast":            execCast,
		"cmp.eq":          execComparison,
		"cmp.neq":         execComparison,
		"cmp.lt":          execComparison,
		"cmp.lte":         execComparison,
		"cmp.gt":          execComparison,
		"cmp.gte":         execComparison,
		"and":             execLogical,
		"or":              execLogical,
		"call":            execCall,
		"call.int":        execCall,
		"call.void":       execCall,
		"call.string":     execCall,
		"call.bool":       execCall,
		"struct.init":     execStructInit,
		"array.init":      execArrayInit,
		"index":           execIndex,
		"index.assign":    execIndexAssign,
		"assign":          execAssign,
		"map.init":        execMapInit,
		"member":          execMember,
		"member.assign":   execMemberAssign,
		"phi":             execPhi,
		"malloc":          execMalloc,
		"free":            execFree,
		"realloc":         execRealloc,
		"file.open":       execFileOpen,
		"file.close":      execFileClose,
		"file.read":       execFileRead,
		"file.write":      execFileWrite,
		"file.seek":       execFileSeek,
		"file.tell":       execFileTell,
		"file.exists":     execFileExists,
		"file.size":       execFileSize,
		"test.start":      execTestStart,
		"test.end":        execTestEnd,
		"assert":          execAssert,
		"assert.eq":       execAssertEq,
		"assert.true":     execAssertTrue,
		"assert.false":    execAssertFalse,
		"func.ref":        execFuncRef,
		"func.assign":     execFuncAssign,
		"func.call":       execFuncCall,
		"closure.create":  execClosureCreate,
		"closure.capture": execClosureCapture,
		"closure.bind":    execClosureBind,
		"await":           execAwait,
		"global.load":     execGlobal,
		"global.store":    execGlobal,
	}
}

const inferTypePlaceholder = "<infer>"

// Result captures the outcome of executing the entry function.
type Result struct {
	Type  string
	Value interface{}
}

// Execute interprets the MIR module starting from the named entry function.
func Execute(mod *mir.Module, entry string) (res Result, err error) {
	defer func() {
		if r := recover(); r != nil {
			switch v := r.(type) {
			case exitSignal:
				res = Result{Type: "void"}
				err = ExitError{Code: v.code}
			case error:
				err = v
			default:
				panic(r)
			}
		}
	}()

	if mod == nil {
		return Result{}, fmt.Errorf("vm: nil module")
	}
	funcs := map[string]*mir.Function{}
	for _, fn := range mod.Functions {
		funcs[fn.Name] = fn
	}
	fn, ok := funcs[entry]
	if !ok {
		return Result{}, fmt.Errorf("vm: entry function %q not found", entry)
	}
	globals, err := newGlobalStore(mod.Globals)
	if err != nil {
		return Result{}, err
	}
	m := newMachine(funcs, mod.Functions, globals)
	value, execErr := m.execFunction(fn, nil, nil)
	var uncaught ExceptionError
	if errors.As(execErr, &uncaught) {
		return Result{}, PanicError{Msg: "uncaught exception: " + uncaught.Msg}
	}
	if execErr != nil {
		return Result{}, execErr
	}
	return value, nil
}

// frame holds the values of one function activation, indexed by ValueID.
// Reads of IDs that were never written yield the zero Result (as with the
// map-based frames this replaces).
type frame struct {
	values  []Result
	globals *globalStore
	m       *machine
	st      *valueStack // the executing goroutine's stack
}

// valueStack provides frame storage for one goroutine. Frames are released
// in LIFO order, so value slots and frame structs are reused instead of
// being allocated per call. Memory is organised in chunks that never move,
// so a frame's slice stays valid while deeper frames grow the stack.
type valueStack struct {
	chunks [][]Result
	chunk  int // index of the current chunk
	top    int // first free slot in the current chunk
	frames []*frame
	depth  int
}

type stackMark struct{ chunk, top int }

func (s *valueStack) mark() stackMark { return stackMark{s.chunk, s.top} }

func (s *valueStack) restore(m stackMark) { s.chunk, s.top = m.chunk, m.top }

// alloc returns n zeroed slots.
func (s *valueStack) alloc(n int) []Result {
	if len(s.chunks) == 0 {
		s.chunks = append(s.chunks, make([]Result, 4096))
	}
	if s.top+n > len(s.chunks[s.chunk]) {
		s.chunk++
		if s.chunk == len(s.chunks) {
			size := 2 * len(s.chunks[s.chunk-1])
			if size < n {
				size = n
			}
			s.chunks = append(s.chunks, make([]Result, size))
		} else if len(s.chunks[s.chunk]) < n {
			s.chunks[s.chunk] = make([]Result, n)
		}
		s.top = 0
	}
	v := s.chunks[s.chunk][s.top : s.top+n : s.top+n]
	s.top += n
	clear(v)
	return v
}

// pushFrame returns a frame struct for a new activation.
func (s *valueStack) pushFrame() *frame {
	if s.depth == len(s.frames) {
		s.frames = append(s.frames, &frame{})
	}
	fr := s.frames[s.depth]
	s.depth++
	return fr
}

func (s *valueStack) popFrame() {
	s.depth--
	*s.frames[s.depth] = frame{}
}

func (fr *frame) get(id mir.ValueID) Result {
	if id >= 0 && int(id) < len(fr.values) {
		return fr.values[id]
	}
	return Result{}
}

func (fr *frame) set(id mir.ValueID, v Result) {
	if id >= 0 && int(id) < len(fr.values) {
		fr.values[id] = v
	}
}

// globalStore holds module-level variables (mir.Module.Globals). It is shared
// by all frames of one Execute call, including async goroutines.
type globalStore struct {
	mu   sync.Mutex
	vals map[string]Result
}

func newGlobalStore(globals []mir.Global) (*globalStore, error) {
	st := &globalStore{vals: make(map[string]Result, len(globals))}
	for _, g := range globals {
		var v Result
		if g.Init == "" {
			v = zeroValue(g.Type)
		} else {
			var err error
			if v, err = literalResult(mir.Operand{Kind: mir.OperandLiteral, Literal: g.Init, Type: g.Type}); err != nil {
				return nil, fmt.Errorf("vm: global %s: %w", g.Name, err)
			}
		}
		st.vals[g.Name] = v
	}
	return st, nil
}

func zeroValue(typ string) Result {
	switch typ {
	case "int", "long", "byte":
		return Result{Type: typ, Value: 0}
	case "float", "double":
		return Result{Type: typ, Value: 0.0}
	case "bool":
		return Result{Type: typ, Value: false}
	case "string":
		return Result{Type: typ, Value: ""}
	}
	return Result{Type: typ}
}

// execGlobal handles global.load and global.store.
func execGlobal(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if fr.globals == nil || len(inst.Operands) == 0 {
		return Result{}, fmt.Errorf("%s: no globals", inst.Op)
	}
	name := inst.Operands[0].Literal
	fr.globals.mu.Lock()
	defer fr.globals.mu.Unlock()
	cur, ok := fr.globals.vals[name]
	if !ok {
		return Result{}, fmt.Errorf("%s: unknown global %q", inst.Op, name)
	}
	if inst.Op == "global.load" {
		return cur, nil
	}
	v := operandValue(fr, inst.Operands[1])
	v.Type = cur.Type
	fr.globals.vals[name] = v
	return Result{Type: "void"}, nil
}

// execFunction runs fn on the goroutine owning st (nil: a fresh stack).
func (m *machine) execFunction(fn *mir.Function, args []Result, st *valueStack) (Result, error) {
	if fn.Extern {
		return Result{}, fmt.Errorf("vm: cannot call extern function %s: extern (C ABI) functions are only available with the C backend", fn.Name)
	}
	if st == nil {
		st = &valueStack{}
	}
	if len(args) != 0 && len(args) != len(fn.Params) {
		return Result{}, fmt.Errorf("vm: function %s expects %d arguments, got %d", fn.Name, len(fn.Params), len(args))
	}
	d := m.decode(fn)
	mark := st.mark()
	fr := st.pushFrame()
	*fr = frame{values: st.alloc(d.nslots), globals: m.globals, m: m, st: st}
	for i, param := range fn.Params {
		var val Result
		if args != nil {
			val = copyResult(args[i]) // structs are passed by value
		} else {
			val = Result{Type: param.Type, Value: nil}
		}
		if val.Type == "" {
			val.Type = param.Type
		}
		fr.set(param.ID, val)
	}
	res, err := m.run(fn, d, fr)
	st.popFrame()
	st.restore(mark)
	return res, err
}

// callDirect is the fast path of execCall for a decoded call to a user
// function: the arguments are evaluated straight into the callee's frame.
// It has the semantics of execCall followed by execFunction.
func (m *machine) callDirect(caller *frame, di *decodedInst) (Result, error) {
	fn := di.callee
	if fn.Extern {
		return Result{}, fmt.Errorf("vm: cannot call extern function %s: extern (C ABI) functions are only available with the C backend", fn.Name)
	}
	if len(di.args) != 0 && len(di.args) != len(fn.Params) {
		return Result{}, fmt.Errorf("vm: function %s expects %d arguments, got %d", fn.Name, len(fn.Params), len(di.args))
	}
	st := caller.st
	d := di.calleeDecoded
	if d == nil {
		d = m.decode(fn)
	}
	mark := st.mark()
	fr := st.pushFrame()
	*fr = frame{values: st.alloc(d.nslots), globals: m.globals, m: m, st: st}
	for i, param := range fn.Params {
		var val Result
		if len(di.args) != 0 {
			val = copyResult(di.args[i].get(caller)) // structs are passed by value
		} else {
			val = Result{Type: param.Type, Value: nil}
		}
		if val.Type == "" {
			val.Type = param.Type
		}
		fr.set(param.ID, val)
	}
	res, err := m.run(fn, d, fr)
	st.popFrame()
	st.restore(mark)
	return res, err
}

// run executes a decoded function in an initialised frame.
func (m *machine) run(fn *mir.Function, d *decodedFunc, fr *frame) (Result, error) {
	if len(d.blocks) == 0 {
		return Result{Type: "void"}, nil
	}
	funcs := m.funcs
	current := &d.blocks[0]
	// handlers is this activation's stack of active try.push handlers
	// (block indices); exc is the exception being delivered to a handler.
	var handlers []int
	var exc string
	// raise delivers an exception to the innermost handler of this
	// activation, or reports that it propagates to the caller.
	raise := func(msg string) bool {
		if len(handlers) == 0 {
			return false
		}
		h := handlers[len(handlers)-1]
		handlers = handlers[:len(handlers)-1]
		exc = msg
		current = &d.blocks[h]
		return true
	}
blocks:
	for {
		for i := range current.insts {
			di := &current.insts[i]
			inst := di.inst
			var res Result
			var err error
			switch di.kind {
			case kindConst:
				res = di.a.lit
			case kindArith:
				l, r := di.a.get(fr), di.b.get(fr)
				if res, err = intArithmetic(di, l, r); err == errNotFast {
					res, err = arithmetic(inst, l, r)
				}
			case kindCompare:
				l, r := di.a.get(fr), di.b.get(fr)
				if lv, ok := l.Value.(int); ok && intCompareType(l.Type) && intCompareType(r.Type) {
					if rv, ok := r.Value.(int); ok {
						res = Result{Type: "bool", Value: intCompare(di.arithOp, lv, rv)}
						break
					}
				}
				res, err = comparison(inst, l, r)
			case kindAssign:
				// execAssign: write the target, then the result below.
				res = copyResult(di.b.get(fr))
				fr.set(di.a.slot, res)
			case kindCall:
				res, err = m.callDirect(fr, di)
			case kindGeneric:
				res, err = di.handler(funcs, fr, *inst)
			case kindTryPush:
				handlers = append(handlers, di.target)
				continue
			case kindTryPop:
				if len(handlers) > 0 {
					handlers = handlers[:len(handlers)-1]
				}
				continue
			case kindCatchValue:
				res = Result{Type: "string", Value: exc}
			default:
				err = fmt.Errorf("unsupported instruction %q", inst.Op)
			}
			if err != nil {
				// An exception thrown by a callee is caught here or
				// propagates unchanged; anything else is a runtime error.
				var e ExceptionError
				if errors.As(err, &e) {
					if raise(e.Msg) {
						continue blocks
					}
					return Result{}, e
				}
				return Result{}, fmt.Errorf("vm: %s: %w", fn.Name, err)
			}
			if di.dst >= 0 && int(di.dst) < len(fr.values) {
				fr.values[di.dst] = res
			}
		}

		term := &current.term
		switch current.termKind {
		case termRet:
			if len(term.Operands) == 0 {
				return Result{Type: "void"}, nil
			}
			op := term.Operands[0]
			if op.Kind != mir.OperandValue {
				return literalResult(op)
			}
			return fr.get(op.Value), nil
		case termBr:
			if current.targetErr[0] != nil {
				return Result{}, fmt.Errorf("vm: %s: %w", fn.Name, current.targetErr[0])
			}
			current = &d.blocks[current.targets[0]]
		case termCbr:
			if len(term.Operands) < 3 {
				return Result{}, fmt.Errorf("vm: %s: conditional branch requires condition and two targets", fn.Name)
			}
			b, err := toBool(current.cond.get(fr))
			if err != nil {
				return Result{}, fmt.Errorf("vm: %s: %w", fn.Name, err)
			}
			k := 1
			if b {
				k = 0
			}
			if current.targetErr[k] != nil {
				return Result{}, fmt.Errorf("vm: %s: %w", fn.Name, current.targetErr[k])
			}
			current = &d.blocks[current.targets[k]]
		case termThrow:
			msg, err := toString(current.cond.get(fr))
			if err != nil {
				return Result{}, fmt.Errorf("vm: %s: throw: %w", fn.Name, err)
			}
			if !raise(msg) {
				return Result{}, ExceptionError{Msg: msg}
			}
		default:
			return Result{}, fmt.Errorf("unsupported terminator %q", term.Op)
		}
	}
}

// ExceptionError is an OmniLang exception (throw) propagating out of a
// function. Execute turns one that reaches the entry function into the
// uncaught-exception panic (docs/spec/semantics.md, section 7).
type ExceptionError struct {
	Msg string
}

func (e ExceptionError) Error() string { return "uncaught exception: " + e.Msg }

// machine is one execution of a module: the function table, the globals and
// the pre-decoded functions (decoded on first call; the cache is shared by
// async goroutines, hence the lock).
type machine struct {
	funcs   map[string]*mir.Function
	globals *globalStore
	decoded map[*mir.Function]*decodedFunc // read-only after newMachine
	mu      sync.Mutex
	extra   map[*mir.Function]*decodedFunc // functions outside the module
}

func newMachine(funcs map[string]*mir.Function, all []*mir.Function, globals *globalStore) *machine {
	m := &machine{funcs: funcs, globals: globals, decoded: make(map[*mir.Function]*decodedFunc, len(all))}
	// Decode every function up front, in two phases so that decoded calls
	// can point at their callee's decodedFunc; afterwards the cache is only
	// read (async goroutines included).
	for _, fn := range all {
		if fn != nil {
			m.decoded[fn] = &decodedFunc{}
		}
	}
	for fn, d := range m.decoded {
		*d = *decodeFunction(m, fn)
	}
	return m
}

// decodedFunc is a function prepared for execution: frame size, blocks by
// index with resolved branch targets, instruction handlers resolved once,
// and the results of const instructions precomputed.
type decodedFunc struct {
	nslots int
	blocks []decodedBlock
}

type decodedBlock struct {
	insts     []decodedInst
	term      mir.Terminator
	cond      operandRef // cbr condition
	termKind  uint8
	targets   [2]int
	targetErr [2]error
}

// Instruction kinds with a dedicated path in machine.run. Every other
// instruction goes through its handler (kindGeneric). The dedicated paths
// share the handlers' semantics: they only replace operand fetching and
// dispatch (see decodeInst).
const (
	kindUnsupported = iota
	kindGeneric
	kindConst
	kindArith
	kindCompare
	kindAssign
	kindCall
	kindTryPush
	kindTryPop
	kindCatchValue
)

type decodedInst struct {
	inst    *mir.Instruction
	kind    uint8
	handler instructionHandler
	a, b    operandRef
	callee  *mir.Function // kindCall
	target  int           // kindTryPush: handler block index
	// calleeDecoded is the callee's decoded form when it was known at decode
	// time (it may still be being filled in; read it only when executing).
	calleeDecoded *decodedFunc
	resType       string // kindArith: inst.Type when it fixes the result type
	arithOp       uint8  // kindArith / kindCompare: the operation
	dst           mir.ValueID
	args          []operandRef // kindCall
}

const (
	opAdd = iota + 1
	opSub
	opMul
	opDiv
	opMod
	opEq
	opNeq
	opLt
	opLte
	opGt
	opGte
)

const (
	termOther = iota // unsupported terminator, reported when reached
	termRet
	termBr
	termCbr
	termThrow
)

var errNotFast = errors.New("vm: not on the fast path")

// intArithmetic is arithmetic's integer path for the common case: both
// operands hold Go ints, neither is a float type (which would select the
// float path), and the instruction type fixes the result type. Otherwise it
// returns errNotFast and the caller uses arithmetic.
func intArithmetic(di *decodedInst, l, r Result) (Result, error) {
	li, ok := l.Value.(int)
	if !ok || di.resType == "" || isFloatTypeName(l.Type) || isFloatTypeName(r.Type) {
		return Result{}, errNotFast
	}
	ri, ok := r.Value.(int)
	if !ok {
		return Result{}, errNotFast
	}
	var res int
	switch di.arithOp {
	case opAdd:
		res = li + ri
	case opSub:
		res = li - ri
	case opMul:
		res = li * ri
	case opDiv:
		if ri == 0 {
			return Result{}, errIntDivZero
		}
		res = li / ri
	case opMod:
		if ri == 0 {
			return Result{}, errIntDivZero
		}
		res = li % ri
	default:
		return Result{}, errNotFast
	}
	return Result{Type: di.resType, Value: boxInt(WrapInt(di.resType, res))}, nil
}

func isFloatTypeName(t string) bool { return t == "float" || t == "double" }

// intCompareType reports whether a comparison operand of type t takes
// comparison's integer path (string, float and bool operands take others).
func intCompareType(t string) bool {
	return t == "int" || (t != "string" && t != "float" && t != "double" && t != "bool")
}

func intCompare(op uint8, a, b int) bool {
	switch op {
	case opEq:
		return a == b
	case opNeq:
		return a != b
	case opLt:
		return a < b
	case opLte:
		return a <= b
	case opGt:
		return a > b
	case opGte:
		return a >= b
	}
	return false
}

// boxedInts caches interface values for small integers so that the common
// results of integer arithmetic do not allocate (Go itself only avoids the
// allocation for values below 256).
var boxedInts = func() []interface{} {
	b := make([]interface{}, boxedMax-boxedMin)
	for i := range b {
		b[i] = boxedMin + i
	}
	return b
}()

const (
	boxedMin = -1024
	boxedMax = 1 << 14
)

func boxInt(v int) interface{} {
	if v >= boxedMin && v < boxedMax {
		return boxedInts[v-boxedMin]
	}
	return v
}

// operandRef is a pre-resolved operand: a frame slot, or a literal whose
// value is computed once with operandValue's rules.
type operandRef struct {
	slot  mir.ValueID
	isLit bool
	lit   Result
}

func (r *operandRef) get(fr *frame) Result {
	if r.isLit {
		return r.lit
	}
	return fr.get(r.slot)
}

func refOf(op mir.Operand) operandRef {
	if op.Kind == mir.OperandValue {
		return operandRef{slot: op.Value}
	}
	// operandValue on a non-value operand (it has no frame dependency).
	return operandRef{isLit: true, lit: operandValue(nil, op)}
}

// decode returns the decoded form of fn. Module functions are decoded by
// newMachine; anything else (e.g. functions built by tests) is decoded on
// demand under the lock.
func (m *machine) decode(fn *mir.Function) *decodedFunc {
	if d, ok := m.lookupDecoded(fn); ok {
		return d
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.extra[fn]; ok {
		return d
	}
	if m.extra == nil {
		m.extra = make(map[*mir.Function]*decodedFunc)
	}
	d := decodeFunction(m, fn)
	m.extra[fn] = d
	return d
}

func (m *machine) lookupDecoded(fn *mir.Function) (*decodedFunc, bool) {
	d, ok := m.decoded[fn]
	return d, ok
}

// decodeInst chooses the execution path of one instruction. The dedicated
// paths are taken only when they are equivalent to the generic handler:
//   - const: execConst is literalResult(operand 0), computed here once;
//   - add/sub/mul/div/mod and cmp.*: the handlers evaluate both operands with
//     operandValue and call arithmetic/comparison, as the fast path does;
//   - assign: same writes as execAssign;
//   - call of a user function: execIntrinsic only handles "len" and std.*
//     names, so for any other callee execCall looks the function up in the
//     (immutable) function table, evaluates the arguments and calls
//     execFunction - exactly what callDirect does, minus the lookups.
func decodeInst(m *machine, inst *mir.Instruction, blockIndex map[string]int) decodedInst {
	funcs := m.funcs
	di := decodedInst{inst: inst, handler: instructionHandlers[inst.Op], dst: inst.ID}
	switch inst.Op {
	case "try.push":
		if len(inst.Operands) == 1 {
			if idx, ok := blockIndex[inst.Operands[0].Literal]; ok {
				di.kind, di.target = kindTryPush, idx
				return di
			}
		}
	case "try.pop":
		di.kind = kindTryPop
		return di
	case "catch.value":
		di.kind = kindCatchValue
		return di
	}
	if di.handler == nil {
		di.kind = kindUnsupported
		return di
	}
	di.kind = kindGeneric
	ops := inst.Operands
	switch inst.Op {
	case "const":
		if len(ops) > 0 {
			if res, err := literalResult(ops[0]); err == nil {
				di.kind, di.a = kindConst, operandRef{isLit: true, lit: res}
			}
		}
	case "add", "sub", "mul", "div", "mod":
		if len(ops) >= 2 {
			di.kind, di.a, di.b = kindArith, refOf(ops[0]), refOf(ops[1])
			di.arithOp = map[string]uint8{"add": opAdd, "sub": opSub, "mul": opMul, "div": opDiv, "mod": opMod}[inst.Op]
			if inst.Type != "" && inst.Type != inferTypePlaceholder {
				di.resType = inst.Type // chooseType's first choice
			}
		}
	case "cmp.eq", "cmp.neq", "cmp.lt", "cmp.lte", "cmp.gt", "cmp.gte":
		if len(ops) >= 2 {
			di.kind, di.a, di.b = kindCompare, refOf(ops[0]), refOf(ops[1])
			di.arithOp = map[string]uint8{"cmp.eq": opEq, "cmp.neq": opNeq, "cmp.lt": opLt, "cmp.lte": opLte, "cmp.gt": opGt, "cmp.gte": opGte}[inst.Op]
		}
	case "assign":
		if len(ops) == 2 && ops[0].Kind == mir.OperandValue {
			di.kind, di.a, di.b = kindAssign, refOf(ops[0]), refOf(ops[1])
		}
	case "call":
		if len(ops) == 0 || ops[0].Kind != mir.OperandLiteral {
			break
		}
		callee := ops[0].Literal
		fn, ok := funcs[callee]
		if !ok || callee == "len" || strings.HasPrefix(callee, "std.") || strings.HasPrefix(fn.ReturnType, "Promise<") {
			break
		}
		di.kind, di.callee = kindCall, fn
		di.calleeDecoded, _ = m.lookupDecoded(fn)
		for _, op := range ops[1:] {
			di.args = append(di.args, refOf(op))
		}
	}
	return di
}

func decodeFunction(m *machine, fn *mir.Function) *decodedFunc {
	d := &decodedFunc{blocks: make([]decodedBlock, len(fn.Blocks))}
	maxID := mir.ValueID(-1)
	note := func(id mir.ValueID) {
		if id > maxID {
			maxID = id
		}
	}
	noteOps := func(ops []mir.Operand) {
		for _, op := range ops {
			if op.Kind == mir.OperandValue {
				note(op.Value)
			}
		}
	}
	for _, p := range fn.Params {
		note(p.ID)
	}
	index := make(map[string]int, len(fn.Blocks))
	for i, b := range fn.Blocks {
		index[b.Name] = i
	}
	for i, b := range fn.Blocks {
		db := &d.blocks[i]
		db.insts = make([]decodedInst, len(b.Instructions))
		for k := range b.Instructions {
			inst := &b.Instructions[k]
			note(inst.ID)
			noteOps(inst.Operands)
			db.insts[k] = decodeInst(m, inst, index)
		}
		db.term = b.Terminator
		switch b.Terminator.Op {
		case "ret":
			db.termKind = termRet
		case "br", "jmp":
			db.termKind = termBr
		case "cbr":
			db.termKind = termCbr
		case "throw":
			db.termKind = termThrow
		}
		noteOps(b.Terminator.Operands)
		if b.Terminator.Op == "cbr" && len(b.Terminator.Operands) >= 3 || b.Terminator.Op == "throw" && len(b.Terminator.Operands) == 1 {
			db.cond = refOf(b.Terminator.Operands[0]) // cbr condition / thrown value
		}
		var targetOps []mir.Operand
		switch b.Terminator.Op {
		case "br", "jmp":
			if len(b.Terminator.Operands) > 0 {
				targetOps = b.Terminator.Operands[:1]
			} else {
				db.targetErr[0] = fmt.Errorf("branch target must be literal block name")
			}
		case "cbr":
			if len(b.Terminator.Operands) >= 3 {
				targetOps = b.Terminator.Operands[1:3]
			}
		}
		for k, op := range targetOps {
			switch {
			case op.Kind != mir.OperandLiteral:
				db.targetErr[k] = fmt.Errorf("branch target must be literal block name")
			default:
				if idx, ok := index[op.Literal]; ok {
					db.targets[k] = idx
				} else {
					db.targetErr[k] = fmt.Errorf("branch target %q not found", op.Literal)
				}
			}
		}
	}
	d.nslots = int(maxID) + 1
	return d
}

func execInstruction(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	handler, exists := instructionHandlers[inst.Op]
	if !exists {
		return Result{}, fmt.Errorf("unsupported instruction %q", inst.Op)
	}
	return handler(funcs, fr, inst)
}

// execConst handles const instructions
func execConst(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	return literalResult(inst.Operands[0])
}

// execStructInit handles struct initialization
func execStructInit(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	// Create a struct value from the operands
	// Operands format: [field1Value, field2Value, ...] or [field1Name, field1Value, field2Name, field2Value, ...]
	structValue := make(map[string]interface{})

	// Handle different operand formats
	if len(inst.Operands) == 0 {
		// Empty struct
		return Result{Type: inst.Type, Value: structValue}, nil
	}

	// Check if first operand is a field name (literal) or field value
	if len(inst.Operands) >= 2 && inst.Operands[0].Kind == mir.OperandLiteral {
		// Named field format: [structType, field1Name, field1Value, field2Name, field2Value, ...]
		// or [field1Name, field1Value, field2Name, field2Value, ...]

		// Check if first operand is struct type (skip it) or if it's a field name
		startIndex := 0
		// If we have an odd number of operands, the first one might be a struct type
		// If we have an even number of operands, they should be field-value pairs
		if len(inst.Operands)%2 == 1 {
			// Odd number of operands - first is likely struct type
			startIndex = 1
		}

		// Check if remaining operands form field-value pairs
		remainingOperands := len(inst.Operands) - startIndex
		if remainingOperands%2 != 0 {
			return Result{}, fmt.Errorf("struct.init: named field format requires even number of operands")
		}

		for i := startIndex; i < len(inst.Operands); i += 2 {
			if i+1 >= len(inst.Operands) {
				return Result{}, fmt.Errorf("struct.init: incomplete field pair")
			}

			fieldNameOp := inst.Operands[i]
			fieldValueOp := inst.Operands[i+1]

			if fieldNameOp.Kind != mir.OperandLiteral {
				return Result{}, fmt.Errorf("struct.init: field name must be literal")
			}

			fieldValue := operandValue(fr, fieldValueOp)
			structValue[fieldNameOp.Literal] = copyValue(fieldValue.Value)
		}
	} else {
		// Positional field format: [field1Value, field2Value, ...]
		// Use generic field names
		for i, op := range inst.Operands {
			fieldValue := operandValue(fr, op)
			fieldName := fmt.Sprintf("field_%d", i)
			structValue[fieldName] = fieldValue.Value
		}
	}

	return Result{Type: inst.Type, Value: structValue}, nil
}

// execMember handles struct field access
func execMember(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 2 {
		return Result{}, fmt.Errorf("member: expected 2 operands, got %d", len(inst.Operands))
	}

	target := operandValue(fr, inst.Operands[0])
	fieldNameOp := inst.Operands[1]

	if fieldNameOp.Kind != mir.OperandLiteral {
		return Result{}, fmt.Errorf("member: field name must be literal")
	}

	fieldName := fieldNameOp.Literal

	// Handle struct field access
	if structValue, ok := target.Value.(map[string]interface{}); ok {
		if fieldValue, exists := structValue[fieldName]; exists {
			// Determine the field type based on the value
			// Struct maps store values only. The result type comes from the
			// value, refined by the declared field type the MIR carries
			// (long/byte/char fields, struct and array fields).
			declared := inst.Type
			if declared == inferTypePlaceholder {
				declared = ""
			}
			var fieldType string
			switch fieldValue.(type) {
			case int:
				fieldType = "int"
				switch declared {
				case "long", "byte", "char":
					fieldType = declared
				}
			case string:
				fieldType = "string"
			case float64:
				fieldType = "float"
				if declared == "double" {
					fieldType = declared
				}
			case bool:
				fieldType = "bool"
			case map[string]interface{}:
				// A nested struct: a copy (structs are values).
				fieldType = declared
				if fieldType == "" {
					fieldType = "int"
				}
				return Result{Type: fieldType, Value: copyValue(fieldValue)}, nil
			default:
				fieldType = declared // arrays, maps, ...
				if fieldType == "" {
					fieldType = "int" // Default fallback
				}
			}
			return Result{Type: fieldType, Value: fieldValue}, nil
		}
		return Result{}, fmt.Errorf("member: field %q not found in struct", fieldName)
	}

	return Result{}, fmt.Errorf("member: target is not a struct")
}

// execPhi handles PHI nodes - values that can come from different control flow paths
func execPhi(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	// PHI nodes have operands in pairs: (value, block_name)
	// For now, we'll use a simple approach: return the first value
	// In a more sophisticated implementation, we'd track which block we came from

	if len(inst.Operands) < 2 {
		return Result{}, fmt.Errorf("phi: expected at least 2 operands, got %d", len(inst.Operands))
	}

	if len(inst.Operands)%2 != 0 {
		return Result{}, fmt.Errorf("phi: expected even number of operands (value, block pairs), got %d", len(inst.Operands))
	}

	// For now, we'll return the first value
	// In a real implementation, we'd need to track the incoming control flow
	// and select the appropriate value based on which block we came from
	firstValue := operandValue(fr, inst.Operands[0])
	return firstValue, nil
}

// execArrayInit handles array initialization
func execArrayInit(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	// Extract element type from array type (e.g., "[]<int>" -> "int", "[]int" -> "int")
	elementType := inst.Type
	if strings.HasPrefix(elementType, "[]<") && strings.HasSuffix(elementType, ">") {
		elementType = elementType[3 : len(elementType)-1]
	} else if strings.HasPrefix(elementType, "array<") && strings.HasSuffix(elementType, ">") {
		elementType = elementType[6 : len(elementType)-1]
	} else if strings.HasPrefix(elementType, "[]") {
		elementType = elementType[2:]
	}

	// Handle nested array types like "[]<[]<int>>"
	if strings.HasPrefix(elementType, "[]<") && strings.HasSuffix(elementType, ">") {
		// This is a nested array type, handle it as a generic array
		elements := make([]interface{}, len(inst.Operands))
		for i, op := range inst.Operands {
			val := operandValue(fr, op)
			elements[i] = val.Value
		}
		return Result{Type: inst.Type, Value: elements}, nil
	}

	// Create array from operands
	var arrayValue interface{}
	switch elementType {
	case "int":
		elements := make([]int, len(inst.Operands))
		for i, op := range inst.Operands {
			val := operandValue(fr, op)
			if val.Type != "int" {
				return Result{}, fmt.Errorf("array.init: expected int element, got %s", val.Type)
			}
			elements[i] = val.Value.(int)
		}
		arrayValue = elements
	case "string":
		elements := make([]string, len(inst.Operands))
		for i, op := range inst.Operands {
			val := operandValue(fr, op)
			if val.Type != "string" {
				return Result{}, fmt.Errorf("array.init: expected string element, got %s", val.Type)
			}
			elements[i] = val.Value.(string)
		}
		arrayValue = elements
	case "float", "double":
		elements := make([]float64, len(inst.Operands))
		for i, op := range inst.Operands {
			val := operandValue(fr, op)
			if val.Type != "float" && val.Type != "double" {
				return Result{}, fmt.Errorf("array.init: expected float element, got %s", val.Type)
			}
			elements[i] = val.Value.(float64)
		}
		arrayValue = elements
	case "bool":
		elements := make([]bool, len(inst.Operands))
		for i, op := range inst.Operands {
			val := operandValue(fr, op)
			if val.Type != "bool" {
				return Result{}, fmt.Errorf("array.init: expected bool element, got %s", val.Type)
			}
			elements[i] = val.Value.(bool)
		}
		arrayValue = elements
	default:
		// For unknown types, create a generic interface{} array
		elements := make([]interface{}, len(inst.Operands))
		for i, op := range inst.Operands {
			val := operandValue(fr, op)
			elements[i] = copyValue(val.Value)
		}
		arrayValue = elements
	}

	return Result{Type: inst.Type, Value: arrayValue}, nil
}

// execAssign handles variable assignment
func execAssign(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 2 {
		return Result{}, fmt.Errorf("assign: expected 2 operands, got %d", len(inst.Operands))
	}

	// Get the target variable ID (operand 0) and the source value (operand 1)
	targetOp := inst.Operands[0]
	if targetOp.Kind != mir.OperandValue {
		return Result{}, fmt.Errorf("assign: target must be a value, got %v", targetOp.Kind)
	}

	value := copyResult(operandValue(fr, inst.Operands[1]))

	// Update the target variable
	fr.set(targetOp.Value, value)

	// Also store in inst.ID for the result
	if inst.ID != mir.InvalidValue {
		fr.set(inst.ID, value)
	}

	return value, nil
}

// execIndex handles array/map indexing
func execIndex(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 2 {
		return Result{}, fmt.Errorf("index: expected 2 operands, got %d", len(inst.Operands))
	}

	target := operandValue(fr, inst.Operands[0])
	index := operandValue(fr, inst.Operands[1])

	// Handle map indexing first (no need to convert index to int)
	if strings.HasPrefix(target.Type, "map<") {
		mapValue, ok := target.Value.(map[interface{}]interface{})
		if !ok {
			return Result{}, fmt.Errorf("index: target is not a map")
		}

		// Get the value type from the map type
		_, valueType, err := parseMapTypes(target.Type)
		if err != nil {
			return Result{}, fmt.Errorf("index: invalid map type %s: %v", target.Type, err)
		}

		// Look up the key in the map
		keyValue := index.Value
		if foundValue, exists := mapValue[keyValue]; exists {
			// Ensure the found value has the correct type
			return Result{Type: valueType, Value: foundValue}, nil
		}

		// Key not found - return zero value for the value type
		switch valueType {
		case "int":
			return Result{Type: "int", Value: 0}, nil
		case "string":
			return Result{Type: "string", Value: ""}, nil
		case "float", "double":
			return Result{Type: "float", Value: 0.0}, nil
		case "bool":
			return Result{Type: "bool", Value: false}, nil
		default:
			// For unknown types, return nil
			return Result{Type: valueType, Value: nil}, nil
		}
	}

	// For arrays, convert index to int
	indexVal, err := toInt(index)
	if err != nil {
		return Result{}, fmt.Errorf("index: index must be int, got %s", index.Type)
	}

	// Handle array indexing
	if strings.HasPrefix(target.Type, "[]<") || strings.HasPrefix(target.Type, "array<") || strings.HasPrefix(target.Type, "[]") {
		switch arr := target.Value.(type) {
		case []int:
			if indexVal < 0 || indexVal >= len(arr) {
				return Result{}, indexPanic(indexVal, len(arr))
			}
			return Result{Type: "int", Value: arr[indexVal]}, nil
		case []string:
			if indexVal < 0 || indexVal >= len(arr) {
				return Result{}, indexPanic(indexVal, len(arr))
			}
			return Result{Type: "string", Value: arr[indexVal]}, nil
		case []float64:
			if indexVal < 0 || indexVal >= len(arr) {
				return Result{}, indexPanic(indexVal, len(arr))
			}
			return Result{Type: "float", Value: arr[indexVal]}, nil
		case []bool:
			if indexVal < 0 || indexVal >= len(arr) {
				return Result{}, indexPanic(indexVal, len(arr))
			}
			return Result{Type: "bool", Value: arr[indexVal]}, nil
		case []interface{}:
			// Arrays of structs (and other non-primitive elements).
			if indexVal < 0 || indexVal >= len(arr) {
				return Result{}, indexPanic(indexVal, len(arr))
			}
			elemType := arrayElemType(target.Type)
			if elemType == "" {
				elemType = inst.Type
			}
			return Result{Type: elemType, Value: copyValue(arr[indexVal])}, nil
		default:
			return Result{}, fmt.Errorf("index: unsupported array type %T", target.Value)
		}
	}

	return Result{}, fmt.Errorf("index: target type %s does not support indexing", target.Type)
}

// execIndexAssign handles `target[index] = value` for maps and arrays. Arrays
// and maps are shared by reference, so the update is visible through every
// value referring to them (as in the C backend).
func execIndexAssign(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 3 {
		return Result{}, fmt.Errorf("index.assign: expected 3 operands, got %d", len(inst.Operands))
	}
	target := operandValue(fr, inst.Operands[0])
	index := operandValue(fr, inst.Operands[1])
	value := operandValue(fr, inst.Operands[2])

	if m, ok := target.Value.(map[interface{}]interface{}); ok {
		m[index.Value] = value.Value
		return value, nil
	}
	i, err := toInt(index)
	if err != nil {
		return Result{}, fmt.Errorf("index.assign: index must be int, got %s", index.Type)
	}
	length := -1
	switch arr := target.Value.(type) {
	case []int:
		length = len(arr)
		if i >= 0 && i < length {
			v, err := toInt(value)
			if err != nil {
				return Result{}, err
			}
			arr[i] = v
		}
	case []float64:
		length = len(arr)
		if i >= 0 && i < length {
			v, err := toFloat(value)
			if err != nil {
				return Result{}, err
			}
			arr[i] = v
		}
	case []string:
		length = len(arr)
		if i >= 0 && i < length {
			v, err := toString(value)
			if err != nil {
				return Result{}, err
			}
			arr[i] = v
		}
	case []bool:
		length = len(arr)
		if i >= 0 && i < length {
			v, err := toBool(value)
			if err != nil {
				return Result{}, err
			}
			arr[i] = v
		}
	case []interface{}:
		length = len(arr)
		if i >= 0 && i < length {
			arr[i] = copyValue(value.Value)
		}
	default:
		return Result{}, fmt.Errorf("index.assign: unsupported target type %s (%T)", target.Type, target.Value)
	}
	if i < 0 || i >= length {
		return Result{}, indexPanic(i, length)
	}
	return value, nil
}

// execMapInit handles map initialization
func execMapInit(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	// Extract key and value types from map type (e.g., "map<string,int>" -> "string", "int")
	keyType, valueType, err := parseMapTypes(inst.Type)
	if err != nil {
		return Result{}, fmt.Errorf("map.init: invalid map type %s: %v", inst.Type, err)
	}

	// Create a map from the operands (key-value pairs)
	mapValue := make(map[interface{}]interface{})

	// Process operands in pairs (key, value, key, value, ...)
	for i := 0; i < len(inst.Operands); i += 2 {
		if i+1 >= len(inst.Operands) {
			return Result{}, fmt.Errorf("map.init: odd number of operands, expected key-value pairs")
		}

		key := operandValue(fr, inst.Operands[i])
		value := operandValue(fr, inst.Operands[i+1])

		// Validate key and value types
		if key.Type != keyType {
			return Result{}, fmt.Errorf("map.init: key type mismatch, expected %s, got %s", keyType, key.Type)
		}
		if value.Type != valueType {
			return Result{}, fmt.Errorf("map.init: value type mismatch, expected %s, got %s", valueType, value.Type)
		}

		// Store in map
		mapValue[key.Value] = value.Value
	}

	return Result{Type: inst.Type, Value: mapValue}, nil
}

// parseMapTypes extracts key and value types from a map type string
func parseMapTypes(mapType string) (string, string, error) {
	if !strings.HasPrefix(mapType, "map<") || !strings.HasSuffix(mapType, ">") {
		return "", "", fmt.Errorf("invalid map type format")
	}

	inner := mapType[4 : len(mapType)-1] // Remove "map<" and ">"
	parts := strings.Split(inner, ",")
	if len(parts) != 2 {
		return "", "", fmt.Errorf("map type must have exactly 2 type parameters")
	}

	keyType := strings.TrimSpace(parts[0])
	valueType := strings.TrimSpace(parts[1])

	return keyType, valueType, nil
}

func execArithmetic(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	return arithmetic(&inst, operandValue(fr, inst.Operands[0]), operandValue(fr, inst.Operands[1]))
}

// arithmetic implements add/sub/mul/div/mod on evaluated operands.
func arithmetic(inst *mir.Instruction, left, right Result) (Result, error) {
	if inst.Op == "add" {
		if res, ok := arrayConcat(left, right); ok {
			return res, nil
		}
	}

	// Handle float arithmetic
	if left.Type == "float" || right.Type == "float" || left.Type == "double" || right.Type == "double" {
		lf, err := toFloat(left)
		if err != nil {
			return Result{}, err
		}
		rf, err := toFloat(right)
		if err != nil {
			return Result{}, err
		}

		var res float64
		switch inst.Op {
		case "add":
			res = lf + rf
		case "sub":
			res = lf - rf
		case "mul":
			res = lf * rf
		case "div":
			// IEEE-754: x/0 is ±Inf or NaN, never an error.
			res = lf / rf
		case "mod":
			// Same as C fmod: truncated remainder with the sign of the dividend.
			res = math.Mod(lf, rf)
		default:
			return Result{}, fmt.Errorf("vm: unsupported float arithmetic operator %s", inst.Op)
		}
		return Result{Type: "float", Value: res}, nil
	}

	// Handle integer arithmetic (existing logic)
	li, err := toInt(left)
	if err != nil {
		return Result{}, err
	}
	ri, err := toInt(right)
	if err != nil {
		return Result{}, err
	}
	resType := chooseType(inst.Type, left.Type)
	var res int
	switch inst.Op {
	case "add":
		res = li + ri
	case "sub":
		res = li - ri
	case "mul":
		res = li * ri
	case "div":
		if ri == 0 {
			return Result{}, errIntDivZero
		}
		// Go defines MinInt64 / -1 == MinInt64; narrower types wrap below.
		res = li / ri
	case "mod":
		if ri == 0 {
			return Result{}, errIntDivZero
		}
		res = li % ri
	}
	return Result{Type: resType, Value: WrapInt(resType, res)}, nil
}

func execComparison(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	return comparison(&inst, operandValue(fr, inst.Operands[0]), operandValue(fr, inst.Operands[1]))
}

// comparison implements cmp.* on evaluated operands.
func comparison(inst *mir.Instruction, left, right Result) (Result, error) {

	// Handle different types of comparisons
	var res bool

	// String comparisons
	if left.Type == "string" && right.Type == "string" {
		leftStr, ok1 := left.Value.(string)
		rightStr, ok2 := right.Value.(string)
		if !ok1 || !ok2 {
			return Result{}, fmt.Errorf("vm: string comparison failed - invalid string values")
		}

		switch inst.Op {
		case "cmp.eq":
			res = leftStr == rightStr
		case "cmp.neq":
			res = leftStr != rightStr
		case "cmp.lt":
			res = leftStr < rightStr
		case "cmp.lte":
			res = leftStr <= rightStr
		case "cmp.gt":
			res = leftStr > rightStr
		case "cmp.gte":
			res = leftStr >= rightStr
		default:
			return Result{}, fmt.Errorf("vm: unsupported string comparison operator %s", inst.Op)
		}
		return Result{Type: "bool", Value: res}, nil
	}

	// Float comparisons
	if left.Type == "float" || right.Type == "float" || left.Type == "double" || right.Type == "double" {
		leftFloat, err := toFloat(left)
		if err != nil {
			return Result{}, err
		}
		rightFloat, err := toFloat(right)
		if err != nil {
			return Result{}, err
		}

		switch inst.Op {
		case "cmp.eq":
			res = leftFloat == rightFloat
		case "cmp.neq":
			res = leftFloat != rightFloat
		case "cmp.lt":
			res = leftFloat < rightFloat
		case "cmp.lte":
			res = leftFloat <= rightFloat
		case "cmp.gt":
			res = leftFloat > rightFloat
		case "cmp.gte":
			res = leftFloat >= rightFloat
		default:
			return Result{}, fmt.Errorf("vm: unsupported float comparison operator %s", inst.Op)
		}
		return Result{Type: "bool", Value: res}, nil
	}

	// Boolean comparisons
	if left.Type == "bool" && right.Type == "bool" {
		leftBool, ok1 := left.Value.(bool)
		rightBool, ok2 := right.Value.(bool)
		if !ok1 || !ok2 {
			return Result{}, fmt.Errorf("vm: boolean comparison failed - invalid boolean values")
		}

		switch inst.Op {
		case "cmp.eq":
			res = leftBool == rightBool
		case "cmp.neq":
			res = leftBool != rightBool
		default:
			return Result{}, fmt.Errorf("vm: unsupported boolean comparison operator %s", inst.Op)
		}
		return Result{Type: "bool", Value: res}, nil
	}

	// Integer comparisons (existing logic)
	li, err := toInt(left)
	if err != nil {
		return Result{}, err
	}
	ri, err := toInt(right)
	if err != nil {
		return Result{}, err
	}

	switch inst.Op {
	case "cmp.eq":
		res = li == ri
	case "cmp.neq":
		res = li != ri
	case "cmp.lt":
		res = li < ri
	case "cmp.lte":
		res = li <= ri
	case "cmp.gt":
		res = li > ri
	case "cmp.gte":
		res = li >= ri
	}
	return Result{Type: "bool", Value: res}, nil
}

func execLogical(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	left := operandValue(fr, inst.Operands[0])
	right := operandValue(fr, inst.Operands[1])
	lb, err := toBool(left)
	if err != nil {
		return Result{}, err
	}
	rb, err := toBool(right)
	if err != nil {
		return Result{}, err
	}
	var res bool
	if inst.Op == "and" {
		res = lb && rb
	} else {
		res = lb || rb
	}
	return Result{Type: "bool", Value: res}, nil
}

func execStringConcat(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	left := operandValue(fr, inst.Operands[0])
	right := operandValue(fr, inst.Operands[1])

	// Convert operands to strings
	leftStr, err := toString(left)
	if err != nil {
		return Result{}, fmt.Errorf("strcat: left operand: %w", err)
	}
	rightStr, err := toString(right)
	if err != nil {
		return Result{}, fmt.Errorf("strcat: right operand: %w", err)
	}

	// Use pooled strings.Builder for efficient concatenation
	builder := GetStringBuilder()
	defer PutStringBuilder(builder)

	builder.Grow(len(leftStr) + len(rightStr)) // Pre-allocate capacity
	builder.WriteString(leftStr)
	builder.WriteString(rightStr)

	return Result{Type: "string", Value: builder.String()}, nil
}

func execUnary(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	operand := operandValue(fr, inst.Operands[0])

	switch inst.Op {
	case "neg":
		if bits, _ := intWidth(operand.Type); bits != 0 {
			val := operand.Value.(int)
			return Result{Type: operand.Type, Value: WrapInt(operand.Type, -val)}, nil
		} else if operand.Type == "float" || operand.Type == "double" {
			val := operand.Value.(float64)
			return Result{Type: "float", Value: -val}, nil
		}
		return Result{}, fmt.Errorf("neg: operand must be int or float, got %s", operand.Type)
	case "not":
		if operand.Type == "bool" {
			val := operand.Value.(bool)
			return Result{Type: "bool", Value: !val}, nil
		}
		return Result{}, fmt.Errorf("not: operand must be bool, got %s", operand.Type)
	case "bitnot":
		if bits, _ := intWidth(operand.Type); bits != 0 {
			val := operand.Value.(int)
			return Result{Type: operand.Type, Value: WrapInt(operand.Type, ^val)}, nil
		}
		return Result{}, fmt.Errorf("bitnot: operand must be int, got %s", operand.Type)
	default:
		return Result{}, fmt.Errorf("unsupported unary operation %q", inst.Op)
	}
}

func execCall(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) == 0 {
		return Result{}, fmt.Errorf("call instruction missing callee operand")
	}
	calleeOp := inst.Operands[0]
	if calleeOp.Kind != mir.OperandLiteral {
		return Result{}, fmt.Errorf("call expects literal callee operand")
	}
	callee := calleeOp.Literal

	// Check if it's an intrinsic function
	if result, handled := execIntrinsic(callee, inst.Operands[1:], fr); handled {
		return result, nil
	}

	fn, ok := funcs[callee]
	if !ok {
		// Check if it's an imported module function (contains a dot but not std.*)
		if strings.Contains(callee, ".") && !strings.HasPrefix(callee, "std.") {
			// For now, return a default value for imported functions
			// In a real implementation, this would need to load and execute the imported module
			return Result{Type: "int", Value: 0}, nil
		}
		// Record coverage for std library functions that aren't intrinsics
		if strings.HasPrefix(callee, "std.") {
			recordCoverage(callee, "", 0)
		}
		return Result{}, fmt.Errorf("callee %q not found", callee)
	}

	// Record coverage for std library functions
	if strings.HasPrefix(callee, "std.") {
		recordCoverage(callee, "", 0)
	}
	isAsync := strings.HasPrefix(fn.ReturnType, "Promise<")
	var args []Result
	if isAsync {
		// The goroutine outlives this frame: arguments must live on the heap.
		args = make([]Result, 0, len(fn.Params))
	} else {
		// Arguments are copied into the callee's frame on entry, so they can
		// live on this goroutine's stack until the call returns.
		mark := fr.st.mark()
		defer fr.st.restore(mark)
		args = fr.st.alloc(len(inst.Operands) - 1)[:0]
	}
	for _, op := range inst.Operands[1:] {
		args = append(args, operandValue(fr, op))
	}

	// Check if function returns a Promise (async function)
	if isAsync {
		// Execute async function and return a Promise
		promiseID := newPromise()

		// Execute function asynchronously
		go func() {
			result, err := fr.m.execFunction(fn, args, nil)
			if err != nil {
				rejectPromise(promiseID, err)
			} else {
				resolvePromise(promiseID, result)
			}
		}()

		// Return Promise immediately
		return Result{
			Type:  "Promise",
			Value: promiseID,
		}, nil
	}

	// Synchronous execution for non-async functions
	return fr.m.execFunction(fn, args, fr.st)
}

// recordCoverage records a function call for coverage tracking
func recordCoverage(functionName, filePath string, lineNumber int) {
	coverageMu.Lock()
	defer coverageMu.Unlock()

	if !coverageEnabled {
		return
	}

	key := fmt.Sprintf("%s:%s:%d", functionName, filePath, lineNumber)
	if entry, exists := coverageData[key]; exists {
		entry.CallCount++
	} else {
		coverageData[key] = &coverageEntry{
			FunctionName: functionName,
			FilePath:     filePath,
			LineNumber:   lineNumber,
			CallCount:    1,
		}
	}
}

// SetCoverageEnabled enables or disables coverage tracking
func SetCoverageEnabled(enabled bool) {
	coverageMu.Lock()
	defer coverageMu.Unlock()
	coverageEnabled = enabled
}

// IsCoverageEnabled returns whether coverage tracking is enabled
func IsCoverageEnabled() bool {
	coverageMu.RLock()
	defer coverageMu.RUnlock()
	return coverageEnabled
}

// ResetCoverage clears all coverage data
func ResetCoverage() {
	coverageMu.Lock()
	defer coverageMu.Unlock()
	coverageData = make(map[string]*coverageEntry)
}

// ExportCoverage exports coverage data as JSON
func ExportCoverage() ([]byte, error) {
	coverageMu.RLock()
	defer coverageMu.RUnlock()

	entries := make([]*coverageEntry, 0, len(coverageData))
	for _, entry := range coverageData {
		entries = append(entries, entry)
	}

	data := map[string]interface{}{
		"entries": entries,
	}

	return json.Marshal(data)
}

// execIntrinsic handles intrinsic function calls like std.io.println.
// Returns (result, handled) where handled indicates if the function was an intrinsic.
func execIntrinsic(callee string, operands []mir.Operand, fr *frame) (Result, bool) {
	// Record coverage for std library functions
	if strings.HasPrefix(callee, "std.") {
		recordCoverage(callee, "", 0) // File path and line number not available in VM
	}
	if res, ok := execStdIntrinsic(callee, operands, fr); ok {
		return res, true
	}

	switch callee {
	case "len":
		// Builtin len: the length of any array value (whatever its static
		// type says: arrays read from struct fields or nested arrays) and the
		// byte length of a string (C strlen).
		if len(operands) == 1 {
			arg := operandValue(fr, operands[0])
			switch v := arg.Value.(type) {
			case []int:
				return Result{Type: "int", Value: len(v)}, true
			case []string:
				return Result{Type: "int", Value: len(v)}, true
			case []float64:
				return Result{Type: "int", Value: len(v)}, true
			case []bool:
				return Result{Type: "int", Value: len(v)}, true
			case []interface{}:
				return Result{Type: "int", Value: len(v)}, true
			case string:
				return Result{Type: "int", Value: len(v)}, true
			}
		}
		return Result{}, false
	case "std.io.print":
		if len(operands) == 1 {
			arg := operandValue(fr, operands[0])
			fmt.Print(printable(arg))
			return Result{Type: "void", Value: nil}, true
		}
	case "std.io.println":
		if len(operands) == 1 {
			arg := operandValue(fr, operands[0])
			fmt.Println(printable(arg))
			return Result{Type: "void", Value: nil}, true
		} else if len(operands) == 0 {
			fmt.Println()
			return Result{Type: "void", Value: nil}, true
		}
	case "std.io.read_line":
		line, err := readLineFromStdin()
		if err != nil && !errors.Is(err, io.EOF) {
			return Result{Type: "string", Value: ""}, true
		}
		return Result{Type: "string", Value: line}, true
	case "std.io.read_line_async":
		// Async version - execute in goroutine and return Promise
		promiseID := newPromise()
		go func() {
			line, err := readLineFromStdin()
			if err != nil && !errors.Is(err, io.EOF) {
				rejectPromise(promiseID, err)
			} else {
				resolvePromise(promiseID, Result{Type: "string", Value: line})
			}
		}()
		return Result{Type: "Promise", Value: promiseID}, true
	case "std.log.debug":
		return handleLogIntrinsic("debug", operands, fr)
	case "std.log.info":
		return handleLogIntrinsic("info", operands, fr)
	case "std.log.warn":
		return handleLogIntrinsic("warn", operands, fr)
	case "std.log.error":
		return handleLogIntrinsic("error", operands, fr)
	case "std.log.set_level":
		if len(operands) == 1 {
			levelVal := operandValue(fr, operands[0])
			levelStr, err := toString(levelVal)
			if err != nil {
				levelStr = fmt.Sprint(levelVal.Value)
			}
			success := logging.SetLevelByName(strings.TrimSpace(levelStr))
			return Result{Type: "bool", Value: success}, true
		}
		return Result{Type: "bool", Value: false}, true
	case "std.math.max":
		if len(operands) == 2 {
			left := operandValue(fr, operands[0])
			right := operandValue(fr, operands[1])
			if left.Type == "int" && right.Type == "int" {
				leftVal := left.Value.(int)
				rightVal := right.Value.(int)
				if leftVal > rightVal {
					return Result{Type: "int", Value: leftVal}, true
				}
				return Result{Type: "int", Value: rightVal}, true
			}
		}
	case "std.math.min":
		if len(operands) == 2 {
			left := operandValue(fr, operands[0])
			right := operandValue(fr, operands[1])
			if left.Type == "int" && right.Type == "int" {
				leftVal := left.Value.(int)
				rightVal := right.Value.(int)
				if leftVal < rightVal {
					return Result{Type: "int", Value: leftVal}, true
				}
				return Result{Type: "int", Value: rightVal}, true
			}
		}
	case "std.math.abs":
		if len(operands) == 1 {
			arg := operandValue(fr, operands[0])
			if arg.Type == "int" {
				val := arg.Value.(int)
				if val < 0 {
					val = -val
				}
				return Result{Type: "int", Value: val}, true
			}
		}
	case "std.math.pow":
		if len(operands) == 2 {
			base := operandValue(fr, operands[0])
			exp := operandValue(fr, operands[1])
			if base.Type == "int" && exp.Type == "int" {
				baseVal := base.Value.(int)
				expVal := exp.Value.(int)
				result := 1
				for i := 0; i < expVal; i++ {
					result *= baseVal
				}
				return Result{Type: "int", Value: result}, true
			}
			// std.math.pow is declared (x:float, y:float):float.
			if bf, ok := toFloat64(base); ok {
				if ef, ok := toFloat64(exp); ok {
					return Result{Type: "float", Value: math.Pow(bf, ef)}, true
				}
			}
		}
	case "std.math.gcd":
		if len(operands) == 2 {
			a := operandValue(fr, operands[0])
			b := operandValue(fr, operands[1])
			if a.Type == "int" && b.Type == "int" {
				aVal := a.Value.(int)
				bVal := b.Value.(int)
				if aVal < 0 {
					aVal = -aVal
				}
				if bVal < 0 {
					bVal = -bVal
				}
				for bVal != 0 {
					aVal, bVal = bVal, aVal%bVal
				}
				return Result{Type: "int", Value: aVal}, true
			}
		}
	case "std.math.lcm":
		if len(operands) == 2 {
			a := operandValue(fr, operands[0])
			b := operandValue(fr, operands[1])
			if a.Type == "int" && b.Type == "int" {
				aVal := a.Value.(int)
				bVal := b.Value.(int)
				if aVal < 0 {
					aVal = -aVal
				}
				if bVal < 0 {
					bVal = -bVal
				}
				gcd := aVal
				temp := bVal
				for temp != 0 {
					gcd, temp = temp, gcd%temp
				}
				if gcd == 0 {
					return Result{Type: "int", Value: 0}, true
				}
				lcm := (aVal * bVal) / gcd
				return Result{Type: "int", Value: lcm}, true
			}
		}
	case "std.math.factorial":
		if len(operands) == 1 {
			n := operandValue(fr, operands[0])
			if n.Type == "int" {
				nVal := n.Value.(int)
				if nVal < 0 {
					return Result{Type: "int", Value: 0}, true
				}
				result := 1
				for i := 1; i <= nVal; i++ {
					result *= i
				}
				return Result{Type: "int", Value: result}, true
			}
		}
	case "std.math.sqrt", "std.math.floor", "std.math.ceil", "std.math.round", "std.math.trunc":
		// float -> float, as the C runtime's omni_sqrt/floor/ceil/round/trunc
		// (these Go functions are exact, like C's: the results are
		// bit-identical). Integer arguments are converted.
		if len(operands) == 1 {
			if x, ok := toFloat64(operandValue(fr, operands[0])); ok {
				f := map[string]func(float64) float64{
					"std.math.sqrt": math.Sqrt, "std.math.floor": math.Floor, "std.math.ceil": math.Ceil,
					"std.math.round": math.Round, "std.math.trunc": math.Trunc,
				}[callee]
				return Result{Type: "float", Value: f(x)}, true
			}
		}
	case "std.math.is_prime":
		if len(operands) == 1 {
			n := operandValue(fr, operands[0])
			if n.Type == "int" {
				nVal := n.Value.(int)
				if nVal < 2 {
					return Result{Type: "bool", Value: false}, true
				}
				if nVal == 2 {
					return Result{Type: "bool", Value: true}, true
				}
				if nVal%2 == 0 {
					return Result{Type: "bool", Value: false}, true
				}
				for i := 3; i*i <= nVal; i += 2 {
					if nVal%i == 0 {
						return Result{Type: "bool", Value: false}, true
					}
				}
				return Result{Type: "bool", Value: true}, true
			}
		}
	case "std.math.max_float":
		if len(operands) == 2 {
			a := operandValue(fr, operands[0])
			b := operandValue(fr, operands[1])
			if a.Type == "float" && b.Type == "float" {
				aVal := a.Value.(float64)
				bVal := b.Value.(float64)
				if aVal > bVal {
					return Result{Type: "float", Value: aVal}, true
				}
				return Result{Type: "float", Value: bVal}, true
			}
		}
	case "std.math.min_float":
		if len(operands) == 2 {
			a := operandValue(fr, operands[0])
			b := operandValue(fr, operands[1])
			if a.Type == "float" && b.Type == "float" {
				aVal := a.Value.(float64)
				bVal := b.Value.(float64)
				if aVal < bVal {
					return Result{Type: "float", Value: aVal}, true
				}
				return Result{Type: "float", Value: bVal}, true
			}
		}
	case "std.math.abs_float":
		if len(operands) == 1 {
			x := operandValue(fr, operands[0])
			if x.Type == "float" {
				xVal := x.Value.(float64)
				if xVal < 0 {
					return Result{Type: "float", Value: -xVal}, true
				}
				return Result{Type: "float", Value: xVal}, true
			}
		}
	case "std.math.toString":
		if len(operands) == 1 {
			n := operandValue(fr, operands[0])
			if n.Type == "int" {
				nVal := n.Value.(int)
				return Result{Type: "string", Value: fmt.Sprintf("%d", nVal)}, true
			}
		}
	case "std.int_to_string":
		if len(operands) == 1 {
			n := operandValue(fr, operands[0])
			if n.Type == "int" {
				nVal := n.Value.(int)
				return Result{Type: "string", Value: fmt.Sprintf("%d", nVal)}, true
			}
		}
	case "std.bool_to_string":
		if len(operands) == 1 {
			b := operandValue(fr, operands[0])
			if b.Type == "bool" {
				bVal := b.Value.(bool)
				if bVal {
					return Result{Type: "string", Value: "true"}, true
				}
				return Result{Type: "string", Value: "false"}, true
			}
		}
	case "std.float_to_string":
		if len(operands) == 1 {
			f := operandValue(fr, operands[0])
			if f.Type == "float" || f.Type == "double" {
				fVal := f.Value.(float64)
				return Result{Type: "string", Value: FormatFloat(fVal)}, true
			}
		}
	case "std.string_to_int":
		if len(operands) == 1 {
			s := operandValue(fr, operands[0])
			if s.Type == "string" {
				sVal := s.Value.(string)
				if i, err := strconv.Atoi(sVal); err == nil {
					return Result{Type: "int", Value: int32(i)}, true
				}
			}
		}
	case "std.string_to_float":
		if len(operands) == 1 {
			s := operandValue(fr, operands[0])
			if s.Type == "string" {
				sVal := s.Value.(string)
				if f, err := strconv.ParseFloat(sVal, 64); err == nil {
					return Result{Type: "float", Value: f}, true
				}
			}
		}
	case "std.string_to_bool":
		if len(operands) == 1 {
			s := operandValue(fr, operands[0])
			if s.Type == "string" {
				sVal := s.Value.(string)
				if sVal == "true" {
					return Result{Type: "bool", Value: true}, true
				} else if sVal == "false" {
					return Result{Type: "bool", Value: false}, true
				}
			}
		}
	// File operations
	case "std.file.exists":
		if len(operands) == 1 {
			if name, err := toString(operandValue(fr, operands[0])); err == nil {
				exists, _ := vmFileExists(name)
				return Result{Type: "int", Value: boolToInt(exists)}, true
			}
		}
		return Result{Type: "int", Value: 0}, true
	case "std.file.size":
		if len(operands) == 1 {
			if name, err := toString(operandValue(fr, operands[0])); err == nil {
				statSize, sizeErr := vmFileSize(name)
				if sizeErr != nil {
					return Result{Type: "int", Value: -1}, true
				}
				return Result{Type: "int", Value: statSize}, true
			}
		}
		return Result{Type: "int", Value: -1}, true
	case "std.file.open":
		if len(operands) == 2 {
			name, err1 := toString(operandValue(fr, operands[0]))
			mode, err2 := toString(operandValue(fr, operands[1]))
			if err1 != nil || err2 != nil {
				return Result{Type: "int", Value: -1}, true
			}
			handle, err := vmFileOpen(name, mode)
			if err != nil {
				return Result{Type: "int", Value: -1}, true
			}
			return Result{Type: "int", Value: handle}, true
		}
		return Result{Type: "int", Value: -1}, true
	case "std.file.write":
		if len(operands) == 3 {
			handleVal := operandValue(fr, operands[0])
			data, errData := toString(operandValue(fr, operands[1]))
			sizeVal, errSize := toInt(operandValue(fr, operands[2]))
			if errData == nil && errSize == nil {
				handle, errHandle := toInt(handleVal)
				if errHandle == nil {
					written, writeErr := vmFileWrite(handle, data, sizeVal)
					if writeErr != nil {
						return Result{Type: "int", Value: -1}, true
					}
					return Result{Type: "int", Value: written}, true
				}
			}
		}
		return Result{Type: "int", Value: -1}, true
	case "std.file.close":
		if len(operands) == 1 {
			fileHandle, err := toInt(operandValue(fr, operands[0]))
			if err != nil {
				return Result{Type: "int", Value: -1}, true
			}
			if err := vmFileClose(fileHandle); err != nil {
				return Result{Type: "int", Value: -1}, true
			}
			return Result{Type: "int", Value: 0}, true
		}
		return Result{Type: "int", Value: -1}, true
	case "std.string.length":
		if len(operands) == 1 {
			arg := operandValue(fr, operands[0])
			if arg.Type == "string" {
				str := arg.Value.(string)
				return Result{Type: "int", Value: len(str)}, true
			}
		}
	case "std.string.concat":
		if len(operands) == 2 {
			left := operandValue(fr, operands[0])
			right := operandValue(fr, operands[1])
			if left.Type == "string" && right.Type == "string" {
				leftStr := left.Value.(string)
				rightStr := right.Value.(string)
				return Result{Type: "string", Value: leftStr + rightStr}, true
			}
		}
	case "std.string.substring":
		if len(operands) == 3 {
			s := operandValue(fr, operands[0])
			start := operandValue(fr, operands[1])
			end := operandValue(fr, operands[2])
			if s.Type == "string" && start.Type == "int" && end.Type == "int" {
				str := s.Value.(string)
				startIdx := start.Value.(int)
				endIdx := end.Value.(int)
				if startIdx < 0 || endIdx > len(str) || startIdx > endIdx {
					return Result{Type: "string", Value: ""}, true
				}
				return Result{Type: "string", Value: str[startIdx:endIdx]}, true
			}
		}
	case "std.string.char_at":
		if len(operands) == 2 {
			s := operandValue(fr, operands[0])
			idx := operandValue(fr, operands[1])
			if s.Type == "string" && idx.Type == "int" {
				str := s.Value.(string)
				index := idx.Value.(int)
				if index < 0 || index >= len(str) {
					return Result{Type: "char", Value: 0}, true
				}
				return Result{Type: "char", Value: int(str[index])}, true
			}
		}
	case "std.string.starts_with":
		if len(operands) == 2 {
			s := operandValue(fr, operands[0])
			prefix := operandValue(fr, operands[1])
			if s.Type == "string" && prefix.Type == "string" {
				str := s.Value.(string)
				pre := prefix.Value.(string)
				if len(pre) > len(str) {
					return Result{Type: "bool", Value: false}, true
				}
				return Result{Type: "bool", Value: str[:len(pre)] == pre}, true
			}
		}
	case "std.string.ends_with":
		if len(operands) == 2 {
			s := operandValue(fr, operands[0])
			suffix := operandValue(fr, operands[1])
			if s.Type == "string" && suffix.Type == "string" {
				str := s.Value.(string)
				suf := suffix.Value.(string)
				if len(suf) > len(str) {
					return Result{Type: "bool", Value: false}, true
				}
				return Result{Type: "bool", Value: str[len(str)-len(suf):] == suf}, true
			}
		}
	case "std.string.contains":
		if len(operands) == 2 {
			s := operandValue(fr, operands[0])
			substr := operandValue(fr, operands[1])
			if s.Type == "string" && substr.Type == "string" {
				str := s.Value.(string)
				sub := substr.Value.(string)
				return Result{Type: "bool", Value: strings.Contains(str, sub)}, true
			}
		}
	case "std.string.index_of":
		if len(operands) == 2 {
			s := operandValue(fr, operands[0])
			substr := operandValue(fr, operands[1])
			if s.Type == "string" && substr.Type == "string" {
				str := s.Value.(string)
				sub := substr.Value.(string)
				idx := strings.Index(str, sub)
				return Result{Type: "int", Value: idx}, true
			}
		}
	case "std.string.last_index_of":
		if len(operands) == 2 {
			s := operandValue(fr, operands[0])
			substr := operandValue(fr, operands[1])
			if s.Type == "string" && substr.Type == "string" {
				str := s.Value.(string)
				sub := substr.Value.(string)
				idx := strings.LastIndex(str, sub)
				return Result{Type: "int", Value: idx}, true
			}
		}
	case "std.string.trim":
		if len(operands) == 1 {
			s := operandValue(fr, operands[0])
			if s.Type == "string" {
				str := s.Value.(string)
				return Result{Type: "string", Value: strings.TrimSpace(str)}, true
			}
		}
	case "std.string.to_upper":
		if len(operands) == 1 {
			s := operandValue(fr, operands[0])
			if s.Type == "string" {
				str := s.Value.(string)
				return Result{Type: "string", Value: strings.ToUpper(str)}, true
			}
		}
	case "std.string.to_lower":
		if len(operands) == 1 {
			s := operandValue(fr, operands[0])
			if s.Type == "string" {
				str := s.Value.(string)
				return Result{Type: "string", Value: strings.ToLower(str)}, true
			}
		}
	case "std.string.equals":
		if len(operands) == 2 {
			a := operandValue(fr, operands[0])
			b := operandValue(fr, operands[1])
			if a.Type == "string" && b.Type == "string" {
				aStr := a.Value.(string)
				bStr := b.Value.(string)
				return Result{Type: "bool", Value: aStr == bStr}, true
			}
		}
	case "std.string.compare":
		if len(operands) == 2 {
			a := operandValue(fr, operands[0])
			b := operandValue(fr, operands[1])
			if a.Type == "string" && b.Type == "string" {
				aStr := a.Value.(string)
				bStr := b.Value.(string)
				return Result{Type: "int", Value: strings.Compare(aStr, bStr)}, true
			}
		}
	case "std.testing.suite":
		if len(operands) == 0 {
			id := newTestingSuiteID()
			return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(id)}, true
		}
		return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
	case "std.testing.expect":
		if len(operands) >= 3 {
			suiteIDRes := operandValue(fr, operands[0])
			id, ok := suiteIDFromResult(suiteIDRes)
			if !ok {
				return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
			}
			name := stringFromResult(operandValue(fr, operands[1]))
			passed := boolFromResult(operandValue(fr, operands[2]))
			message := ""
			if len(operands) >= 4 {
				message = stringFromResult(operandValue(fr, operands[3]))
			}
			testingSuitesMu.Lock()
			suite := ensureTestingSuiteLocked(id)
			recordTestingResultLocked(suite, name, passed, message)
			testingSuitesMu.Unlock()
			return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(id)}, true
		}
		return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
	case "std.testing.pass":
		if len(operands) >= 2 {
			suiteIDRes := operandValue(fr, operands[0])
			id, ok := suiteIDFromResult(suiteIDRes)
			if !ok {
				return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
			}
			name := stringFromResult(operandValue(fr, operands[1]))
			testingSuitesMu.Lock()
			suite := ensureTestingSuiteLocked(id)
			recordTestingResultLocked(suite, name, true, "")
			testingSuitesMu.Unlock()
			return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(id)}, true
		}
		return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
	case "std.testing.fail":
		if len(operands) >= 3 {
			suiteIDRes := operandValue(fr, operands[0])
			id, ok := suiteIDFromResult(suiteIDRes)
			if !ok {
				return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
			}
			name := stringFromResult(operandValue(fr, operands[1]))
			message := stringFromResult(operandValue(fr, operands[2]))
			testingSuitesMu.Lock()
			suite := ensureTestingSuiteLocked(id)
			recordTestingResultLocked(suite, name, false, message)
			testingSuitesMu.Unlock()
			return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(id)}, true
		}
		return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
	case "std.testing.equal_int":
		if len(operands) >= 4 {
			suiteIDRes := operandValue(fr, operands[0])
			id, ok := suiteIDFromResult(suiteIDRes)
			if !ok {
				return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
			}
			name := stringFromResult(operandValue(fr, operands[1]))
			expectedRes := operandValue(fr, operands[2])
			actualRes := operandValue(fr, operands[3])
			expectedVal, expErr := toInt(expectedRes)
			actualVal, actErr := toInt(actualRes)
			passed := expErr == nil && actErr == nil && expectedVal == actualVal
			message := fmt.Sprintf("expected %v, got %v", expectedRes.Value, actualRes.Value)
			if expErr == nil && actErr == nil {
				message = fmt.Sprintf("expected %d, got %d", expectedVal, actualVal)
			}
			testingSuitesMu.Lock()
			suite := ensureTestingSuiteLocked(id)
			recordTestingResultLocked(suite, name, passed, message)
			testingSuitesMu.Unlock()
			return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(id)}, true
		}
		return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
	case "std.testing.equal_bool":
		if len(operands) >= 4 {
			suiteIDRes := operandValue(fr, operands[0])
			id, ok := suiteIDFromResult(suiteIDRes)
			if !ok {
				return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
			}
			name := stringFromResult(operandValue(fr, operands[1]))
			expectedRes := operandValue(fr, operands[2])
			actualRes := operandValue(fr, operands[3])
			expectedVal, expErr := toBool(expectedRes)
			actualVal, actErr := toBool(actualRes)
			passed := expErr == nil && actErr == nil && expectedVal == actualVal
			expStr := stringFromResult(expectedRes)
			actStr := stringFromResult(actualRes)
			message := fmt.Sprintf("expected %s, got %s", expStr, actStr)
			testingSuitesMu.Lock()
			suite := ensureTestingSuiteLocked(id)
			recordTestingResultLocked(suite, name, passed, message)
			testingSuitesMu.Unlock()
			return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(id)}, true
		}
		return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
	case "std.testing.equal_string":
		if len(operands) >= 4 {
			suiteIDRes := operandValue(fr, operands[0])
			id, ok := suiteIDFromResult(suiteIDRes)
			if !ok {
				return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
			}
			name := stringFromResult(operandValue(fr, operands[1]))
			expectedStr := stringFromResult(operandValue(fr, operands[2]))
			actualStr := stringFromResult(operandValue(fr, operands[3]))
			passed := expectedStr == actualStr
			message := fmt.Sprintf("expected %q, got %q", expectedStr, actualStr)
			testingSuitesMu.Lock()
			suite := ensureTestingSuiteLocked(id)
			recordTestingResultLocked(suite, name, passed, message)
			testingSuitesMu.Unlock()
			return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(id)}, true
		}
		return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
	case "std.testing.equal_float":
		if len(operands) >= 4 {
			return execTestingEqualFloat(fr, operands, 6)
		}
		return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
	case "std.testing.equal_float_precision":
		if len(operands) >= 5 {
			precisionRes := operandValue(fr, operands[4])
			precision, err := toInt(precisionRes)
			if err != nil || precision < 0 {
				precision = 6
			}
			return execTestingEqualFloat(fr, operands[:4], precision)
		}
		return Result{Type: "std.testing.Suite", Value: buildTestingSuiteStruct(0)}, true
	case "std.testing.total":
		if len(operands) >= 1 {
			suiteIDRes := operandValue(fr, operands[0])
			id, ok := suiteIDFromResult(suiteIDRes)
			if !ok {
				return Result{Type: "int", Value: 0}, true
			}
			testingSuitesMu.Lock()
			suite := ensureTestingSuiteLocked(id)
			total := suite.total
			testingSuitesMu.Unlock()
			return Result{Type: "int", Value: total}, true
		}
		return Result{Type: "int", Value: 0}, true
	case "std.testing.failures":
		if len(operands) >= 1 {
			suiteIDRes := operandValue(fr, operands[0])
			id, ok := suiteIDFromResult(suiteIDRes)
			if !ok {
				return Result{Type: "int", Value: 0}, true
			}
			testingSuitesMu.Lock()
			suite := ensureTestingSuiteLocked(id)
			failures := suite.failed
			testingSuitesMu.Unlock()
			return Result{Type: "int", Value: failures}, true
		}
		return Result{Type: "int", Value: 0}, true
	case "std.testing.summary":
		if len(operands) >= 1 {
			suiteIDRes := operandValue(fr, operands[0])
			id, ok := suiteIDFromResult(suiteIDRes)
			if !ok {
				return Result{Type: "int", Value: 0}, true
			}
			testingSuitesMu.Lock()
			suite := ensureTestingSuiteLocked(id)
			total := suite.total
			failures := suite.failed
			testingSuitesMu.Unlock()
			passedCount := total - failures
			fmt.Printf("\nTest Summary: %d total, %d passed, %d failed\n", total, passedCount, failures)
			return Result{Type: "int", Value: failures}, true
		}
		return Result{Type: "int", Value: 0}, true
	case "std.testing.passed":
		if len(operands) >= 1 {
			suiteIDRes := operandValue(fr, operands[0])
			id, ok := suiteIDFromResult(suiteIDRes)
			if !ok {
				return Result{Type: "bool", Value: false}, true
			}
			testingSuitesMu.Lock()
			suite := ensureTestingSuiteLocked(id)
			passed := suite.failed == 0
			testingSuitesMu.Unlock()
			return Result{Type: "bool", Value: passed}, true
		}
		return Result{Type: "bool", Value: false}, true
	case "std.testing.exit":
		if len(operands) >= 1 {
			suiteIDRes := operandValue(fr, operands[0])
			id, ok := suiteIDFromResult(suiteIDRes)
			if !ok {
				panic(exitSignal{code: 0})
			}
			testingSuitesMu.Lock()
			suite := ensureTestingSuiteLocked(id)
			failures := suite.failed
			testingSuitesMu.Unlock()
			panic(exitSignal{code: failures})
		}
		panic(exitSignal{code: 0})
	case "std.test.start":
		if len(operands) == 1 {
			testName := operandValue(fr, operands[0])
			if testName.Type == "string" {
				fmt.Printf("Running test: %s\n", testName.Value)
				return Result{Type: "void", Value: nil}, true
			}
		}
	case "std.test.end":
		if len(operands) == 2 {
			testName := operandValue(fr, operands[0])
			passed := operandValue(fr, operands[1])
			if testName.Type != "string" || passed.Type != "bool" {
				return Result{Type: "void", Value: nil}, true
			}

			passedVal, _ := toBool(passed)
			if passedVal {
				fmt.Printf("✓ %s PASSED\n", testName.Value)
			} else {
				fmt.Printf("✗ %s FAILED\n", testName.Value)
			}
			return Result{Type: "void", Value: nil}, true
		}
	case "std.assert":
		if len(operands) == 2 {
			condition := operandValue(fr, operands[0])
			message := operandValue(fr, operands[1])
			if condition.Type != "bool" || message.Type != "string" {
				return Result{Type: "void", Value: nil}, true
			}

			conditionVal, _ := toBool(condition)
			if !conditionVal {
				fmt.Printf("  ASSERTION FAILED: %s\n", message.Value)
			}

			return Result{Type: "void", Value: nil}, true
		}
	case "std.assert.eq":
		if len(operands) == 3 {
			expected := operandValue(fr, operands[0])
			actual := operandValue(fr, operands[1])
			message := operandValue(fr, operands[2])
			if message.Type != "string" {
				return Result{Type: "void", Value: nil}, true
			}

			var equal bool
			if expected.Type == actual.Type {
				switch expected.Type {
				case "int":
					expectedVal, _ := toInt(expected)
					actualVal, _ := toInt(actual)
					equal = expectedVal == actualVal
				case "string":
					expectedStr, _ := toString(expected)
					actualStr, _ := toString(actual)
					equal = expectedStr == actualStr
				case "bool":
					expectedBool, _ := toBool(expected)
					actualBool, _ := toBool(actual)
					equal = expectedBool == actualBool
				case "float", "double":
					expectedFloat, _ := toFloat(expected)
					actualFloat, _ := toFloat(actual)
					equal = expectedFloat == actualFloat
				default:
					equal = expected.Value == actual.Value
				}
			}

			if !equal {
				fmt.Printf("  ASSERTION FAILED: %s (expected: %v, actual: %v)\n", message.Value, expected.Value, actual.Value)
			}

			return Result{Type: "void", Value: nil}, true
		}
	case "std.assert.true":
		if len(operands) == 2 {
			condition := operandValue(fr, operands[0])
			message := operandValue(fr, operands[1])
			if condition.Type != "bool" || message.Type != "string" {
				return Result{Type: "void", Value: nil}, true
			}

			conditionVal, _ := toBool(condition)
			if !conditionVal {
				fmt.Printf("  ASSERTION FAILED: %s (expected: true, actual: false)\n", message.Value)
			}
		}

		return Result{Type: "void", Value: nil}, true
	case "std.assert.false":
		if len(operands) == 2 {
			condition := operandValue(fr, operands[0])
			message := operandValue(fr, operands[1])
			if condition.Type != "bool" || message.Type != "string" {
				return Result{Type: "void", Value: nil}, true
			}

			conditionVal, _ := toBool(condition)
			if conditionVal {
				fmt.Printf("  ASSERTION FAILED: %s (expected: false, actual: true)\n", message.Value)
			}
		}

		return Result{Type: "void", Value: nil}, true
	case "std.test.summary":
		if len(operands) == 0 {
			fmt.Printf("\nTest Summary: All tests completed\n")
			return Result{Type: "int", Value: 0}, true
		}
	case "std.os.args":
		args := cloneCLIArgs()
		if args == nil {
			args = []string{}
		}
		return Result{Type: "array<string>", Value: args}, true
	case "std.os.has_flag":
		if len(operands) == 1 {
			name, err := toString(operandValue(fr, operands[0]))
			if err != nil {
				return Result{Type: "bool", Value: false}, true
			}
			return Result{Type: "bool", Value: hasFlag(name)}, true
		}
		return Result{Type: "bool", Value: false}, true
	case "std.os.get_flag":
		if len(operands) == 2 {
			name, err1 := toString(operandValue(fr, operands[0]))
			if err1 != nil {
				return Result{Type: "string", Value: ""}, true
			}
			def, err2 := toString(operandValue(fr, operands[1]))
			if err2 != nil {
				return Result{Type: "string", Value: ""}, true
			}
			return Result{Type: "string", Value: getFlagValue(name, def)}, true
		}
		return Result{Type: "string", Value: ""}, true
	case "std.os.positional_arg":
		if len(operands) == 2 {
			index, err1 := toInt(operandValue(fr, operands[0]))
			if err1 != nil {
				return Result{Type: "string", Value: ""}, true
			}
			def, err2 := toString(operandValue(fr, operands[1]))
			if err2 != nil {
				return Result{Type: "string", Value: ""}, true
			}
			return Result{Type: "string", Value: positionalArgValue(index, def)}, true
		}
		return Result{Type: "string", Value: ""}, true
	case "std.os.args_count":
		cliArgsMu.RLock()
		count := len(cliArgs)
		cliArgsMu.RUnlock()
		return Result{Type: "int", Value: count}, true
	case "std.os.exit":
		code := 0
		if len(operands) >= 1 {
			if val, err := toInt(operandValue(fr, operands[0])); err == nil {
				code = val
			}
		}
		panic(exitSignal{code: code})
	case "std.os.getenv":
		if len(operands) == 1 {
			name, err := toString(operandValue(fr, operands[0]))
			if err != nil {
				return Result{Type: "string", Value: ""}, true
			}
			return Result{Type: "string", Value: os.Getenv(name)}, true
		}
		return Result{Type: "string", Value: ""}, true
	case "std.os.setenv":
		if len(operands) == 2 {
			name, err1 := toString(operandValue(fr, operands[0]))
			value, err2 := toString(operandValue(fr, operands[1]))
			if err1 == nil && err2 == nil {
				return Result{Type: "bool", Value: os.Setenv(name, value) == nil}, true
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.os.unsetenv":
		if len(operands) == 1 {
			name, err := toString(operandValue(fr, operands[0]))
			if err == nil {
				return Result{Type: "bool", Value: os.Unsetenv(name) == nil}, true
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.os.getpid":
		return Result{Type: "int", Value: os.Getpid()}, true
	case "std.os.getppid":
		return Result{Type: "int", Value: os.Getppid()}, true
	case "std.os.getcwd":
		cwd, err := os.Getwd()
		if err != nil {
			return Result{Type: "string", Value: ""}, true
		}
		return Result{Type: "string", Value: cwd}, true
	case "std.os.chdir":
		if len(operands) == 1 {
			path, err := toString(operandValue(fr, operands[0]))
			if err == nil {
				return Result{Type: "bool", Value: os.Chdir(path) == nil}, true
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.os.mkdir":
		if len(operands) == 1 {
			path, err := toString(operandValue(fr, operands[0]))
			if err == nil {
				if path == "" {
					return Result{Type: "bool", Value: false}, true
				}
				if err := os.MkdirAll(path, 0o755); err == nil {
					return Result{Type: "bool", Value: true}, true
				}
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.os.rmdir":
		if len(operands) == 1 {
			path, err := toString(operandValue(fr, operands[0]))
			if err == nil {
				if path == "" {
					return Result{Type: "bool", Value: false}, true
				}
				return Result{Type: "bool", Value: os.Remove(path) == nil}, true
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.os.exists":
		if len(operands) == 1 {
			path, err := toString(operandValue(fr, operands[0]))
			if err == nil {
				exists, _ := vmPathExists(path)
				return Result{Type: "bool", Value: exists}, true
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.os.is_file":
		if len(operands) == 1 {
			path, err := toString(operandValue(fr, operands[0]))
			if err == nil {
				isFile, _ := vmIsFile(path)
				return Result{Type: "bool", Value: isFile}, true
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.os.is_dir":
		if len(operands) == 1 {
			path, err := toString(operandValue(fr, operands[0]))
			if err == nil {
				isDir, _ := vmIsDir(path)
				return Result{Type: "bool", Value: isDir}, true
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.os.remove":
		if len(operands) == 1 {
			path, err := toString(operandValue(fr, operands[0]))
			if err == nil {
				return Result{Type: "bool", Value: os.Remove(path) == nil}, true
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.os.rename":
		if len(operands) == 2 {
			src, err1 := toString(operandValue(fr, operands[0]))
			dst, err2 := toString(operandValue(fr, operands[1]))
			if err1 == nil && err2 == nil {
				return Result{Type: "bool", Value: os.Rename(src, dst) == nil}, true
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.os.copy":
		if len(operands) == 2 {
			src, err1 := toString(operandValue(fr, operands[0]))
			dst, err2 := toString(operandValue(fr, operands[1]))
			if err1 == nil && err2 == nil {
				return Result{Type: "bool", Value: vmCopyFile(src, dst) == nil}, true
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.os.read_file":
		if len(operands) == 1 {
			path, err := toString(operandValue(fr, operands[0]))
			if err == nil {
				data, readErr := os.ReadFile(path)
				if readErr != nil {
					return Result{Type: "string", Value: ""}, true
				}
				return Result{Type: "string", Value: string(data)}, true
			}
		}
		return Result{Type: "string", Value: ""}, true
	case "std.os.write_file":
		if len(operands) == 2 {
			path, err1 := toString(operandValue(fr, operands[0]))
			content, err2 := toString(operandValue(fr, operands[1]))
			if err1 == nil && err2 == nil {
				return Result{Type: "bool", Value: os.WriteFile(path, []byte(content), 0o644) == nil}, true
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.os.append_file":
		if len(operands) == 2 {
			path, err1 := toString(operandValue(fr, operands[0]))
			content, err2 := toString(operandValue(fr, operands[1]))
			if err1 == nil && err2 == nil {
				f, openErr := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
				if openErr != nil {
					return Result{Type: "bool", Value: false}, true
				}
				_, writeErr := io.WriteString(f, content)
				closeErr := f.Close()
				return Result{Type: "bool", Value: writeErr == nil && closeErr == nil}, true
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.os.read_file_async":
		// Async version - execute in goroutine and return Promise
		if len(operands) == 1 {
			path, err := toString(operandValue(fr, operands[0]))
			if err == nil {
				promiseID := newPromise()
				go func() {
					data, readErr := os.ReadFile(path)
					if readErr != nil {
						rejectPromise(promiseID, readErr)
					} else {
						resolvePromise(promiseID, Result{Type: "string", Value: string(data)})
					}
				}()
				return Result{Type: "Promise", Value: promiseID}, true
			}
		}
		// Return rejected promise on error
		promiseID := newPromise()
		rejectPromise(promiseID, fmt.Errorf("invalid arguments"))
		return Result{Type: "Promise", Value: promiseID}, true
	case "std.os.write_file_async":
		// Async version - execute in goroutine and return Promise
		if len(operands) == 2 {
			path, err1 := toString(operandValue(fr, operands[0]))
			content, err2 := toString(operandValue(fr, operands[1]))
			if err1 == nil && err2 == nil {
				promiseID := newPromise()
				go func() {
					writeErr := os.WriteFile(path, []byte(content), 0o644)
					if writeErr != nil {
						rejectPromise(promiseID, writeErr)
					} else {
						resolvePromise(promiseID, Result{Type: "bool", Value: true})
					}
				}()
				return Result{Type: "Promise", Value: promiseID}, true
			}
		}
		// Return rejected promise on error
		promiseID := newPromise()
		rejectPromise(promiseID, fmt.Errorf("invalid arguments"))
		return Result{Type: "Promise", Value: promiseID}, true
	case "std.os.append_file_async":
		// Async version - execute in goroutine and return Promise
		if len(operands) == 2 {
			path, err1 := toString(operandValue(fr, operands[0]))
			content, err2 := toString(operandValue(fr, operands[1]))
			if err1 == nil && err2 == nil {
				promiseID := newPromise()
				go func() {
					f, openErr := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
					if openErr != nil {
						rejectPromise(promiseID, openErr)
						return
					}
					_, writeErr := io.WriteString(f, content)
					closeErr := f.Close()
					if writeErr != nil || closeErr != nil {
						rejectPromise(promiseID, fmt.Errorf("write error: %v, close error: %v", writeErr, closeErr))
					} else {
						resolvePromise(promiseID, Result{Type: "bool", Value: true})
					}
				}()
				return Result{Type: "Promise", Value: promiseID}, true
			}
		}
		// Return rejected promise on error
		promiseID := newPromise()
		rejectPromise(promiseID, fmt.Errorf("invalid arguments"))
		return Result{Type: "Promise", Value: promiseID}, true
	case "std.file.read":
		if len(operands) == 3 {
			handle, errHandle := toInt(operandValue(fr, operands[0]))
			// buffer operand ignored in VM; present for parity
			_ = operandValue(fr, operands[1])
			size, errSize := toInt(operandValue(fr, operands[2]))
			if errHandle == nil && errSize == nil {
				read, readErr := vmFileRead(handle, size)
				if readErr != nil {
					return Result{Type: "int", Value: -1}, true
				}
				return Result{Type: "int", Value: read}, true
			}
		}
		return Result{Type: "int", Value: -1}, true
	case "std.file.seek":
		if len(operands) == 3 {
			handle, errHandle := toInt(operandValue(fr, operands[0]))
			offset, errOffset := toInt(operandValue(fr, operands[1]))
			whence, errWhence := toInt(operandValue(fr, operands[2]))
			if errHandle == nil && errOffset == nil && errWhence == nil {
				result, seekErr := vmFileSeek(handle, offset, whence)
				if seekErr != nil {
					return Result{Type: "int", Value: -1}, true
				}
				return Result{Type: "int", Value: result}, true
			}
		}
		return Result{Type: "int", Value: -1}, true
	case "std.file.tell":
		if len(operands) == 1 {
			handle, err := toInt(operandValue(fr, operands[0]))
			if err == nil {
				pos, tellErr := vmFileTell(handle)
				if tellErr != nil {
					return Result{Type: "int", Value: -1}, true
				}
				return Result{Type: "int", Value: pos}, true
			}
		}
		return Result{Type: "int", Value: -1}, true
	case "std.network.ip_parse":
		if len(operands) == 1 {
			if ipStr, err := toString(operandValue(fr, operands[0])); err == nil {
				return Result{Type: "std.network.IPAddress", Value: buildIPAddressStruct(ipStr)}, true
			}
		}
		return Result{Type: "std.network.IPAddress", Value: buildIPAddressStruct("")}, true
	case "std.network.ip_is_valid":
		if len(operands) == 1 {
			if ipStr, err := toString(operandValue(fr, operands[0])); err == nil {
				return Result{Type: "bool", Value: net.ParseIP(ipStr) != nil}, true
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.network.ip_is_private":
		if len(operands) == 1 {
			if ipStr, ok := ipValueToString(operandValue(fr, operands[0])); ok {
				if ip := net.ParseIP(ipStr); ip != nil {
					return Result{Type: "bool", Value: ip.IsPrivate()}, true
				}
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.network.ip_is_loopback":
		if len(operands) == 1 {
			if ipStr, ok := ipValueToString(operandValue(fr, operands[0])); ok {
				if ip := net.ParseIP(ipStr); ip != nil {
					return Result{Type: "bool", Value: ip.IsLoopback()}, true
				}
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.network.ip_to_string":
		if len(operands) == 1 {
			if ipStr, ok := ipValueToString(operandValue(fr, operands[0])); ok {
				return Result{Type: "string", Value: ipStr}, true
			}
		}
		return Result{Type: "string", Value: ""}, true
	case "std.network.url_parse":
		if len(operands) == 1 {
			if urlStr, err := toString(operandValue(fr, operands[0])); err == nil {
				if parsed, urlErr := urlpkg.Parse(urlStr); urlErr == nil {
					return Result{Type: "std.network.URL", Value: buildURLStruct(parsed)}, true
				}
			}
		}
		return Result{Type: "std.network.URL", Value: buildURLStruct(nil)}, true
	case "std.network.url_to_string":
		if len(operands) == 1 {
			val := operandValue(fr, operands[0])
			if val.Type == "string" {
				return val, true
			}
			if urlStr, ok := urlFromStruct(val); ok {
				return Result{Type: "string", Value: urlStr}, true
			}
		}
		return Result{Type: "string", Value: ""}, true
	case "std.network.url_is_valid":
		if len(operands) == 1 {
			if urlStr, err := toString(operandValue(fr, operands[0])); err == nil {
				if parsed, parseErr := urlpkg.Parse(urlStr); parseErr == nil && parsed.Scheme != "" && parsed.Host != "" {
					return Result{Type: "bool", Value: true}, true
				}
			}
		}
		return Result{Type: "bool", Value: false}, true
	case "std.network.dns_lookup":
		return Result{Type: "array<std.network.IPAddress>", Value: []map[string]interface{}{}}, true
	case "std.network.dns_reverse_lookup":
		return Result{Type: "string", Value: ""}, true
	case "std.network.http_get":
		return Result{Type: "std.network.HTTPResponse", Value: buildHTTPPlaceholderResponse()}, true
	case "std.network.http_post":
		return Result{Type: "std.network.HTTPResponse", Value: buildHTTPPlaceholderResponse()}, true
	case "std.network.http_put":
		return Result{Type: "std.network.HTTPResponse", Value: buildHTTPPlaceholderResponse()}, true
	case "std.network.http_delete":
		return Result{Type: "std.network.HTTPResponse", Value: buildHTTPPlaceholderResponse()}, true
	}

	return Result{}, false
}

func operandValue(fr *frame, op mir.Operand) Result {
	switch op.Kind {
	case mir.OperandValue:
		return fr.get(op.Value)
	case mir.OperandLiteral:
		res, err := literalResult(op)
		if err != nil {
			return Result{Type: op.Type, Value: nil}
		}
		return res
	default:
		return Result{Type: "<unknown>", Value: nil}
	}
}

func literalResult(op mir.Operand) (Result, error) {
	typ := op.Type
	if typ == "" {
		typ = inferLiteralType(op.Literal)
	}
	switch typ {
	case "int", "long", "byte":
		// Handle hex and binary literals
		convertedLiteral := convertLiteralToDecimal(op.Literal)
		v, err := strconv.Atoi(convertedLiteral)
		if err != nil {
			return Result{}, fmt.Errorf("invalid int literal %q", op.Literal)
		}
		return Result{Type: typ, Value: WrapInt(typ, v)}, nil
	case "float", "double":
		v, err := strconv.ParseFloat(op.Literal, 64)
		if err != nil {
			return Result{}, fmt.Errorf("invalid float literal %q", op.Literal)
		}
		return Result{Type: typ, Value: v}, nil
	case "bool":
		// Handle boolean literals properly
		if op.Literal == "true" {
			return Result{Type: typ, Value: true}, nil
		} else if op.Literal == "false" {
			return Result{Type: typ, Value: false}, nil
		}
		return Result{}, fmt.Errorf("invalid bool literal %q", op.Literal)
	case "char":
		// A char is a Unicode code point (see docs/spec/semantics.md).
		return Result{Type: typ, Value: charLiteralValue(op.Literal)}, nil
	case "string":
		return Result{Type: typ, Value: decodeStringLiteral(op.Literal)}, nil
	case "null":
		return Result{Type: typ, Value: nil}, nil
	default:
		return Result{Type: typ, Value: nil}, nil
	}
}

func inferLiteralType(lit string) string {
	if lit == "true" || lit == "false" {
		return "bool"
	}
	if lit == "null" {
		return "null"
	}
	if _, err := strconv.Atoi(lit); err == nil {
		return "int"
	}
	if strings.HasPrefix(lit, "\"") && strings.HasSuffix(lit, "\"") {
		return "string"
	}
	return "<unknown>"
}

// convertLiteralToDecimal converts hex and binary literals to decimal
func convertLiteralToDecimal(literal string) string {
	if strings.HasPrefix(literal, "0x") || strings.HasPrefix(literal, "0X") {
		// Hex literal - convert to decimal
		hexStr := literal[2:]
		// Remove underscores
		hexStr = strings.ReplaceAll(hexStr, "_", "")
		// Convert to int64 and back to string
		if val, err := strconv.ParseInt(hexStr, 16, 64); err == nil {
			return strconv.FormatInt(val, 10)
		}
	} else if strings.HasPrefix(literal, "0b") || strings.HasPrefix(literal, "0B") {
		// Binary literal - convert to decimal
		binaryStr := literal[2:]
		// Remove underscores
		binaryStr = strings.ReplaceAll(binaryStr, "_", "")
		// Convert to int64 and back to string
		if val, err := strconv.ParseInt(binaryStr, 2, 64); err == nil {
			return strconv.FormatInt(val, 10)
		}
	}
	// Return as-is for regular decimal literals
	return literal
}

func toInt(value Result) (int, error) {
	switch v := value.Value.(type) {
	case int:
		return v, nil
	case bool:
		if v {
			return 1, nil
		}
		return 0, nil
	case nil:
		return 0, fmt.Errorf("vm: expected int, got nil")
	default:
		return 0, fmt.Errorf("vm: expected int value, got %T", v)
	}
}

func toBool(value Result) (bool, error) {
	switch v := value.Value.(type) {
	case bool:
		return v, nil
	case int:
		return v != 0, nil
	default:
		return false, fmt.Errorf("vm: expected bool value, got %T", v)
	}
}

func toFloat(value Result) (float64, error) {
	switch v := value.Value.(type) {
	case float64:
		return v, nil
	case int:
		return float64(v), nil
	case bool:
		if v {
			return 1.0, nil
		}
		return 0.0, nil
	case nil:
		return 0, fmt.Errorf("vm: expected float, got nil")
	default:
		return 0, fmt.Errorf("vm: expected float value, got %T", v)
	}
}

func toString(value Result) (string, error) {
	if c, ok := value.Value.(int); ok && value.Type == "char" {
		return string(rune(c)), nil
	}
	switch v := value.Value.(type) {
	case string:
		return v, nil
	case int:
		return fmt.Sprintf("%d", v), nil
	case int32:
		return fmt.Sprintf("%d", v), nil
	case int64:
		return fmt.Sprintf("%d", v), nil
	case float32:
		return FormatFloat(float64(v)), nil
	case float64:
		return FormatFloat(v), nil
	case bool:
		if v {
			return "true", nil
		}
		return "false", nil
	default:
		return "", fmt.Errorf("vm: cannot convert %T to string", v)
	}
}

func chooseType(preferred, fallback string) string {
	if preferred != "" && preferred != inferTypePlaceholder {
		return preferred
	}
	if fallback != "" && fallback != inferTypePlaceholder {
		return fallback
	}
	return "int"
}

// execMalloc handles dynamic memory allocation
func execMalloc(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 1 {
		return Result{}, fmt.Errorf("malloc: expected 1 operand (size), got %d", len(inst.Operands))
	}

	size := operandValue(fr, inst.Operands[0])
	sizeVal, err := toInt(size)
	if err != nil {
		return Result{}, fmt.Errorf("malloc: size must be int, got %s", size.Type)
	}

	if sizeVal <= 0 {
		return Result{}, fmt.Errorf("malloc: size must be positive, got %d", sizeVal)
	}

	// In the VM, we simulate memory allocation by creating a byte slice
	// In a real implementation, this would allocate actual memory
	allocatedMemory := make([]byte, sizeVal)

	// Return a pointer-like value (in VM, we use the slice directly)
	return Result{Type: "ptr", Value: allocatedMemory}, nil
}

// execFree handles dynamic memory deallocation
func execFree(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 1 {
		return Result{}, fmt.Errorf("free: expected 1 operand (pointer), got %d", len(inst.Operands))
	}

	_ = operandValue(fr, inst.Operands[0]) // ptr - not used in VM simulation

	// In the VM, we simulate memory deallocation
	// In a real implementation, this would free actual memory
	// For now, we just return void
	return Result{Type: "void", Value: nil}, nil
}

// execRealloc handles dynamic memory reallocation
func execRealloc(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 2 {
		return Result{}, fmt.Errorf("realloc: expected 2 operands (pointer, new_size), got %d", len(inst.Operands))
	}

	ptr := operandValue(fr, inst.Operands[0])
	newSize := operandValue(fr, inst.Operands[1])

	newSizeVal, err := toInt(newSize)
	if err != nil {
		return Result{}, fmt.Errorf("realloc: new_size must be int, got %s", newSize.Type)
	}

	if newSizeVal <= 0 {
		return Result{}, fmt.Errorf("realloc: new_size must be positive, got %d", newSizeVal)
	}

	// In the VM, we simulate memory reallocation by creating a new slice
	// In a real implementation, this would reallocate actual memory
	newMemory := make([]byte, newSizeVal)

	// Copy old data if the pointer is valid
	if ptr.Value != nil {
		if oldMemory, ok := ptr.Value.([]byte); ok {
			copySize := newSizeVal
			if len(oldMemory) < copySize {
				copySize = len(oldMemory)
			}
			copy(newMemory, oldMemory[:copySize])
		}
	}

	return Result{Type: "ptr", Value: newMemory}, nil
}

// execFileOpen handles file opening
func execFileOpen(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 2 {
		return Result{}, fmt.Errorf("file.open: expected 2 operands (filename, mode), got %d", len(inst.Operands))
	}

	name, err1 := toString(operandValue(fr, inst.Operands[0]))
	mode, err2 := toString(operandValue(fr, inst.Operands[1]))
	if err1 != nil || err2 != nil {
		return Result{}, fmt.Errorf("file.open: filename and mode must be strings")
	}
	handle, err := vmFileOpen(name, mode)
	if err != nil {
		return Result{Type: "int", Value: -1}, nil
	}
	return Result{Type: "int", Value: handle}, nil
}

// execFileClose handles file closing
func execFileClose(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 1 {
		return Result{}, fmt.Errorf("file.close: expected 1 operand (file_handle), got %d", len(inst.Operands))
	}

	fileHandle, err := toInt(operandValue(fr, inst.Operands[0]))
	if err != nil {
		return Result{}, fmt.Errorf("file.close: file_handle must be int")
	}
	if err := vmFileClose(fileHandle); err != nil {
		return Result{Type: "int", Value: -1}, nil
	}
	return Result{Type: "int", Value: 0}, nil
}

// execFileRead handles file reading
func execFileRead(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 3 {
		return Result{}, fmt.Errorf("file.read: expected 3 operands (file_handle, buffer, size), got %d", len(inst.Operands))
	}

	fileHandle, err := toInt(operandValue(fr, inst.Operands[0]))
	if err != nil {
		return Result{}, fmt.Errorf("file.read: file_handle must be int")
	}
	_ = operandValue(fr, inst.Operands[1])
	size, errSize := toInt(operandValue(fr, inst.Operands[2]))
	if errSize != nil {
		return Result{}, fmt.Errorf("file.read: size must be int")
	}
	read, readErr := vmFileRead(fileHandle, size)
	if readErr != nil {
		return Result{Type: "int", Value: -1}, nil
	}
	return Result{Type: "int", Value: read}, nil
}

// execFileWrite handles file writing
func execFileWrite(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 3 {
		return Result{}, fmt.Errorf("file.write: expected 3 operands (file_handle, buffer, size), got %d", len(inst.Operands))
	}

	fileHandle, err := toInt(operandValue(fr, inst.Operands[0]))
	if err != nil {
		return Result{}, fmt.Errorf("file.write: file_handle must be int")
	}
	data, errData := toString(operandValue(fr, inst.Operands[1]))
	if errData != nil {
		return Result{}, fmt.Errorf("file.write: buffer must be string")
	}
	size, errSize := toInt(operandValue(fr, inst.Operands[2]))
	if errSize != nil {
		return Result{}, fmt.Errorf("file.write: size must be int")
	}
	written, writeErr := vmFileWrite(fileHandle, data, size)
	if writeErr != nil {
		return Result{Type: "int", Value: -1}, nil
	}
	return Result{Type: "int", Value: written}, nil
}

// execFileSeek handles file seeking
func execFileSeek(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 3 {
		return Result{}, fmt.Errorf("file.seek: expected 3 operands (file_handle, offset, whence), got %d", len(inst.Operands))
	}

	fileHandle, err := toInt(operandValue(fr, inst.Operands[0]))
	if err != nil {
		return Result{}, fmt.Errorf("file.seek: file_handle must be int")
	}
	offset, errOff := toInt(operandValue(fr, inst.Operands[1]))
	if errOff != nil {
		return Result{}, fmt.Errorf("file.seek: offset must be int")
	}
	whence, errWhence := toInt(operandValue(fr, inst.Operands[2]))
	if errWhence != nil {
		return Result{}, fmt.Errorf("file.seek: whence must be int")
	}
	result, seekErr := vmFileSeek(fileHandle, offset, whence)
	if seekErr != nil {
		return Result{Type: "int", Value: -1}, nil
	}
	return Result{Type: "int", Value: result}, nil
}

// execFileTell handles file position querying
func execFileTell(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 1 {
		return Result{}, fmt.Errorf("file.tell: expected 1 operand (file_handle), got %d", len(inst.Operands))
	}

	fileHandle, err := toInt(operandValue(fr, inst.Operands[0]))
	if err != nil {
		return Result{}, fmt.Errorf("file.tell: file_handle must be int")
	}
	pos, tellErr := vmFileTell(fileHandle)
	if tellErr != nil {
		return Result{Type: "int", Value: -1}, nil
	}
	return Result{Type: "int", Value: pos}, nil
}

// execFileExists handles file existence checking
func execFileExists(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 1 {
		return Result{}, fmt.Errorf("file.exists: expected 1 operand (filename), got %d", len(inst.Operands))
	}

	filename, err := toString(operandValue(fr, inst.Operands[0]))
	if err != nil {
		return Result{}, fmt.Errorf("file.exists: filename must be string")
	}
	exists, existsErr := vmFileExists(filename)
	if existsErr != nil {
		return Result{Type: "bool", Value: false}, nil
	}
	return Result{Type: "bool", Value: exists}, nil
}

// execFileSize handles file size querying
func execFileSize(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 1 {
		return Result{}, fmt.Errorf("file.size: expected 1 operand (filename), got %d", len(inst.Operands))
	}

	filename, err := toString(operandValue(fr, inst.Operands[0]))
	if err != nil {
		return Result{}, fmt.Errorf("file.size: filename must be string")
	}
	statSize, sizeErr := vmFileSize(filename)
	if sizeErr != nil {
		return Result{Type: "int", Value: -1}, nil
	}
	return Result{Type: "int", Value: statSize}, nil
}

// execTestStart handles test start
func execTestStart(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 1 {
		return Result{}, fmt.Errorf("test.start: expected 1 operand (test_name), got %d", len(inst.Operands))
	}

	testName := operandValue(fr, inst.Operands[0])
	if testName.Type != "string" {
		return Result{}, fmt.Errorf("test.start: test_name must be string")
	}

	// In the VM, we simulate test start
	fmt.Printf("Running test: %s\n", testName.Value)
	return Result{Type: "void", Value: nil}, nil
}

// execTestEnd handles test end
func execTestEnd(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 2 {
		return Result{}, fmt.Errorf("test.end: expected 2 operands (test_name, passed), got %d", len(inst.Operands))
	}

	testName := operandValue(fr, inst.Operands[0])
	passed := operandValue(fr, inst.Operands[1])

	if testName.Type != "string" || passed.Type != "bool" {
		return Result{}, fmt.Errorf("test.end: test_name must be string, passed must be bool")
	}

	// In the VM, we simulate test end
	passedVal, _ := toBool(passed)
	if passedVal {
		fmt.Printf("✓ %s PASSED\n", testName.Value)
	} else {
		fmt.Printf("✗ %s FAILED\n", testName.Value)
	}
	return Result{Type: "void", Value: nil}, nil
}

// execAssert handles basic assertion
func execAssert(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 2 {
		return Result{}, fmt.Errorf("assert: expected 2 operands (condition, message), got %d", len(inst.Operands))
	}

	condition := operandValue(fr, inst.Operands[0])
	message := operandValue(fr, inst.Operands[1])

	if condition.Type != "bool" || message.Type != "string" {
		return Result{}, fmt.Errorf("assert: condition must be bool, message must be string")
	}

	conditionVal, _ := toBool(condition)
	if !conditionVal {
		fmt.Printf("  ASSERTION FAILED: %s\n", message.Value)
		return Result{Type: "void", Value: nil}, fmt.Errorf("assertion failed: %s", message.Value)
	}

	return Result{Type: "void", Value: nil}, nil
}

// execAssertEq handles equality assertion
func execAssertEq(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 3 {
		return Result{}, fmt.Errorf("assert.eq: expected 3 operands (expected, actual, message), got %d", len(inst.Operands))
	}

	expected := operandValue(fr, inst.Operands[0])
	actual := operandValue(fr, inst.Operands[1])
	message := operandValue(fr, inst.Operands[2])

	if message.Type != "string" {
		return Result{}, fmt.Errorf("assert.eq: message must be string")
	}

	// Check if values are equal based on their types
	var equal bool
	if expected.Type == actual.Type {
		switch expected.Type {
		case "int":
			expectedVal, _ := toInt(expected)
			actualVal, _ := toInt(actual)
			equal = expectedVal == actualVal
		case "string":
			expectedStr, _ := toString(expected)
			actualStr, _ := toString(actual)
			equal = expectedStr == actualStr
		case "bool":
			expectedBool, _ := toBool(expected)
			actualBool, _ := toBool(actual)
			equal = expectedBool == actualBool
		case "float", "double":
			expectedFloat, _ := toFloat(expected)
			actualFloat, _ := toFloat(actual)
			equal = expectedFloat == actualFloat
		default:
			equal = expected.Value == actual.Value
		}
	}

	if !equal {
		fmt.Printf("  ASSERTION FAILED: %s (expected: %v, actual: %v)\n", message.Value, expected.Value, actual.Value)
		return Result{Type: "void", Value: nil}, fmt.Errorf("assertion failed: %s", message.Value)
	}

	return Result{Type: "void", Value: nil}, nil
}

// execAssertTrue handles true assertion
func execAssertTrue(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 2 {
		return Result{}, fmt.Errorf("assert.true: expected 2 operands (condition, message), got %d", len(inst.Operands))
	}

	condition := operandValue(fr, inst.Operands[0])
	message := operandValue(fr, inst.Operands[1])

	if condition.Type != "bool" || message.Type != "string" {
		return Result{}, fmt.Errorf("assert.true: condition must be bool, message must be string")
	}

	conditionVal, _ := toBool(condition)
	if !conditionVal {
		fmt.Printf("  ASSERTION FAILED: %s (expected: true, actual: false)\n", message.Value)
		return Result{Type: "void", Value: nil}, fmt.Errorf("assertion failed: %s", message.Value)
	}

	return Result{Type: "void", Value: nil}, nil
}

// execAssertFalse handles false assertion
func execAssertFalse(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 2 {
		return Result{}, fmt.Errorf("assert.false: expected 2 operands (condition, message), got %d", len(inst.Operands))
	}

	condition := operandValue(fr, inst.Operands[0])
	message := operandValue(fr, inst.Operands[1])

	if condition.Type != "bool" || message.Type != "string" {
		return Result{}, fmt.Errorf("assert.false: condition must be bool, message must be string")
	}

	conditionVal, _ := toBool(condition)
	if conditionVal {
		fmt.Printf("  ASSERTION FAILED: %s (expected: false, actual: true)\n", message.Value)
		return Result{Type: "void", Value: nil}, fmt.Errorf("assertion failed: %s", message.Value)
	}

	return Result{Type: "void", Value: nil}, nil
}

// execFuncRef handles function reference (getting a function pointer)
func execFuncRef(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) < 1 {
		return Result{}, fmt.Errorf("func.ref: expected at least 1 operand")
	}

	funcName := inst.Operands[0].Literal

	// Store the function name as the value
	// The type will be the function type from the instruction
	return Result{Type: inst.Type, Value: funcName}, nil
}

// execFuncAssign handles function assignment
func execFuncAssign(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) < 1 {
		return Result{}, fmt.Errorf("func.assign: expected at least 1 operand")
	}

	funcValue := operandValue(fr, inst.Operands[0])
	return funcValue, nil
}

// execFuncCall handles function call through function pointer or closure
func execFuncCall(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) < 1 {
		return Result{}, fmt.Errorf("func.call: expected at least 1 operand")
	}

	funcValue := operandValue(fr, inst.Operands[0])

	// Check if this is a closure or a simple function reference
	if closure, ok := funcValue.Value.(map[string]interface{}); ok {
		// This is a closure - extract the function name and captured variables
		funcName, ok := closure["function"].(string)
		if !ok {
			return Result{}, fmt.Errorf("func.call: closure function name is not a string")
		}

		// Get the function from the map
		fn, exists := funcs[funcName]
		if !exists {
			return Result{}, fmt.Errorf("func.call: function %q not found", funcName)
		}

		// Prepare arguments: first the lambda parameters, then the captured variables
		args := make([]Result, len(inst.Operands)-1)
		for i, op := range inst.Operands[1:] {
			args[i] = operandValue(fr, op)
		}

		// Add captured variables as additional arguments
		if captured, ok := closure["captured"].(map[string]interface{}); ok {
			for _, capturedValue := range captured {
				args = append(args, Result{Type: "int", Value: capturedValue}) // Default to int type
			}
		}

		// Call the function with all arguments
		return fr.m.execFunction(fn, args, fr.st)
	} else {
		// This is a simple function reference
		funcName, ok := funcValue.Value.(string)
		if !ok {
			return Result{}, fmt.Errorf("func.call: function value is not a string or closure")
		}

		// Get the function from the map
		fn, exists := funcs[funcName]
		if !exists {
			return Result{}, fmt.Errorf("func.call: function %q not found", funcName)
		}

		// Prepare arguments
		args := make([]Result, len(inst.Operands)-1)
		for i, op := range inst.Operands[1:] {
			args[i] = operandValue(fr, op)
		}

		// Call the function
		return fr.m.execFunction(fn, args, fr.st)
	}
}

// execClosureCreate handles closure creation
func execClosureCreate(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) < 1 {
		return Result{}, fmt.Errorf("closure.create: expected at least 1 operand")
	}

	funcName := inst.Operands[0].Literal

	// Create a closure structure
	closure := map[string]interface{}{
		"function": funcName,
		"captured": make(map[string]interface{}),
	}

	return Result{Type: inst.Type, Value: closure}, nil
}

// execClosureCapture handles capturing variables in a closure
func execClosureCapture(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) < 3 {
		return Result{}, fmt.Errorf("closure.capture: expected at least 3 operands")
	}

	closureValue := operandValue(fr, inst.Operands[0])
	varName := inst.Operands[1].Literal
	varValue := operandValue(fr, inst.Operands[2])

	// Get the closure map
	closure, ok := closureValue.Value.(map[string]interface{})
	if !ok {
		return Result{}, fmt.Errorf("closure.capture: closure value is not a map")
	}

	// Get the captured variables map
	captured, ok := closure["captured"].(map[string]interface{})
	if !ok {
		return Result{}, fmt.Errorf("closure.capture: captured variables is not a map")
	}

	// Store the captured variable
	captured[varName] = varValue.Value

	return Result{Type: "void", Value: nil}, nil
}

// execClosureBind handles binding a closure to create a function reference
func execClosureBind(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) < 1 {
		return Result{}, fmt.Errorf("closure.bind: expected at least 1 operand")
	}

	closureValue := operandValue(fr, inst.Operands[0])

	// Return the closure as a function reference
	// The closure contains both the function name and captured variables
	return Result{Type: inst.Type, Value: closureValue.Value}, nil
}

// execBitwise handles bitwise operations
func execBitwise(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) < 2 {
		return Result{}, fmt.Errorf("bitwise operation: expected at least 2 operands")
	}

	left := operandValue(fr, inst.Operands[0])
	right := operandValue(fr, inst.Operands[1])

	// Convert operands to integers
	li, err := toInt(left)
	if err != nil {
		return Result{}, fmt.Errorf("bitwise operation: left operand must be int, got %s", left.Type)
	}
	ri, err := toInt(right)
	if err != nil {
		return Result{}, fmt.Errorf("bitwise operation: right operand must be int, got %s", right.Type)
	}

	resType := chooseType(inst.Type, left.Type)
	var res int
	switch inst.Op {
	case "bitand":
		res = li & ri
	case "bitor":
		res = li | ri
	case "bitxor":
		res = li ^ ri
	case "lshift":
		res = li << (ri & shiftMask(resType))
	case "rshift":
		// Operands are already sign-/zero-extended, so this is arithmetic for
		// signed types and logical for byte.
		res = li >> (ri & shiftMask(resType))
	default:
		return Result{}, fmt.Errorf("unsupported bitwise operation %q", inst.Op)
	}

	return Result{Type: resType, Value: WrapInt(resType, res)}, nil
}

// execCast handles type casting
func execCast(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) < 1 {
		return Result{}, fmt.Errorf("cast: expected at least 1 operand")
	}

	operand := operandValue(fr, inst.Operands[0])
	targetType := inst.Type

	// Handle type conversions
	switch targetType {
	case "int", "long", "byte":
		if operand.Type == "float" || operand.Type == "double" {
			f, err := toFloat(operand)
			if err != nil {
				return Result{}, err
			}
			return Result{Type: targetType, Value: FloatToInt(targetType, f)}, nil
		} else if operand.Type == "bool" {
			b, err := toBool(operand)
			if err != nil {
				return Result{}, err
			}
			if b {
				return Result{Type: targetType, Value: 1}, nil
			}
			return Result{Type: targetType, Value: 0}, nil
		} else if operand.Type == "string" {
			// String to int conversion
			s, err := toString(operand)
			if err != nil {
				return Result{}, err
			}
			if val, err := strconv.Atoi(s); err == nil {
				return Result{Type: targetType, Value: WrapInt(targetType, val)}, nil
			}
			return Result{}, fmt.Errorf("cast: cannot convert string %q to %s", s, targetType)
		}
		if v, ok := operand.Value.(int); ok {
			return Result{Type: targetType, Value: WrapInt(targetType, v)}, nil
		}
		return Result{Type: targetType, Value: operand.Value}, nil

	case "float", "double":
		if bits, _ := intWidth(operand.Type); bits != 0 {
			i, err := toInt(operand)
			if err != nil {
				return Result{}, err
			}
			return Result{Type: "float", Value: float64(i)}, nil
		} else if operand.Type == "bool" {
			b, err := toBool(operand)
			if err != nil {
				return Result{}, err
			}
			if b {
				return Result{Type: "float", Value: 1.0}, nil
			}
			return Result{Type: "float", Value: 0.0}, nil
		} else if operand.Type == "string" {
			// String to float conversion
			s, err := toString(operand)
			if err != nil {
				return Result{}, err
			}
			if val, err := strconv.ParseFloat(s, 64); err == nil {
				return Result{Type: "float", Value: val}, nil
			}
			return Result{}, fmt.Errorf("cast: cannot convert string %q to float", s)
		}
		return Result{Type: "float", Value: operand.Value}, nil

	case "bool":
		if bits, _ := intWidth(operand.Type); bits != 0 {
			i, err := toInt(operand)
			if err != nil {
				return Result{}, err
			}
			return Result{Type: "bool", Value: i != 0}, nil
		} else if operand.Type == "float" || operand.Type == "double" {
			f, err := toFloat(operand)
			if err != nil {
				return Result{}, err
			}
			return Result{Type: "bool", Value: f != 0.0}, nil
		} else if operand.Type == "string" {
			s, err := toString(operand)
			if err != nil {
				return Result{}, err
			}
			return Result{Type: "bool", Value: s != ""}, nil
		}
		return Result{Type: "bool", Value: operand.Value}, nil

	case "string":
		s, err := toString(operand)
		if err != nil {
			return Result{}, err
		}
		return Result{Type: "string", Value: s}, nil

	default:
		// For other types, just return the operand with the new type. A
		// struct is copied: the builder emits identity casts exactly where a
		// struct value is duplicated (ADR-004 value semantics).
		return Result{Type: targetType, Value: copyValue(operand.Value)}, nil
	}
}

func handleLogIntrinsic(level string, operands []mir.Operand, fr *frame) (Result, bool) {
	message := buildLogMessage(operands, fr)
	logger := logging.Logger()
	switch level {
	case "debug":
		logger.DebugString(message)
	case "warn":
		logger.WarnString(message)
	case "error":
		logger.ErrorString(message)
	default:
		logger.InfoString(message)
	}
	return Result{Type: "void", Value: nil}, true
}

func buildLogMessage(operands []mir.Operand, fr *frame) string {
	if len(operands) == 0 {
		return ""
	}
	parts := make([]string, 0, len(operands))
	for _, op := range operands {
		val := operandValue(fr, op)
		str, err := toString(val)
		if err != nil {
			str = fmt.Sprint(val.Value)
		}
		parts = append(parts, str)
	}
	return strings.Join(parts, " ")
}

func vmFileOpen(filename, mode string) (int, error) {
	flags, perm, err := parseFileMode(mode)
	if err != nil {
		return -1, err
	}
	if perm == 0 {
		perm = 0o644
	}
	file, err := os.OpenFile(filename, flags, perm)
	if err != nil {
		return -1, err
	}
	fileHandleMu.Lock()
	handle := fileHandleCounter
	fileHandleCounter++
	fileHandleTable[handle] = file
	fileHandleMu.Unlock()
	return handle, nil
}

func vmFileClose(handle int) error {
	fileHandleMu.Lock()
	file := fileHandleTable[handle]
	if file != nil {
		delete(fileHandleTable, handle)
	}
	fileHandleMu.Unlock()
	if file == nil {
		return fmt.Errorf("invalid file handle %d", handle)
	}
	return file.Close()
}

func vmFileRead(handle int, size int) (int, error) {
	if size <= 0 {
		return 0, nil
	}
	file, err := getFileHandle(handle)
	if err != nil {
		return -1, err
	}
	buf := make([]byte, size)
	read, readErr := file.Read(buf)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return read, readErr
	}
	return read, nil
}

func vmFileWrite(handle int, data string, size int) (int, error) {
	file, err := getFileHandle(handle)
	if err != nil {
		return -1, err
	}
	if size < 0 {
		size = 0
	}
	if size > len(data) {
		size = len(data)
	}
	written, writeErr := file.Write([]byte(data)[:size])
	return written, writeErr
}

func vmFileSeek(handle int, offset int, whence int) (int, error) {
	file, err := getFileHandle(handle)
	if err != nil {
		return -1, err
	}
	var seekWhence int
	switch whence {
	case 0:
		seekWhence = io.SeekStart
	case 1:
		seekWhence = io.SeekCurrent
	case 2:
		seekWhence = io.SeekEnd
	default:
		return -1, fmt.Errorf("file.seek: invalid whence %d", whence)
	}
	if _, err := file.Seek(int64(offset), seekWhence); err != nil {
		return -1, err
	}
	return 0, nil
}

func vmFileTell(handle int) (int, error) {
	file, err := getFileHandle(handle)
	if err != nil {
		return -1, err
	}
	pos, err := file.Seek(0, io.SeekCurrent)
	if err != nil {
		return -1, err
	}
	return int(pos), nil
}

func vmFileExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

func vmFileSize(path string) (int, error) {
	info, err := os.Stat(path)
	if err != nil {
		return -1, err
	}
	return int(info.Size()), nil
}

func vmPathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

func vmIsFile(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return info.Mode().IsRegular(), nil
}

func vmIsDir(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return info.IsDir(), nil
}

func vmCopyFile(src, dst string) error {
	sourceFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sourceFile.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	destFile, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer destFile.Close()
	_, err = io.Copy(destFile, sourceFile)
	return err
}

func getFileHandle(handle int) (*os.File, error) {
	fileHandleMu.Lock()
	file := fileHandleTable[handle]
	fileHandleMu.Unlock()
	if file == nil {
		return nil, fmt.Errorf("invalid file handle %d", handle)
	}
	return file, nil
}

func parseFileMode(mode string) (int, os.FileMode, error) {
	m := strings.TrimSpace(mode)
	m = strings.ReplaceAll(m, "b", "")
	switch m {
	case "r":
		return os.O_RDONLY, 0, nil
	case "r+":
		return os.O_RDWR, 0, nil
	case "w":
		return os.O_WRONLY | os.O_CREATE | os.O_TRUNC, 0o644, nil
	case "w+":
		return os.O_RDWR | os.O_CREATE | os.O_TRUNC, 0o644, nil
	case "a":
		return os.O_APPEND | os.O_CREATE | os.O_WRONLY, 0o644, nil
	case "a+":
		return os.O_APPEND | os.O_CREATE | os.O_RDWR, 0o644, nil
	default:
		return 0, 0, fmt.Errorf("unsupported file mode %q", mode)
	}
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func buildIPAddressStruct(address string) map[string]interface{} {
	info := map[string]interface{}{
		"address": address,
		"is_ipv4": false,
		"is_ipv6": false,
	}
	if address == "" {
		return info
	}
	ip := net.ParseIP(address)
	if ip == nil {
		return info
	}
	if ip.To4() != nil {
		info["is_ipv4"] = true
	} else if ip.To16() != nil {
		info["is_ipv6"] = true
	}
	return info
}

func buildURLStruct(u *urlpkg.URL) map[string]interface{} {
	result := map[string]interface{}{
		"scheme":   "",
		"host":     "",
		"port":     0,
		"path":     "",
		"query":    "",
		"fragment": "",
	}
	if u == nil {
		return result
	}
	result["scheme"] = u.Scheme
	result["host"] = u.Hostname()
	if port := u.Port(); port != "" {
		if p, err := strconv.Atoi(port); err == nil {
			result["port"] = p
		}
	}
	result["path"] = u.EscapedPath()
	result["query"] = u.RawQuery
	result["fragment"] = u.Fragment
	return result
}

func urlFromStruct(val Result) (string, bool) {
	data, ok := val.Value.(map[string]interface{})
	if !ok {
		return "", false
	}
	scheme, _ := data["scheme"].(string)
	host, _ := data["host"].(string)
	var port int
	switch v := data["port"].(type) {
	case int:
		port = v
	case float64:
		port = int(v)
	}
	path, _ := data["path"].(string)
	query, _ := data["query"].(string)
	fragment, _ := data["fragment"].(string)
	if scheme == "" || host == "" {
		return "", false
	}
	assembled := &urlpkg.URL{
		Scheme:   scheme,
		Path:     path,
		RawQuery: strings.TrimPrefix(query, "?"),
		Fragment: strings.TrimPrefix(fragment, "#"),
	}
	if port > 0 {
		assembled.Host = fmt.Sprintf("%s:%d", host, port)
	} else {
		assembled.Host = host
	}
	return assembled.String(), true
}

func buildHTTPPlaceholderResponse() map[string]interface{} {
	return map[string]interface{}{
		"status_code": 501,
		"status_text": "Not Implemented",
		"headers":     map[string]string{},
		"body":        "",
	}
}

func ipValueToString(val Result) (string, bool) {
	if val.Type == "string" {
		if s, ok := val.Value.(string); ok {
			return s, true
		}
	}
	if m, ok := val.Value.(map[string]interface{}); ok {
		if address, ok := m["address"].(string); ok {
			return address, true
		}
	}
	return "", false
}

// toFloat64 converts an int or float Result to float64.
func toFloat64(r Result) (float64, bool) {
	switch v := r.Value.(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case int32:
		return float64(v), true
	}
	return 0, false
}

// Struct values (ADR-004 item 1). The VM represents a struct as a
// map[string]interface{} of field values; structs are values, so every place
// where a struct is copied in the language (binding copies inserted by the
// builder, assignment, argument passing, storing into or loading from a
// field or an array element) copies the map. Nested structs are copied
// recursively; arrays and maps inside a struct stay shared (they are
// reference values).
func copyValue(v interface{}) interface{} {
	m, ok := v.(map[string]interface{})
	if !ok {
		return v
	}
	c := make(map[string]interface{}, len(m))
	for k, fv := range m {
		c[k] = copyValue(fv)
	}
	return c
}

// copyResult returns r with its struct value (if any) copied.
func copyResult(r Result) Result {
	if _, ok := r.Value.(map[string]interface{}); ok {
		r.Value = copyValue(r.Value)
	}
	return r
}

// arrayElemType returns T for array<T> / []<T> types, or "" if unknown.
func arrayElemType(t string) string {
	for _, p := range []string{"array<", "[]<"} {
		if strings.HasPrefix(t, p) && strings.HasSuffix(t, ">") {
			return strings.TrimSpace(t[len(p) : len(t)-1])
		}
	}
	return ""
}

// execMemberAssign handles `obj.field = value` on a struct held in a
// register. The struct is updated in place (the register owns its copy); the
// stored value is copied so the struct does not alias it.
func execMemberAssign(funcs map[string]*mir.Function, fr *frame, inst mir.Instruction) (Result, error) {
	if len(inst.Operands) != 3 {
		return Result{}, fmt.Errorf("member.assign: expected 3 operands, got %d", len(inst.Operands))
	}
	target := operandValue(fr, inst.Operands[0])
	if inst.Operands[1].Kind != mir.OperandLiteral {
		return Result{}, fmt.Errorf("member.assign: field name must be literal")
	}
	structValue, ok := target.Value.(map[string]interface{})
	if !ok {
		return Result{}, fmt.Errorf("member.assign: target is not a struct")
	}
	value := operandValue(fr, inst.Operands[2])
	structValue[inst.Operands[1].Literal] = copyValue(value.Value)
	return value, nil
}

// indexPanic is the runtime panic of an out-of-range array index
// (docs/spec/semantics.md, section 5a).
func indexPanic(i, n int) error {
	return PanicError{Msg: fmt.Sprintf("index out of range [%d] with length %d", i, n)}
}
