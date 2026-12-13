package builder

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/lexer"
	"github.com/omni-lang/omni/internal/mir"
	"github.com/omni-lang/omni/internal/types"
)

const inferTypePlaceholder = "<infer>"

// BuildModule lowers the parsed AST into MIR suitable for optimisation passes and codegen.
func BuildModule(mod *ast.Module) (*mir.Module, error) {
	mb := &moduleBuilder{
		module:       &mir.Module{},
		signatures:   make(map[string]FunctionSignature),
		structFields: make(map[string]map[string]string),
		structDefs:   make(map[string]mir.Struct),
	}
	mb.collectNames(mod)
	mb.collectEnums(mod)
	mb.collectAliases(mod)
	mb.collectFunctionSignatures(mod)
	mb.collectStructDefinitions(mod)
	if err := mb.collectGlobals(mod); err != nil {
		return nil, err
	}

	built := make(map[string]*ast.FuncDecl)
	for _, decl := range mod.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if prev, dup := built[fn.Name]; dup {
			// Import merging can append the same declaration more than once
			// (e.g. via `std` and a nested std import); lower it only once.
			if prev.Body == fn.Body && prev.ExprBody == fn.ExprBody {
				continue
			}
			return nil, fmt.Errorf("mir builder: function %s defined more than once", fn.Name)
		}
		built[fn.Name] = fn
		mirFunc, err := mb.buildFunction(fn)
		if err != nil {
			return nil, err
		}
		copyAssignedParamsForTry(mirFunc)
		mb.module.Functions = append(mb.module.Functions, mirFunc)
	}

	// Add all collected lambda functions to the module
	mb.module.Functions = append(mb.module.Functions, mb.lambdas...)

	return mb.module, nil
}

type moduleBuilder struct {
	module       *mir.Module
	signatures   map[string]FunctionSignature
	lambdas      []*mir.Function              // Collect lambda functions
	lambdaCount  int                          // Counter for module-unique lambda names
	globals      map[string]mir.Global        // module-level let/var by name
	structFields map[string]map[string]string // struct type name -> field name -> field type
	structDefs   map[string]mir.Struct        // struct type name -> definition
	enums        map[string]map[string]int    // enum name -> member -> ordinal
	aliases      map[string]mir.Struct        // type alias name -> type parameters, and the aliased type as its one field
	declared     map[string]bool              // the functions and types of the program
	namespace    string                       // the imported module whose code is being lowered ("std.web"), "" for the program's
}

// collectNames records what the program and its modules declare.
func (mb *moduleBuilder) collectNames(mod *ast.Module) {
	mb.declared = make(map[string]bool)
	for _, decl := range mod.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			mb.declared[d.Name] = true
		case *ast.StructDecl:
			mb.declared[d.Name] = true
		case *ast.EnumDecl:
			mb.declared[d.Name] = true
		case *ast.TypeAliasDecl:
			mb.declared[d.Name] = true
		}
	}
}

// enter makes names refer to the module that declares name, a function or
// type: that of std.web.Context is std.web.
func (mb *moduleBuilder) enter(name string) {
	mb.namespace = ""
	if i := strings.LastIndex(name, "."); i > 0 {
		mb.namespace = name[:i]
	}
}

// resolve returns the full name of what the code being lowered calls name. The
// declarations of an imported module have qualified names, but the module
// itself uses them unqualified, whatever else goes by that name in the program.
func (mb *moduleBuilder) resolve(name string) string {
	if own := mb.namespace + "." + name; mb.namespace != "" && mb.declared[own] {
		return own
	}
	return name
}

type functionBuilder struct {
	fn        *mir.Function
	block     *mir.BasicBlock
	env       map[string]symbol
	sigs      map[string]FunctionSignature
	blocks    int
	mb        *moduleBuilder // Reference to module builder for lambda collection
	loopStack []loopContext  // Stack of loop contexts for break/continue
	// lambdaCaptures holds the lambdas of this function that capture
	// variables, by func.ref value (see checkCaptures).
	lambdaCaptures map[mir.ValueID]lambdaCapture
	// tryStack lists the try/catch regions enclosing the current point
	// (innermost last); see exceptions.go.
	tryStack []tryContext
}

type loopContext struct {
	continueBlock *mir.BasicBlock
	breakBlock    *mir.BasicBlock
	tryDepth      int // len(tryStack) when the loop was entered
}

type symbol struct {
	Value   mir.ValueID
	Type    string
	Mutable bool
}

// FunctionSignature captures the signature of a function for MIR lowering.
type FunctionSignature struct {
	Return  string
	Params  []string
	Generic bool // declares type parameters, which Return and Params mention
}

func (mb *moduleBuilder) collectFunctionSignatures(mod *ast.Module) {
	for _, decl := range mod.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		mb.enter(fn.Name)
		sig := FunctionSignature{Return: "void", Generic: len(fn.TypeParams) > 0}
		if fn.Return != nil {
			sig.Return = mb.typeString(fn.Return)
		}
		// If function is async, wrap return type in Promise<T>
		if fn.IsAsync {
			if sig.Return == "void" {
				sig.Return = "Promise<void>"
			} else {
				sig.Return = "Promise<" + sig.Return + ">"
			}
		}
		sig.Params = make([]string, len(fn.Params))
		for i, param := range fn.Params {
			sig.Params[i] = mb.typeString(param.Type)
		}
		mb.signatures[fn.Name] = sig
	}
}

func (mb *moduleBuilder) collectStructDefinitions(mod *ast.Module) {
	for _, decl := range mod.Decls {
		structDecl, ok := decl.(*ast.StructDecl)
		if !ok {
			continue
		}
		if _, dup := mb.structFields[structDecl.Name]; dup {
			continue // import merging can append the same declaration twice
		}
		mb.enter(structDecl.Name)
		fields := make(map[string]string)
		def := mir.Struct{Name: structDecl.Name}
		for _, tp := range structDecl.TypeParams {
			def.TypeParams = append(def.TypeParams, tp.Name)
		}
		for _, field := range structDecl.Fields {
			ft := mb.typeString(field.Type)
			fields[field.Name] = ft
			def.Fields = append(def.Fields, mir.StructField{Name: field.Name, Type: ft})
		}
		mb.structFields[structDecl.Name] = fields
		mb.structDefs[structDecl.Name] = def
		mb.module.Structs = append(mb.module.Structs, def)
	}
}

func (mb *moduleBuilder) buildFunction(fn *ast.FuncDecl) (*mir.Function, error) {
	mb.enter(fn.Name)
	mirFunc, fb, err := mb.lowerFunction(fn)
	if err == nil && fb != nil {
		err = fb.checkCaptures()
	}
	var e *Error
	if errors.As(err, &e) {
		e.Func = fn.Name
	}
	return mirFunc, err
}

func (mb *moduleBuilder) lowerFunction(fn *ast.FuncDecl) (*mir.Function, *functionBuilder, error) {
	params := make([]mir.Param, len(fn.Params))
	for i, p := range fn.Params {
		params[i] = mir.Param{Name: p.Name, Type: mb.typeString(p.Type)}
	}
	returnType := "void"
	if fn.Return != nil {
		returnType = mb.typeString(fn.Return)
	}
	if fn.IsExtern {
		ext := mir.NewFunction(fn.Name, returnType, params)
		ext.Extern = true
		return ext, nil, nil
	}
	// If function is async, wrap return type in Promise<T>
	if fn.IsAsync {
		if returnType == "void" {
			returnType = "Promise<void>"
		} else {
			returnType = "Promise<" + returnType + ">"
		}
	}

	mirFunc := mir.NewFunction(fn.Name, returnType, params)
	fb := &functionBuilder{
		fn:    mirFunc,
		block: mirFunc.NewBlock("entry"),
		env:   make(map[string]symbol),
		sigs:  mb.signatures,
		mb:    mb,
	}

	for _, p := range mirFunc.Params {
		fb.env[p.Name] = symbol{Value: p.ID, Type: p.Type, Mutable: true}
	}

	if fn.ExprBody != nil {
		value, err := fb.lowerExprAs(fn.ExprBody, mirFunc.ReturnType)
		if err != nil {
			return nil, nil, err
		}
		fb.block.Terminator = mir.Terminator{Op: "ret", Operands: []mir.Operand{valueOperand(value.ID, value.Type)}}
		return mirFunc, fb, nil
	}

	if fn.Body != nil {
		if err := fb.lowerBlock(fn.Body); err != nil {
			return nil, nil, err
		}
		if fb.block == nil {
			return mirFunc, fb, nil
		}
		if !fb.block.HasTerminator() {
			if mirFunc.ReturnType == "void" {
				fb.block.Terminator = mir.Terminator{Op: "ret"}
			} else {
				return nil, nil, fmt.Errorf("mir builder: missing return in function %s", fn.Name)
			}
		}
	}

	return mirFunc, fb, nil
}

func (fb *functionBuilder) lowerBlock(block *ast.BlockStmt) error {
	if fb.block == nil {
		return nil
	}
	for _, stmt := range block.Statements {
		if err := fb.lowerStmt(stmt); err != nil {
			return err
		}
		if fb.block == nil || fb.block.HasTerminator() {
			break
		}
	}
	return nil
}

// lowerStmt lowers stmt; errors point at it unless they already point at a
// part of it.
func (fb *functionBuilder) lowerStmt(stmt ast.Stmt) error {
	err := fb.lowerStatement(stmt)
	var e *Error
	if err != nil && !errors.As(err, &e) {
		return unsupported(stmt.Span(), "", "%s", strings.TrimPrefix(err.Error(), "mir builder: "))
	}
	return err
}

func (fb *functionBuilder) lowerStatement(stmt ast.Stmt) error {
	if fb.block == nil {
		return nil
	}
	switch s := stmt.(type) {
	case *ast.ReturnStmt:
		var value mirValue
		var err error
		if s.Value != nil {
			value, err = fb.lowerExprAs(s.Value, fb.fn.ReturnType)
			if err != nil {
				return err
			}
		} else {
			value = mirValue{ID: mir.InvalidValue, Type: "void"}
		}
		if len(fb.tryStack) > 0 {
			// Leaving try regions: the value is computed first (and copied,
			// so a finally block assigning the variable cannot change it),
			// then handlers are popped and finally blocks run.
			if value.ID != mir.InvalidValue {
				value = fb.copyIfAliased(value, true)
			}
			if err := fb.unwindTry(0); err != nil {
				return err
			}
			if !fb.open() {
				return nil
			}
		}
		operands := []mir.Operand{}
		if value.ID != mir.InvalidValue {
			operands = append(operands, valueOperand(value.ID, value.Type))
		}
		fb.block.Terminator = mir.Terminator{Op: "ret", Operands: operands}
		return nil
	case *ast.BindingStmt:
		var val mirValue
		var err error
		if s.Type != nil && s.Value != nil {
			val, err = fb.lowerExprAs(s.Value, fb.mb.typeString(s.Type))
		} else {
			val, err = fb.lowerOptionalExpr(s.Value)
		}
		if err != nil {
			return err
		}
		val = fb.copyIfAliased(val, s.Mutable)
		if s.Type != nil && (val.Type == inferTypePlaceholder || val.Type == "") {
			// The builder could not type the initialiser (e.g. a call it
			// cannot resolve); the checker validated the declared type.
			val.Type = fb.mb.typeString(s.Type)
		}
		fb.env[s.Name] = symbol{Value: val.ID, Type: val.Type, Mutable: s.Mutable}
		return nil
	case *ast.ShortVarDeclStmt:
		val, err := fb.lowerOptionalExpr(s.Value)
		if err != nil {
			return err
		}
		val = fb.copyIfAliased(val, true)
		fb.env[s.Name] = symbol{Value: val.ID, Type: val.Type, Mutable: true}
		return nil
	case *ast.AssignmentStmt:
		_, err := fb.lowerAssignment(s.Left, s.Right)
		return err
	case *ast.ExprStmt:
		_, err := fb.lowerExpr(s.Expr)
		return err
	case *ast.BlockStmt:
		return fb.lowerBlockStmt(s)
	case *ast.IfStmt:
		return fb.lowerIfStmt(s)
	case *ast.ForStmt:
		return fb.lowerForStmt(s)
	case *ast.WhileStmt:
		return fb.lowerWhileStmt(s)
	case *ast.BreakStmt:
		return fb.lowerBreakStmt(s)
	case *ast.ContinueStmt:
		return fb.lowerContinueStmt(s)
	case *ast.IncrementStmt:
		return fb.lowerIncrementStmt(s)
	case *ast.TryStmt:
		return fb.lowerTryStmt(s)
	case *ast.ThrowStmt:
		return fb.lowerThrowStmt(s)
	default:
		return fmt.Errorf("mir builder: unsupported statement %T", s)
	}
}

// emitMemberAssign emits `obj.field = value` with the field's declared type.
func (fb *functionBuilder) emitMemberAssign(obj mirValue, field string, value mirValue) {
	fieldType := value.Type // default to the value's type
	if ft, ok := fb.fieldType(obj.Type, field); ok {
		fieldType = ft
	}
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID:   fb.fn.NextValue(),
		Op:   "member.assign",
		Type: fieldType,
		Operands: []mir.Operand{
			valueOperand(obj.ID, obj.Type),
			{Kind: mir.OperandLiteral, Literal: field},
			valueOperand(value.ID, value.Type),
		},
	})
}

// lowerAssignment lowers `left = right` and returns the assigned value.
func (fb *functionBuilder) lowerAssignment(left, right ast.Expr) (mirValue, error) {
	switch target := left.(type) {
	case *ast.IdentifierExpr:
		// Simple variable assignment: x = value
		sym, exists := fb.env[target.Name]
		if g, isGlobal := fb.mb.globals[target.Name]; !exists && isGlobal {
			if !g.Mutable {
				return mirValue{}, fmt.Errorf("mir builder: cannot assign to immutable global %q", target.Name)
			}
			rhs, err := fb.lowerExprAs(right, g.Type)
			if err != nil {
				return mirValue{}, err
			}
			fb.emitGlobalStore(g, rhs)
			return rhs, nil
		}
		if !exists {
			return mirValue{}, fmt.Errorf("mir builder: assignment to undefined variable %q", target.Name)
		}
		if !sym.Mutable {
			return mirValue{}, fmt.Errorf("mir builder: cannot assign to immutable variable %q", target.Name)
		}
		rhs, err := fb.lowerExprAs(right, sym.Type)
		if err != nil {
			return mirValue{}, err
		}

		// Overwrite the variable's register. The variable keeps referring
		// to its register (sym.Value), never to the assign's result: the
		// register's definition dominates every later read, whereas the
		// assign may sit on only one path (see docs/spec/mir.md).
		fb.emitAssign(sym, rhs)
		return rhs, nil
	case *ast.MemberExpr:
		// Struct field assignment: obj.field = value
		// The struct object: memory (through a pointer) or a value with a
		// write-back of the updated copy (structs are values, see
		// lowerLvalue).
		parent, err := fb.lowerLvalue(target.Target)
		if err != nil {
			return mirValue{}, err
		}
		a, inMemory, err := fb.fieldAddr(parent, target.Member)
		if err != nil {
			return mirValue{}, err
		}
		want, _ := pointee(a.Type)
		if !inMemory {
			want, _ = fb.fieldType(parent.value.Type, target.Member)
		}
		rhs, err := fb.lowerExprAs(right, want)
		if err != nil {
			return mirValue{}, err
		}
		switch {
		case inMemory:
			fb.emitPtrStore(a, rhs)
		default:
			fb.emitMemberAssign(parent.value, target.Member, rhs)
			if parent.writeBack != nil {
				parent.writeBack(parent.value)
			}
		}
		return rhs, nil
	case *ast.UnaryExpr:
		if target.Op != "*" {
			return mirValue{}, fmt.Errorf("mir builder: unsupported assignment target %s", target.Op)
		}
		p, err := fb.lowerExpr(target.Expr)
		if err != nil {
			return mirValue{}, err
		}
		rhs, err := fb.lowerExpr(right)
		if err != nil {
			return mirValue{}, err
		}
		fb.emitPtrStore(p, rhs)
		return rhs, nil
	case *ast.IndexExpr:
		// Array/map element assignment: arr[i] = value
		arrValue, err := fb.lowerExpr(target.Target)
		if err != nil {
			return mirValue{}, err
		}
		idxValue, err := fb.lowerExpr(target.Index)
		if err != nil {
			return mirValue{}, err
		}
		want, isArray := types.ArrayElem(arrValue.Type)
		if !isArray {
			_, want, _ = types.MapOf(arrValue.Type)
		}
		rhs, err := fb.lowerExprAs(right, want)
		if err != nil {
			return mirValue{}, err
		}
		if _, isPtr := pointee(arrValue.Type); isPtr {
			// p[i] = v stores through the pointer.
			fb.emitPtrStore(fb.emitPtrAdd(arrValue, idxValue), rhs)
			return rhs, nil
		}
		assignID := fb.fn.NextValue()
		fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
			ID:   assignID,
			Op:   "index.assign",
			Type: rhs.Type,
			Operands: []mir.Operand{
				valueOperand(arrValue.ID, arrValue.Type),
				valueOperand(idxValue.ID, idxValue.Type),
				valueOperand(rhs.ID, rhs.Type),
			},
		})
		return rhs, nil
	default:
		return mirValue{}, fmt.Errorf("mir builder: unsupported assignment target type %T", left)
	}
}

func (fb *functionBuilder) newBlock(prefix string) *mir.BasicBlock {
	name := fmt.Sprintf("%s_%d", prefix, fb.blocks)
	fb.blocks++
	return fb.fn.NewBlock(name)
}

func blockOperand(block *mir.BasicBlock) mir.Operand {
	return mir.Operand{Kind: mir.OperandLiteral, Literal: block.Name}
}

func (fb *functionBuilder) lowerBlockStmt(stmt *ast.BlockStmt) error {
	// Save the current environment
	originalEnv := make(map[string]symbol)
	for k, v := range fb.env {
		originalEnv[k] = v
	}

	// Process each statement in the block; statements after a terminator
	// (return/break/continue) are dead and must not be appended to the
	// terminated block.
	for _, s := range stmt.Statements {
		if err := fb.lowerStmt(s); err != nil {
			return err
		}
		if !fb.open() {
			break
		}
	}

	// Restore the original environment (block scope cleanup)
	fb.env = originalEnv
	return nil
}

func (fb *functionBuilder) lowerIfStmt(stmt *ast.IfStmt) error {
	cond, err := fb.lowerExpr(stmt.Cond)
	if err != nil {
		return err
	}
	thenBlock := fb.newBlock("then")
	var elseBlock *mir.BasicBlock
	var mergeBlock *mir.BasicBlock
	if stmt.Else == nil {
		mergeBlock = fb.newBlock("merge")
	}
	operands := []mir.Operand{valueOperand(cond.ID, cond.Type), blockOperand(thenBlock)}
	if stmt.Else != nil {
		elseBlock = fb.newBlock("else")
		operands = append(operands, blockOperand(elseBlock))
	} else {
		operands = append(operands, blockOperand(mergeBlock))
	}
	fb.block.Terminator = mir.Terminator{Op: "cbr", Operands: operands}

	// Lower then branch. Each branch is its own scope.
	outerEnv := fb.copyEnv()
	fb.block = thenBlock
	fb.env = outerEnv.copy()
	if err := fb.lowerBlock(stmt.Then); err != nil {
		return err
	}
	thenFallsThrough := false
	if fb.open() {
		if mergeBlock == nil {
			mergeBlock = fb.newBlock("merge")
		}
		fb.block.Terminator = mir.Terminator{Op: "br", Operands: []mir.Operand{blockOperand(mergeBlock)}}
		thenFallsThrough = true
	}

	elseFallsThrough := false
	if stmt.Else != nil {
		fb.block = elseBlock
		fb.env = outerEnv.copy()
		if err := fb.lowerElseBranch(stmt.Else); err != nil {
			return err
		}
		if fb.open() {
			if mergeBlock == nil {
				mergeBlock = fb.newBlock("merge")
			}
			fb.block.Terminator = mir.Terminator{Op: "br", Operands: []mir.Operand{blockOperand(mergeBlock)}}
			elseFallsThrough = true
		}
	} else {
		elseFallsThrough = true
	}

	if thenFallsThrough || elseFallsThrough {
		if mergeBlock == nil {
			mergeBlock = fb.newBlock("merge")
		}
		fb.block = mergeBlock
	} else {
		fb.block = nil
	}
	fb.env = outerEnv
	return nil
}

// open reports whether there is a current block that can still receive
// instructions (it exists and has no terminator yet).
func (fb *functionBuilder) open() bool {
	return fb.block != nil && !fb.block.HasTerminator()
}

type environment map[string]symbol

func (e environment) copy() environment {
	c := make(environment, len(e))
	for k, v := range e {
		c[k] = v
	}
	return c
}

func (fb *functionBuilder) copyEnv() environment {
	return environment(fb.env).copy()
}

func (fb *functionBuilder) lowerElseBranch(stmt ast.Stmt) error {
	switch s := stmt.(type) {
	case *ast.BlockStmt:
		return fb.lowerBlock(s)
	default:
		return fb.lowerStmt(s)
	}
}

func (fb *functionBuilder) lowerForStmt(stmt *ast.ForStmt) error {
	if stmt.IsRange {
		// Range form: for item in items { ... }
		return fb.lowerRangeFor(stmt)
	} else {
		// Classic form: for init; cond; post { ... }
		return fb.lowerClassicFor(stmt)
	}
}

func (fb *functionBuilder) lowerRangeFor(stmt *ast.ForStmt) error {
	// Save the current environment
	originalEnv := make(map[string]symbol)
	for k, v := range fb.env {
		originalEnv[k] = v
	}

	// Evaluate the iterable expression
	iterableValue, err := fb.lowerExpr(stmt.Iterable)
	if err != nil {
		return err
	}

	// Create loop variable (the target of the range loop)
	if stmt.Target == nil {
		return fmt.Errorf("mir builder: range for loop requires a target variable")
	}

	// Create loop index variable before the loop
	indexID := fb.fn.NextValue()
	indexInst := mir.Instruction{
		ID:   indexID,
		Op:   "const",
		Type: "int",
		Operands: []mir.Operand{
			{Kind: mir.OperandLiteral, Literal: "0", Type: "int"},
		},
	}
	fb.block.Instructions = append(fb.block.Instructions, indexInst)
	fb.env["__loop_index"] = symbol{Value: indexID, Type: "int", Mutable: true}

	// Create array length variable
	lengthID := fb.fn.NextValue()

	// The length is a constant when the iterable is an array literal built in
	// this block; otherwise it is read at run time with the `len` builtin
	// (the VM knows every array's length; the hosted C backend only knows
	// lengths of arrays it saw being created, see docs/spec/mir.md).
	var lengthInst mir.Instruction
	elementType, isArray := types.ArrayElem(iterableValue.Type)
	literalLength := ""
	if isArray {
		for i := len(fb.block.Instructions) - 1; i >= 0; i-- {
			inst := fb.block.Instructions[i]
			if inst.Op == "assign" && len(inst.Operands) > 0 && inst.Operands[0].Kind == mir.OperandValue && inst.Operands[0].Value == iterableValue.ID {
				break // a variable reassigned since its literal initialiser
			}
			if inst.ID == iterableValue.ID && inst.Op == "array.init" {
				literalLength = fmt.Sprintf("%d", len(inst.Operands))
				break
			}
		}
	}
	switch {
	case literalLength != "":
		lengthInst = mir.Instruction{ID: lengthID, Op: "const", Type: "int",
			Operands: []mir.Operand{{Kind: mir.OperandLiteral, Literal: literalLength, Type: "int"}}}
	case isArray:
		lengthInst = mir.Instruction{ID: lengthID, Op: "call", Type: "int",
			Operands: []mir.Operand{{Kind: mir.OperandLiteral, Literal: "len"}, valueOperand(iterableValue.ID, iterableValue.Type)}}
	default:
		return unsupported(stmt.Iterable.Span(), "iterate over an array", "cannot iterate over a value of type %s", iterableValue.Type)
	}
	fb.block.Instructions = append(fb.block.Instructions, lengthInst)
	fb.env["__array_length"] = symbol{Value: lengthID, Type: "int", Mutable: false}

	// Create loop header block
	headerBlock := fb.newBlock("range_loop_header")

	// Create loop body block
	bodyBlock := fb.newBlock("range_loop_body")

	// Create loop exit block
	exitBlock := fb.newBlock("range_loop_exit")

	// Latch block: increments the index and jumps back to the header. The
	// body falls through to it and `continue` targets it.
	latchBlock := fb.newBlock("range_loop_latch")
	fb.loopStack = append(fb.loopStack, loopContext{
		tryDepth:      len(fb.tryStack),
		continueBlock: latchBlock,
		breakBlock:    exitBlock,
	})

	// Branch from current block to header
	currentBlock := fb.block
	if currentBlock != nil {
		currentBlock.Terminator = mir.Terminator{
			Op:       "br",
			Operands: []mir.Operand{blockOperand(headerBlock)},
		}
	}

	// Set up the header block
	fb.block = headerBlock
	headerEnv := make(map[string]symbol)
	for k, v := range fb.env {
		headerEnv[k] = v
	}

	// Create loop condition: index < length
	condID := fb.fn.NextValue()
	condInst := mir.Instruction{
		ID:   condID,
		Op:   "cmp.lt",
		Type: "bool",
		Operands: []mir.Operand{
			valueOperand(indexID, "int"),
			valueOperand(lengthID, "int"),
		},
	}
	fb.block.Instructions = append(fb.block.Instructions, condInst)

	// Branch based on condition
	fb.block.Terminator = mir.Terminator{
		Op: "cbr",
		Operands: []mir.Operand{
			valueOperand(condID, "bool"),
			blockOperand(bodyBlock),
			blockOperand(exitBlock),
		},
	}

	fb.env = headerEnv

	// Set up the body block
	fb.block = bodyBlock
	bodyEnv := make(map[string]symbol)
	for k, v := range fb.env {
		bodyEnv[k] = v
	}

	// Create the loop variable by indexing into the array
	itemID := fb.fn.NextValue()
	itemInst := mir.Instruction{
		ID:   itemID,
		Op:   "index",
		Type: elementType,
		Operands: []mir.Operand{
			valueOperand(iterableValue.ID, iterableValue.Type),
			valueOperand(indexID, "int"),
		},
	}
	fb.block.Instructions = append(fb.block.Instructions, itemInst)
	bodyEnv[stmt.Target.Name] = symbol{Value: itemID, Type: elementType, Mutable: false}

	fb.env = bodyEnv

	// Handle loop body
	if err := fb.lowerBlock(stmt.Body); err != nil {
		return err
	}

	if fb.open() {
		fb.block.Terminator = mir.Terminator{Op: "br", Operands: []mir.Operand{blockOperand(latchBlock)}}
	}
	fb.loopStack = fb.loopStack[:len(fb.loopStack)-1]

	// Latch: increment the loop index and loop back.
	fb.block = latchBlock
	// Increment the loop index
	newIndexID := fb.fn.NextValue()
	incInst := mir.Instruction{
		ID:   newIndexID,
		Op:   "add",
		Type: "int",
		Operands: []mir.Operand{
			valueOperand(indexID, "int"),
			{Kind: mir.OperandLiteral, Literal: "1", Type: "int"},
		},
	}
	fb.block.Instructions = append(fb.block.Instructions, incInst)

	// Overwrite the loop index register.
	fb.emitAssign(symbol{Value: indexID, Type: "int", Mutable: true}, mirValue{ID: newIndexID, Type: "int"})

	// Branch back to header
	fb.block.Terminator = mir.Terminator{
		Op:       "br",
		Operands: []mir.Operand{blockOperand(headerBlock)},
	}

	// Set current block to exit block and restore original environment
	fb.block = exitBlock
	fb.env = originalEnv
	return nil
}

func (fb *functionBuilder) lowerClassicFor(stmt *ast.ForStmt) error {
	// Save the current environment
	originalEnv := make(map[string]symbol)
	for k, v := range fb.env {
		originalEnv[k] = v
	}

	// Handle initialization in current block (before loop)
	if stmt.Init != nil {
		if err := fb.lowerStmt(stmt.Init); err != nil {
			return err
		}
	}

	// Create loop header block (for condition check)
	headerBlock := fb.newBlock("loop_header")

	// Create loop body block
	bodyBlock := fb.newBlock("loop_body")

	// Create loop exit block
	exitBlock := fb.newBlock("loop_exit")

	// `continue` must run the post statement, so with a post statement it
	// targets a dedicated block that runs it and then jumps to the header.
	continueBlock := headerBlock
	var postBlock *mir.BasicBlock
	if stmt.Post != nil {
		postBlock = fb.newBlock("loop_post")
		continueBlock = postBlock
	}

	// Push loop context for break/continue
	fb.loopStack = append(fb.loopStack, loopContext{
		tryDepth:      len(fb.tryStack),
		continueBlock: continueBlock,
		breakBlock:    exitBlock,
	})

	// Branch from current block to header
	currentBlock := fb.block
	if currentBlock != nil {
		currentBlock.Terminator = mir.Terminator{
			Op:       "br",
			Operands: []mir.Operand{blockOperand(headerBlock)},
		}
	}

	// Copy environment to header block
	headerEnv := fb.copyEnv()
	fb.block = headerBlock
	fb.env = headerEnv.copy()

	// Handle condition check in header block
	if stmt.Condition != nil {
		condValue, err := fb.lowerExpr(stmt.Condition)
		if err != nil {
			return err
		}

		// Branch to body if condition is true, exit if false
		fb.block.Terminator = mir.Terminator{
			Op: "cbr",
			Operands: []mir.Operand{
				valueOperand(condValue.ID, condValue.Type),
				blockOperand(bodyBlock),
				blockOperand(exitBlock),
			},
		}
	} else {
		// No condition - always enter body
		fb.block.Terminator = mir.Terminator{
			Op:       "br",
			Operands: []mir.Operand{blockOperand(bodyBlock)},
		}
	}

	// Handle loop body - preserve environment from header
	bodyEnv := make(map[string]symbol)
	for k, v := range fb.env {
		bodyEnv[k] = v
	}
	fb.block = bodyBlock
	fb.env = bodyEnv

	if err := fb.lowerBlock(stmt.Body); err != nil {
		return err
	}

	// Fall through to the post block (or straight back to the header).
	if fb.open() {
		fb.block.Terminator = mir.Terminator{
			Op:       "br",
			Operands: []mir.Operand{blockOperand(continueBlock)},
		}
	}
	if postBlock != nil {
		fb.block = postBlock
		fb.env = headerEnv.copy()
		if err := fb.lowerStmt(stmt.Post); err != nil {
			return err
		}
		if fb.open() {
			fb.block.Terminator = mir.Terminator{
				Op:       "br",
				Operands: []mir.Operand{blockOperand(headerBlock)},
			}
		}
	}

	// Pop loop context
	fb.loopStack = fb.loopStack[:len(fb.loopStack)-1]

	// Set current block to exit block and restore original environment
	fb.block = exitBlock
	fb.env = originalEnv
	return nil
}

func (fb *functionBuilder) lowerWhileStmt(stmt *ast.WhileStmt) error {
	// Create blocks for the while loop
	headerBlock := fb.newBlock("while_header")
	bodyBlock := fb.newBlock("while_body")
	exitBlock := fb.newBlock("while_exit")

	// Push loop context for break/continue
	fb.loopStack = append(fb.loopStack, loopContext{
		tryDepth:      len(fb.tryStack),
		continueBlock: headerBlock,
		breakBlock:    exitBlock,
	})

	// Branch from current block to header
	currentBlock := fb.block
	if currentBlock != nil {
		currentBlock.Terminator = mir.Terminator{
			Op:       "br",
			Operands: []mir.Operand{blockOperand(headerBlock)},
		}
	}

	// Set current block to header
	fb.block = headerBlock

	// Evaluate condition
	condValue, err := fb.lowerExpr(stmt.Cond)
	if err != nil {
		return err
	}

	// Branch to body if condition is true, exit if false
	// The condition may have created blocks (short-circuit && / ||), so the
	// branch goes at the end of the current block, not of the header.
	fb.block.Terminator = mir.Terminator{
		Op: "cbr",
		Operands: []mir.Operand{
			valueOperand(condValue.ID, condValue.Type),
			blockOperand(bodyBlock),
			blockOperand(exitBlock),
		},
	}

	// Lower loop body in its own scope.
	outerEnv := fb.copyEnv()
	fb.block = bodyBlock
	if err := fb.lowerBlock(stmt.Body); err != nil {
		return err
	}
	fb.env = outerEnv

	// If body doesn't have terminator, branch back to header
	if fb.open() {
		fb.block.Terminator = mir.Terminator{
			Op:       "br",
			Operands: []mir.Operand{blockOperand(headerBlock)},
		}
	}

	// Pop loop context
	fb.loopStack = fb.loopStack[:len(fb.loopStack)-1]

	// Set current block to exit block
	fb.block = exitBlock
	return nil
}

func (fb *functionBuilder) lowerBreakStmt(stmt *ast.BreakStmt) error {
	if len(fb.loopStack) == 0 {
		return fmt.Errorf("mir builder: break statement outside of loop")
	}
	// Get the current loop context
	loopCtx := fb.loopStack[len(fb.loopStack)-1]
	if err := fb.unwindTry(loopCtx.tryDepth); err != nil {
		return err
	}
	if !fb.open() {
		return nil
	}
	// Branch to the break block
	fb.block.Terminator = mir.Terminator{
		Op:       "br",
		Operands: []mir.Operand{blockOperand(loopCtx.breakBlock)},
	}
	// Create a new unreachable block for any statements after break
	fb.block = fb.newBlock("unreachable")
	return nil
}

func (fb *functionBuilder) lowerContinueStmt(stmt *ast.ContinueStmt) error {
	if len(fb.loopStack) == 0 {
		return fmt.Errorf("mir builder: continue statement outside of loop")
	}
	// Get the current loop context
	loopCtx := fb.loopStack[len(fb.loopStack)-1]
	if err := fb.unwindTry(loopCtx.tryDepth); err != nil {
		return err
	}
	if !fb.open() {
		return nil
	}
	// Branch to the continue block
	fb.block.Terminator = mir.Terminator{
		Op:       "br",
		Operands: []mir.Operand{blockOperand(loopCtx.continueBlock)},
	}
	// Create a new unreachable block for any statements after continue
	fb.block = fb.newBlock("unreachable")
	return nil
}

func (fb *functionBuilder) lowerIncrementStmt(stmt *ast.IncrementStmt) error {
	// Get the target variable
	target, ok := stmt.Target.(*ast.IdentifierExpr)
	if !ok {
		return fb.lowerMemoryIncrement(stmt)
	}

	sym, exists := fb.env[target.Name]
	var global *mir.Global
	if g, isGlobal := fb.mb.globals[target.Name]; !exists && isGlobal {
		if !g.Mutable {
			return fmt.Errorf("mir builder: cannot increment immutable global %q", target.Name)
		}
		// Increment a global through a load / add / store sequence.
		global = &g
		loaded := fb.emitGlobalLoad(g)
		sym, exists = symbol{Value: loaded.ID, Type: g.Type, Mutable: true}, true
	}
	if !exists {
		return fmt.Errorf("mir builder: increment of undefined variable %q", target.Name)
	}

	if !sym.Mutable {
		return fmt.Errorf("mir builder: cannot increment immutable variable %q", target.Name)
	}

	if _, isPtr := pointee(sym.Type); isPtr {
		next := fb.emitPtrStep(mirValue{ID: sym.Value, Type: sym.Type}, stmt.Op)
		if global != nil {
			fb.emitGlobalStore(*global, next)
			return nil
		}
		fb.emitAssign(sym, next)
		return nil
	}

	// Create constant 1 (of the variable's integer type, so the add/sub
	// operands agree; non-integer types keep the historical int constant).
	oneType := "int"
	if sym.Type == "long" || sym.Type == "byte" {
		oneType = sym.Type
	}
	const1 := fb.fn.NextValue()
	constInst := mir.Instruction{
		ID:   const1,
		Op:   "const",
		Type: oneType,
		Operands: []mir.Operand{
			{Kind: mir.OperandLiteral, Literal: "1", Type: oneType},
		},
	}
	fb.block.Instructions = append(fb.block.Instructions, constInst)

	// Create increment instruction that updates the variable in place
	id := fb.fn.NextValue()
	var op string
	switch stmt.Op {
	case "++":
		op = "add"
	case "--":
		op = "sub"
	default:
		return fmt.Errorf("mir builder: unsupported increment operator %q", stmt.Op)
	}

	incInst := mir.Instruction{
		ID:   id,
		Op:   op,
		Type: sym.Type,
		Operands: []mir.Operand{
			valueOperand(sym.Value, sym.Type),
			valueOperand(const1, oneType),
		},
	}
	fb.block.Instructions = append(fb.block.Instructions, incInst)

	if global != nil {
		fb.emitGlobalStore(*global, mirValue{ID: id, Type: sym.Type})
		return nil
	}
	// Overwrite the variable's register (the variable keeps its register).
	fb.emitAssign(sym, mirValue{ID: id, Type: sym.Type})
	return nil
}

func (fb *functionBuilder) emitGlobalLoad(g mir.Global) mirValue {
	id := fb.fn.NextValue()
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID:       id,
		Op:       "global.load",
		Type:     g.Type,
		Operands: []mir.Operand{{Kind: mir.OperandLiteral, Literal: g.Name}},
	})
	return mirValue{ID: id, Type: g.Type}
}

func (fb *functionBuilder) emitGlobalStore(g mir.Global, value mirValue) {
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID:   mir.InvalidValue,
		Op:   "global.store",
		Type: g.Type,
		Operands: []mir.Operand{
			{Kind: mir.OperandLiteral, Literal: g.Name},
			valueOperand(value.ID, value.Type),
		},
	})
}

// emitAssign overwrites the register of a mutable variable with value. The
// assign's own result ID is never bound to the variable.
func (fb *functionBuilder) emitAssign(sym symbol, value mirValue) {
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID:   fb.fn.NextValue(),
		Op:   "assign",
		Type: value.Type,
		Operands: []mir.Operand{
			valueOperand(sym.Value, sym.Type), // target register
			valueOperand(value.ID, value.Type),
		},
	})
}

// copyIfAliased returns a fresh copy of val when binding it to a new name
// would otherwise make two variables share one register while either of them
// can be reassigned (e.g. `let t = a; a = b` must not change t). The copy is
// an identity cast, which both backends implement as a plain value copy:
// scalars and structs are copied, arrays and maps copy their handle and keep
// sharing their elements (docs/spec/semantics.md section 5a).
func (fb *functionBuilder) copyIfAliased(val mirValue, newMutable bool) mirValue {
	isStruct := fb.isStructType(val.Type)
	if val.ID == mir.InvalidValue || val.Type == "" || val.Type == "void" || val.Type == inferTypePlaceholder {
		return val
	}
	aliased := false
	for _, sym := range fb.env {
		// Struct fields can be assigned even through `let` bindings, so a
		// shared struct register is always observable.
		if sym.Value == val.ID && (newMutable || sym.Mutable || isStruct) {
			aliased = true
			break
		}
	}
	if !aliased {
		return val
	}
	id := fb.fn.NextValue()
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID:       id,
		Op:       "cast",
		Type:     val.Type,
		Operands: []mir.Operand{valueOperand(val.ID, val.Type)},
	})
	return mirValue{ID: id, Type: val.Type}
}

func isScalarType(t string) bool {
	switch t {
	case "int", "long", "byte", "float", "double", "bool", "char", "string":
		return true
	}
	return false
}

func (fb *functionBuilder) lowerOptionalExpr(expr ast.Expr) (mirValue, error) {
	if expr == nil {
		return mirValue{ID: mir.InvalidValue, Type: "void"}, nil
	}
	return fb.lowerExpr(expr)
}

type mirValue struct {
	ID   mir.ValueID
	Type string
}

func (fb *functionBuilder) lowerExpr(expr ast.Expr) (mirValue, error) {
	if fb.block == nil {
		return mirValue{ID: mir.InvalidValue, Type: inferTypePlaceholder}, nil
	}
	switch e := expr.(type) {
	case *ast.LiteralExpr:
		return fb.emitLiteral(e)
	case *ast.IdentifierExpr:
		sym, ok := fb.env[e.Name]
		if !ok {
			name := fb.mb.resolve(e.Name)
			if g, isGlobal := fb.mb.globals[name]; isGlobal {
				return fb.emitGlobalLoad(g), nil
			}
			if sig, exists := fb.sigs[name]; exists {
				// A function used as a value.
				id := fb.fn.NextValue()
				funcType := types.FormatFunc(sig.Params, sig.Return)
				fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
					ID:       id,
					Op:       "func.ref",
					Type:     funcType,
					Operands: []mir.Operand{{Kind: mir.OperandLiteral, Literal: name, Type: funcType}},
				})
				return mirValue{ID: id, Type: funcType}, nil
			}
			return mirValue{}, fmt.Errorf("mir builder: undefined identifier %q", e.Name)
		}
		return mirValue{ID: sym.Value, Type: sym.Type}, nil
	case *ast.BinaryExpr:
		return fb.emitBinary(e)
	case *ast.AwaitExpr:
		return fb.emitAwait(e)
	case *ast.UnaryExpr:
		return fb.emitUnary(e)
	case *ast.CallExpr:
		return fb.emitCall(e)
	case *ast.StructLiteralExpr:
		return fb.emitStructLiteral(e)
	case *ast.ArrayLiteralExpr:
		return fb.emitArrayLiteral(e, "")
	case *ast.MapLiteralExpr:
		return fb.emitMapLiteral(e, "")
	case *ast.MemberExpr:
		if ordinal, ok := fb.enumMember(e); ok {
			return fb.emitEnumMember(ordinal), nil
		}
		return fb.emitMemberAccess(e)
	case *ast.IndexExpr:
		return fb.emitIndexAccess(e)
	case *ast.AssignmentExpr:
		// The value of an assignment expression is the assigned value.
		return fb.lowerAssignment(e.Left, e.Right)
	case *ast.NewExpr:
		// Implement actual memory allocation
		// new Type allocates memory for Type and returns a pointer to it
		targetType := fb.mb.typeString(e.Type)
		pointerType := "*" + targetType

		// malloc(sizeof(T))
		size := fb.emitSizeofType(targetType)
		id := fb.fn.NextValue()
		operands := []mir.Operand{
			{Kind: mir.OperandLiteral, Literal: "malloc"},
			valueOperand(size.ID, size.Type),
		}

		mallocInst := mir.Instruction{
			ID:       id,
			Op:       "call",
			Type:     "void*",
			Operands: operands,
		}
		fb.block.Instructions = append(fb.block.Instructions, mallocInst)

		// Cast the void* result to the target pointer type
		castID := fb.fn.NextValue()
		castInst := mir.Instruction{
			ID:   castID,
			Op:   "cast",
			Type: pointerType,
			Operands: []mir.Operand{
				{Kind: mir.OperandValue, Value: id},
			},
		}
		fb.block.Instructions = append(fb.block.Instructions, castInst)

		return mirValue{ID: castID, Type: pointerType}, nil
	case *ast.DeleteExpr:
		// Implement actual memory deallocation
		// delete ptr calls free on the pointer
		targetValue, err := fb.lowerExpr(e.Target)
		if err != nil {
			return mirValue{}, err
		}

		// Call free to deallocate memory
		id := fb.fn.NextValue()
		operands := []mir.Operand{
			{Kind: mir.OperandLiteral, Literal: "free"},
			valueOperand(targetValue.ID, targetValue.Type),
		}

		freeInst := mir.Instruction{
			ID:       id,
			Op:       "call",
			Type:     "void",
			Operands: operands,
		}
		fb.block.Instructions = append(fb.block.Instructions, freeInst)

		// Return void (no value)
		return mirValue{ID: mir.InvalidValue, Type: "void"}, nil
	case *ast.LambdaExpr:
		// Lambda expression: |a, b| a + b
		// Create an anonymous function for the lambda
		return fb.emitLambda(e)
	case *ast.CastExpr:
		// Type cast expression: (type) expression
		return fb.emitCast(e)
	case *ast.StringInterpolationExpr:
		// String interpolation: "Hello, ${name}!"
		return fb.emitStringInterpolation(e)
	default:
		return mirValue{}, fmt.Errorf("mir builder: unsupported expression %T", e)
	}
}

func (fb *functionBuilder) emitLiteral(lit *ast.LiteralExpr) (mirValue, error) {
	typ := literalType(lit)
	id := fb.fn.NextValue()
	inst := mir.Instruction{
		ID:   id,
		Op:   "const",
		Type: typ,
		Operands: []mir.Operand{
			{Kind: mir.OperandLiteral, Literal: lit.Value, Type: typ},
		},
	}
	fb.block.Instructions = append(fb.block.Instructions, inst)
	return mirValue{ID: id, Type: typ}, nil
}

func literalType(lit *ast.LiteralExpr) string {
	switch lit.Kind {
	case ast.LiteralInt:
		return "int"
	case ast.LiteralFloat:
		return "float"
	case ast.LiteralBool:
		return "bool"
	case ast.LiteralString:
		return "string"
	case ast.LiteralChar:
		return "char"
	case ast.LiteralNull:
		return "null"
	case ast.LiteralHex:
		return "int"
	case ast.LiteralBinary:
		return "int"
	default:
		return inferTypePlaceholder
	}
}

func (fb *functionBuilder) emitBinary(expr *ast.BinaryExpr) (mirValue, error) {
	if isLogical(expr.Op) {
		return fb.emitShortCircuit(expr)
	}
	left, err := fb.lowerExpr(expr.Left)
	if err != nil {
		return mirValue{}, err
	}
	right, err := fb.lowerExpr(expr.Right)
	if err != nil {
		return mirValue{}, err
	}
	if _, isPtr := pointee(left.Type); isPtr && (expr.Op == "+" || expr.Op == "-") {
		// p + n / p - n advance by whole elements.
		if expr.Op == "-" {
			negID := fb.fn.NextValue()
			fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
				ID: negID, Op: "neg", Type: right.Type, Operands: []mir.Operand{valueOperand(right.ID, right.Type)},
			})
			right = mirValue{ID: negID, Type: right.Type}
		}
		return fb.emitPtrAdd(left, right), nil
	}
	id := fb.fn.NextValue()
	resultType := left.Type
	if isComparison(expr.Op) || isLogical(expr.Op) {
		resultType = "bool"
	}

	// Handle string concatenation specially (string + string, string + int, int + string)
	if expr.Op == "+" && (left.Type == "string" || right.Type == "string") {
		resultType = "string"
		inst := mir.Instruction{
			ID:   id,
			Op:   "strcat",
			Type: resultType,
			Operands: []mir.Operand{
				valueOperand(left.ID, left.Type),
				valueOperand(right.ID, right.Type),
			},
		}
		fb.block.Instructions = append(fb.block.Instructions, inst)
		return mirValue{ID: id, Type: resultType}, nil
	}

	inst := mir.Instruction{
		ID:   id,
		Op:   mapBinaryOp(expr.Op),
		Type: resultType,
		Operands: []mir.Operand{
			valueOperand(left.ID, left.Type),
			valueOperand(right.ID, right.Type),
		},
	}
	fb.block.Instructions = append(fb.block.Instructions, inst)
	return mirValue{ID: id, Type: resultType}, nil
}

// emitShortCircuit lowers `a && b` / `a || b` to control flow so that b is
// evaluated only when needed:
//
//	%l = <a>
//	%r = const.bool false        (true for ||)
//	cbr %l, and_rhs_N, and_end_M (|| swaps the targets: or_end_M, or_rhs_N)
//	and_rhs_N: %v = <b>; assign %r, %v; br and_end_M
//	and_end_M: ... uses %r
//
// %r is a register (§3 of docs/spec/mir.md); its definition dominates the
// end block.
func (fb *functionBuilder) emitShortCircuit(expr *ast.BinaryExpr) (mirValue, error) {
	left, err := fb.lowerExpr(expr.Left)
	if err != nil {
		return mirValue{}, err
	}
	if fb.block == nil {
		return mirValue{ID: mir.InvalidValue, Type: "bool"}, nil
	}
	isAnd := expr.Op == "&&"
	prefix, short := "or", "true"
	if isAnd {
		prefix, short = "and", "false"
	}
	result := fb.fn.NextValue()
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID:       result,
		Op:       "const",
		Type:     "bool",
		Operands: []mir.Operand{{Kind: mir.OperandLiteral, Literal: short, Type: "bool"}},
	})
	rhsBlock := fb.newBlock(prefix + "_rhs")
	endBlock := fb.newBlock(prefix + "_end")
	onTrue, onFalse := rhsBlock, endBlock
	if !isAnd {
		onTrue, onFalse = endBlock, rhsBlock
	}
	fb.block.Terminator = mir.Terminator{Op: "cbr", Operands: []mir.Operand{
		valueOperand(left.ID, left.Type), blockOperand(onTrue), blockOperand(onFalse),
	}}

	fb.block = rhsBlock
	right, err := fb.lowerExpr(expr.Right)
	if err != nil {
		return mirValue{}, err
	}
	if fb.open() {
		fb.emitAssign(symbol{Value: result, Type: "bool", Mutable: true}, mirValue{ID: right.ID, Type: "bool"})
		fb.block.Terminator = mir.Terminator{Op: "br", Operands: []mir.Operand{blockOperand(endBlock)}}
	}
	fb.block = endBlock
	return mirValue{ID: result, Type: "bool"}, nil
}

func (fb *functionBuilder) emitAwait(expr *ast.AwaitExpr) (mirValue, error) {
	operand, err := fb.lowerExpr(expr.Expr)
	if err != nil {
		return mirValue{}, err
	}

	// Extract inner type from Promise<T>
	resultType := operand.Type
	if strings.HasPrefix(resultType, "Promise<") && strings.HasSuffix(resultType, ">") {
		resultType = resultType[len("Promise<") : len(resultType)-1]
	} else {
		// If not a Promise, this is a type error but we'll let the type checker catch it
		resultType = inferTypePlaceholder
	}

	id := fb.fn.NextValue()
	inst := mir.Instruction{
		ID:   id,
		Op:   "await",
		Type: resultType,
		Operands: []mir.Operand{
			valueOperand(operand.ID, operand.Type),
		},
	}
	fb.block.Instructions = append(fb.block.Instructions, inst)
	return mirValue{ID: id, Type: resultType}, nil
}

func (fb *functionBuilder) emitUnary(expr *ast.UnaryExpr) (mirValue, error) {
	if expr.Op == "&" {
		return fb.lowerAddressOf(expr.Expr)
	}
	operand, err := fb.lowerExpr(expr.Expr)
	if err != nil {
		return mirValue{}, err
	}
	if expr.Op == "*" {
		if _, ok := pointee(operand.Type); !ok {
			return mirValue{}, fmt.Errorf("mir builder: cannot dereference %s", operand.Type)
		}
		return fb.emitPtrLoad(operand), nil
	}

	id := fb.fn.NextValue()
	resultType := operand.Type

	// Map unary operators to MIR instructions
	var op string
	switch expr.Op {
	case "-":
		op = "neg"
	case "!":
		op, resultType = "not", "bool"
	case "~":
		op = "bitnot"
	default:
		return mirValue{}, fmt.Errorf("mir builder: unsupported unary operator %q", expr.Op)
	}

	inst := mir.Instruction{
		ID:   id,
		Op:   op,
		Type: resultType,
		Operands: []mir.Operand{
			valueOperand(operand.ID, operand.Type),
		},
	}
	fb.block.Instructions = append(fb.block.Instructions, inst)
	return mirValue{ID: id, Type: resultType}, nil
}

// qualifiedCallee returns the name of the module function a callee such as
// math_utils.add refers to. ok is false for a field of a variable.
func (fb *functionBuilder) qualifiedCallee(callee ast.Expr) (name string, ok bool) {
	member, isMember := callee.(*ast.MemberExpr)
	if !isMember {
		return "", false
	}
	var path func(e ast.Expr) (string, bool)
	path = func(e ast.Expr) (string, bool) {
		switch x := e.(type) {
		case *ast.IdentifierExpr:
			_, isVar := fb.env[x.Name]
			_, isGlobal := fb.mb.globals[x.Name]
			return x.Name, !isVar && !isGlobal
		case *ast.MemberExpr:
			prefix, ok := path(x.Target)
			return prefix + "." + x.Member, ok
		}
		return "", false
	}
	return path(member)
}

func (fb *functionBuilder) emitCall(expr *ast.CallExpr) (mirValue, error) {
	if v, ok, err := fb.emitSizeof(expr); ok || err != nil {
		return v, err
	}
	// Handle array method calls like x.len() where x is an array
	if member, ok := expr.Callee.(*ast.MemberExpr); ok {
		// Try to lower the target expression to get its type. Unless this
		// turns out to be an array method, the lowered target is not used
		// (the callee is a qualified name), so the speculative instructions
		// are discarded again below.
		speculative, mark := fb.block, len(fb.block.Instructions)
		target, err := fb.lowerExpr(member.Target)
		if err == nil {
			// Check if this is an array method call
			if strings.HasPrefix(target.Type, "[]<") || strings.HasPrefix(target.Type, "array<") {
				if member.Member == "len" && len(expr.Args) == 0 {
					// Convert x.len() to len(x) by calling the builtin len function
					id := fb.fn.NextValue()
					operands := []mir.Operand{
						{Kind: mir.OperandLiteral, Literal: "len"},
						valueOperand(target.ID, target.Type),
					}

					inst := mir.Instruction{
						ID:       id,
						Op:       "call",
						Type:     "int",
						Operands: operands,
					}
					fb.block.Instructions = append(fb.block.Instructions, inst)
					return mirValue{ID: id, Type: "int"}, nil
				}
				return mirValue{}, fmt.Errorf("mir builder: unsupported array method %q", member.Member)
			}
		}
		if fb.block == speculative {
			fb.block.Instructions = fb.block.Instructions[:mark]
		}
	}

	operands := []mir.Operand{}
	calleeName := ""
	if ident, ok := expr.Callee.(*ast.IdentifierExpr); ok {
		// Check if this is a function type variable
		if sym, exists := fb.env[ident.Name]; exists {
			// This is a variable - check if it's a function type
			if types.IsFunc(sym.Type) {
				// This is a function type variable - use the variable as the callee
				operands = append(operands, valueOperand(sym.Value, sym.Type))
			} else {
				calleeName = ident.Name
			}
		} else {
			calleeName = fb.mb.resolve(ident.Name)
		}
	} else if name, ok := fb.qualifiedCallee(expr.Callee); ok {
		calleeName = name // a module's function, e.g. math_utils.add
	} else {
		// Any other expression gives a function value: ops["add"](1, 2).
		fn, err := fb.lowerExpr(expr.Callee)
		if err != nil {
			return mirValue{}, err
		}
		if !types.IsFunc(fn.Type) {
			return mirValue{}, unsupported(expr.Callee.Span(), "", "cannot call a value of type %s", fn.Type)
		}
		operands = append(operands, valueOperand(fn.ID, fn.Type))
	}
	id := fb.fn.NextValue()
	// Normalize alias-only module calls like io.println -> std.io.println
	if !strings.HasPrefix(calleeName, "std.") && strings.Contains(calleeName, ".") {
		// Best-effort normalization: if the first segment matches a known std submodule
		parts := strings.Split(calleeName, ".")
		switch parts[0] {
		case "io", "math", "string", "str", "array", "os", "collections":
			if parts[0] == "str" {
				// Map str to std.string
				calleeName = "std.string." + parts[1]
			} else {
				calleeName = "std." + calleeName
			}
		}
	}

	// Handle function calls
	resultType := inferTypePlaceholder
	typeFromFirstArg := false

	// Check if we already have a function type variable as the first operand
	if len(operands) > 0 && operands[0].Kind == mir.OperandValue {
		// This is a function type variable call - use func.call
		funcType := operands[0].Type
		paramTypes, _, _ := types.Func(funcType)
		for i, arg := range expr.Args {
			want := ""
			if i < len(paramTypes) {
				want = paramTypes[i]
			}
			argValue, err := fb.lowerExprAs(arg, want)
			if err != nil {
				return mirValue{}, err
			}
			operands = append(operands, valueOperand(argValue.ID, argValue.Type))
		}
		// A lambda called through the name it was bound to: pass its captured
		// variables, in the order of its trailing parameters. Captures have no
		// other way to reach the lambda (checkCaptures rejects the rest).
		if lambda, ok := fb.lambdaCaptures[operands[0].Value]; ok {
			for _, c := range lambda.vars {
				operands = append(operands, valueOperand(c.Value, c.Type))
			}
		}

		// The result type: the checker's, else the callee's function type.
		callType := functionReturnType(funcType)
		if callType == inferTypePlaceholder && expr.ResultType != "" {
			callType = fb.mb.mirType(expr.ResultType)
		}
		inst := mir.Instruction{
			ID:       id,
			Op:       "func.call",
			Type:     callType,
			Operands: operands,
		}
		fb.block.Instructions = append(fb.block.Instructions, inst)
		return mirValue{ID: id, Type: callType}, nil
	}

	// Normal function call
	operands = append(operands, mir.Operand{Kind: mir.OperandLiteral, Literal: calleeName})

	// `len` is a builtin over arrays and always returns int.
	if calleeName == "len" {
		resultType = "int"
	} else if strings.HasPrefix(calleeName, "std.") {
		// For std functions, determine return type based on function name
		if strings.Contains(calleeName, "io.") {
			resultType = "void"
		} else if strings.Contains(calleeName, "math.") {
			// Determine return type based on specific math function
			switch {
			case strings.Contains(calleeName, "pow"):
				resultType = "float"
			case strings.Contains(calleeName, "sqrt"):
				resultType = "float"
			case strings.Contains(calleeName, "floor"):
				resultType = "float"
			case strings.Contains(calleeName, "ceil"):
				resultType = "float"
			case strings.Contains(calleeName, "round"):
				resultType = "float"
			case strings.Contains(calleeName, "toString"):
				resultType = "string"
			default:
				// abs, max, min, gcd, lcm, factorial return int
				resultType = "int"
			}
		} else if strings.Contains(calleeName, "string.") {
			// Determine return type based on specific string function
			switch {
			case strings.Contains(calleeName, "length"):
				resultType = "int"
			case strings.Contains(calleeName, "index_of"):
				resultType = "int"
			case strings.Contains(calleeName, "last_index_of"):
				resultType = "int"
			case strings.Contains(calleeName, "compare"):
				resultType = "int"
			case strings.Contains(calleeName, "starts_with"):
				resultType = "bool"
			case strings.Contains(calleeName, "ends_with"):
				resultType = "bool"
			case strings.Contains(calleeName, "contains"):
				resultType = "bool"
			case strings.Contains(calleeName, "equals"):
				resultType = "bool"
			case strings.Contains(calleeName, "char_at"):
				resultType = "char"
			default:
				// concat, substring, trim, to_upper, to_lower, etc.
				resultType = "string"
			}
		} else if strings.Contains(calleeName, "file.") {
			// File operations return int (file handles, byte counts, etc.)
			resultType = "int"
		} else if strings.Contains(calleeName, "int_to_string") {
			resultType = "string"
		} else if strings.Contains(calleeName, "float_to_string") {
			resultType = "string"
		} else if strings.Contains(calleeName, "bool_to_string") {
			resultType = "string"
		} else if strings.Contains(calleeName, "string_to_int") {
			resultType = "int"
		} else if strings.Contains(calleeName, "string_to_float") {
			resultType = "float"
		} else if strings.Contains(calleeName, "string_to_bool") {
			resultType = "bool"
		} else if strings.Contains(calleeName, "array.") {
			// Array operations
			switch {
			case strings.HasSuffix(calleeName, ".length"):
				resultType = "int"
			case strings.HasSuffix(calleeName, ".get"):
				resultType = "int" // For now, assume int arrays
			case strings.HasSuffix(calleeName, ".set"), strings.HasSuffix(calleeName, ".fill"),
				strings.HasSuffix(calleeName, ".copy"):
				resultType = "void"
			case strings.HasSuffix(calleeName, ".contains"):
				resultType = "bool"
			case strings.HasSuffix(calleeName, ".index_of"):
				resultType = "int"
			case strings.HasSuffix(calleeName, ".append"), strings.HasSuffix(calleeName, ".prepend"),
				strings.HasSuffix(calleeName, ".insert"), strings.HasSuffix(calleeName, ".remove"),
				strings.HasSuffix(calleeName, ".reverse"), strings.HasSuffix(calleeName, ".slice"),
				strings.HasSuffix(calleeName, ".concat"):
				// These return an array<T>; infer T from the first argument so
				// string-array tests pass. The C backend emits a passthrough so
				// the caller ends up pointing at the original array.
				// (refined from the first argument once it is lowered below;
				// lowering it here as well used to evaluate it twice)
				resultType = "array<int>"
				typeFromFirstArg = true
			default:
				resultType = "int"
			}
		} else if strings.Contains(calleeName, "collections.") {
			switch {
			case strings.HasSuffix(calleeName, ".size"):
				resultType = "int"
			case strings.HasSuffix(calleeName, ".get"):
				resultType = "int"
			case strings.HasSuffix(calleeName, ".has"), strings.HasSuffix(calleeName, ".remove"),
				strings.HasSuffix(calleeName, ".set_contains"):
				resultType = "bool"
			case strings.HasSuffix(calleeName, ".keys"):
				resultType = "array<string>"
			case strings.HasSuffix(calleeName, ".values"):
				resultType = "array<int>"
			case strings.HasSuffix(calleeName, ".copy"), strings.HasSuffix(calleeName, ".merge"):
				resultType = "map<string,int>"
			default:
				if sig, exists := fb.sigs[calleeName]; exists {
					resultType = sig.Return
				} else {
					resultType = "void"
				}
			}
		} else {
			resultType = "void"
		}
	}
	if strings.HasPrefix(calleeName, "std.") && expr.ResultType != "" && fb.concreteType(expr.ResultType) {
		// The checker typed the call from the std module's declared
		// signature; the name-based guesses above are only a fallback
		// (they typed e.g. std.math.is_prime as int).
		resultType = types.Canonical(expr.ResultType)
	} else if strings.HasPrefix(calleeName, "std.") {
		// typed above
	} else if strings.Contains(calleeName, ".") {
		// For imported module functions, try to get signature from function signatures
		if sig, exists := fb.sigs[calleeName]; exists {
			resultType = sig.Return
		} else {
			// Fallback: assume int return for unknown imported functions
			resultType = "int"
		}
	} else {
		// Regular local function call
		if sig, exists := fb.sigs[calleeName]; exists {
			resultType = sig.Return
			if sig.Generic && expr.ResultType != "" {
				resultType = fb.mb.mirType(expr.ResultType) // T is known here
			}
		}
	}

	sig := fb.sigs[calleeName]
	params := sig.Params
	for i, arg := range expr.Args {
		want := ""
		if i < len(params) && !sig.Generic { // array<T> is no type for a literal
			want = params[i]
		}
		value, err := fb.lowerExprAs(arg, want)
		if err != nil {
			return mirValue{}, err
		}
		operands = append(operands, valueOperand(value.ID, value.Type))
		if i == 0 && typeFromFirstArg && (strings.HasPrefix(value.Type, "array<") || strings.HasPrefix(value.Type, "[]<")) {
			resultType = value.Type
		}
	}

	inst := mir.Instruction{
		ID:       id,
		Op:       "call",
		Type:     resultType,
		Operands: operands,
	}
	fb.block.Instructions = append(fb.block.Instructions, inst)
	return mirValue{ID: id, Type: resultType}, nil
}

func (fb *functionBuilder) emitMemberAccess(expr *ast.MemberExpr) (mirValue, error) {
	// Handle nested member access (e.g., ctx.request.method)
	// First, recursively lower the target expression
	var targetValue mirValue
	var err error

	if memberTarget, ok := expr.Target.(*ast.MemberExpr); ok {
		// Nested member access - recursively handle the target
		targetValue, err = fb.emitMemberAccess(memberTarget)
		if err != nil {
			return mirValue{}, err
		}
	} else if ident, ok := expr.Target.(*ast.IdentifierExpr); ok {
		// Simple identifier target
		if sym, exists := fb.env[ident.Name]; exists {
			targetValue = mirValue{ID: sym.Value, Type: sym.Type}
		} else if g, isGlobal := fb.mb.globals[ident.Name]; isGlobal {
			targetValue = fb.emitGlobalLoad(g)
		} else {
			// Check if it's a function call context (this will be handled by the caller)
			// For now, just return a placeholder that indicates this is a qualified function
			return mirValue{ID: mir.InvalidValue, Type: "func"}, nil
		}
	} else {
		// Try to lower the target as a general expression
		targetValue, err = fb.lowerExpr(expr.Target)
		if err != nil {
			return mirValue{}, fmt.Errorf("mir builder: unsupported member access target type %T: %v", expr.Target, err)
		}
	}

	if fb.isStructPointer(targetValue.Type) {
		// p.f reads the field through the pointer.
		a, err := fb.emitPtrField(targetValue, expr.Member)
		if err != nil {
			return mirValue{}, err
		}
		return fb.emitPtrLoad(a), nil
	}
	return fb.emitMemberRead(targetValue, expr.Member)
}

// emitMemberRead emits `member target, field` typed with the field's
// declared type (see resolveStruct); "int" remains the fallback when the
// target's type is unknown to the builder.
func (fb *functionBuilder) emitMemberRead(targetValue mirValue, field string) (mirValue, error) {
	fieldType := "int"
	if ft, ok := fb.fieldType(targetValue.Type, field); ok {
		fieldType = ft
	}
	id := fb.fn.NextValue()
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID:   id,
		Op:   "member",
		Type: fieldType,
		Operands: []mir.Operand{
			valueOperand(targetValue.ID, targetValue.Type),
			{Kind: mir.OperandLiteral, Literal: field},
		},
	})
	return mirValue{ID: id, Type: fieldType}, nil
}

func (fb *functionBuilder) emitStructLiteral(expr *ast.StructLiteralExpr) (mirValue, error) {
	id := fb.fn.NextValue()
	name := fb.mb.resolve(expr.TypeName)
	typ := name
	if len(expr.TypeArgs) > 0 {
		args := make([]string, len(expr.TypeArgs))
		for i, arg := range expr.TypeArgs {
			args[i] = fb.mb.typeString(arg)
		}
		typ = buildGeneric(typ, args)
	}
	operands := []mir.Operand{{Kind: mir.OperandLiteral, Literal: name}}
	for _, field := range expr.Fields {
		want, _ := fb.fieldType(typ, field.Name)
		value, err := fb.lowerExprAs(field.Expr, want)
		if err != nil {
			return mirValue{}, err
		}
		operands = append(operands, mir.Operand{Kind: mir.OperandLiteral, Literal: field.Name})
		operands = append(operands, valueOperand(value.ID, value.Type))
	}
	inst := mir.Instruction{
		ID:       id,
		Op:       "struct.init",
		Type:     typ,
		Operands: operands,
	}
	fb.block.Instructions = append(fb.block.Instructions, inst)
	return mirValue{ID: id, Type: typ}, nil
}

// concreteType reports whether t (a checker type) is fully known: built
// from primitive, array, map and declared struct types only, with no unions,
// placeholders or type parameters.
func (fb *functionBuilder) concreteType(t string) bool {
	if strings.ContainsAny(t, "|?()") {
		return false
	}
	for _, name := range strings.FieldsFunc(t, func(r rune) bool { return r == '<' || r == '>' || r == ',' || r == ' ' }) {
		switch name {
		case "int", "long", "byte", "bool", "char", "float", "double", "string", "void", "array", "[]", "map":
			continue
		}
		if !fb.isStructType(name) {
			return false
		}
	}
	return true
}

// lowerExprAs lowers e where a value of type want is expected (a declared
// variable, assignment target or return type). An array or map literal takes
// want, and so do the literals in it: an empty one has no elements to infer
// its type from, and those of an array<any> have several.
func (fb *functionBuilder) lowerExprAs(e ast.Expr, want string) (mirValue, error) {
	if !strings.Contains(want, inferTypePlaceholder) {
		switch x := e.(type) {
		case *ast.ArrayLiteralExpr:
			if _, ok := types.ArrayElem(want); ok {
				return fb.emitArrayLiteral(x, want)
			}
		case *ast.MapLiteralExpr:
			if _, _, ok := types.MapOf(want); ok {
				return fb.emitMapLiteral(x, want)
			}
		}
	}
	return fb.lowerExpr(e)
}

// emitArrayLiteral lowers an array literal of type want, or, if want is "", of
// the type the checker gave it.
func (fb *functionBuilder) emitArrayLiteral(expr *ast.ArrayLiteralExpr, want string) (mirValue, error) {
	if want == "" {
		want = fb.mb.mirType(expr.ResultType)
	}
	id := fb.fn.NextValue()
	operands := make([]mir.Operand, 0, len(expr.Elements))
	wantElem, _ := types.ArrayElem(want)
	elemType := inferTypePlaceholder
	for _, el := range expr.Elements {
		value, err := fb.lowerExprAs(el, wantElem)
		if err != nil {
			return mirValue{}, err
		}
		operands = append(operands, valueOperand(value.ID, value.Type))
		elemType = value.Type
	}
	if want == "" {
		want = buildGeneric("array", []string{elemType})
	}
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{ID: id, Op: "array.init", Type: want, Operands: operands})
	return mirValue{ID: id, Type: want}, nil
}

func (fb *functionBuilder) emitMapLiteral(expr *ast.MapLiteralExpr, want string) (mirValue, error) {
	if _, _, ok := types.MapOf(expr.ResultType); ok && want == "" {
		want = fb.mb.mirType(expr.ResultType)
	}
	id := fb.fn.NextValue()
	operands := make([]mir.Operand, 0, len(expr.Entries)*2)
	_, wantValue, _ := types.MapOf(want)
	keyType, valueType := inferTypePlaceholder, inferTypePlaceholder
	for _, entry := range expr.Entries {
		key, err := fb.lowerExpr(entry.Key)
		if err != nil {
			return mirValue{}, err
		}
		val, err := fb.lowerExprAs(entry.Value, wantValue)
		if err != nil {
			return mirValue{}, err
		}
		operands = append(operands, valueOperand(key.ID, key.Type), valueOperand(val.ID, val.Type))
		keyType, valueType = key.Type, val.Type
	}
	if want == "" {
		want = buildGeneric("map", []string{keyType, valueType})
	}
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{ID: id, Op: "map.init", Type: want, Operands: operands})
	return mirValue{ID: id, Type: want}, nil
}

func (fb *functionBuilder) emitIndexAccess(expr *ast.IndexExpr) (mirValue, error) {
	target, err := fb.lowerExpr(expr.Target)
	if err != nil {
		return mirValue{}, err
	}
	index, err := fb.lowerExpr(expr.Index)
	if err != nil {
		return mirValue{}, err
	}
	if _, isPtr := pointee(target.Type); isPtr {
		return fb.emitPtrLoad(fb.emitPtrAdd(target, index)), nil
	}
	return fb.emitIndex(target, index), nil
}

// emitIndex emits `index target, index` with the element type of target.
func (fb *functionBuilder) emitIndex(target, index mirValue) mirValue {
	id := fb.fn.NextValue()

	elementType := inferTypePlaceholder
	if elem, ok := types.ArrayElem(target.Type); ok {
		elementType = elem
	} else if _, value, ok := types.MapOf(target.Type); ok {
		elementType = value
	}

	inst := mir.Instruction{
		ID:   id,
		Op:   "index",
		Type: elementType,
		Operands: []mir.Operand{
			valueOperand(target.ID, target.Type),
			valueOperand(index.ID, index.Type),
		},
	}
	fb.block.Instructions = append(fb.block.Instructions, inst)
	return mirValue{ID: id, Type: elementType}
}

func mapBinaryOp(op string) string {
	switch op {
	case "+":
		return "add"
	case "-":
		return "sub"
	case "*":
		return "mul"
	case "/":
		return "div"
	case "%":
		return "mod"
	case "==":
		return "cmp.eq"
	case "!=":
		return "cmp.neq"
	case "<":
		return "cmp.lt"
	case "<=":
		return "cmp.lte"
	case ">":
		return "cmp.gt"
	case ">=":
		return "cmp.gte"
	case "&&":
		return "and"
	case "||":
		return "or"
	case "&":
		return "bitand"
	case "|":
		return "bitor"
	case "^":
		return "bitxor"
	case "<<":
		return "lshift"
	case ">>":
		return "rshift"
	default:
		return fmt.Sprintf("op.%s", op)
	}
}

func isComparison(op string) bool {
	switch op {
	case "==", "!=", "<", "<=", ">", ">=":
		return true
	default:
		return false
	}
}

func isLogical(op string) bool {
	return op == "&&" || op == "||"
}

// functionReturnType returns R for a function type "(A, B) -> R", or the
// inference placeholder.
func functionReturnType(funcType string) string {
	if _, result, ok := types.Func(funcType); ok {
		return result
	}
	return inferTypePlaceholder
}

func valueOperand(id mir.ValueID, typ string) mir.Operand {
	return mir.Operand{Kind: mir.OperandValue, Value: id, Type: typ}
}

func typeExprToString(t *ast.TypeExpr) string {
	if t == nil {
		return inferTypePlaceholder
	}

	if t.IsUnion {
		members := make([]string, len(t.Members))
		for i, m := range t.Members {
			members[i] = typeExprToString(m)
		}
		return strings.Join(members, " | ")
	}
	if t.IsOptional && t.OptionalType != nil {
		return typeExprToString(t.OptionalType) + "?"
	}

	// Handle function types: (param1, param2) -> returnType
	if t.IsFunction {
		paramTypes := make([]string, len(t.ParamTypes))
		for i, paramType := range t.ParamTypes {
			paramTypes[i] = typeExprToString(paramType)
		}
		returnType := typeExprToString(t.ReturnType)
		return types.FormatFunc(paramTypes, returnType)
	}

	if len(t.Args) == 0 {
		return t.Name
	}
	args := make([]string, len(t.Args))
	for i, arg := range t.Args {
		args[i] = typeExprToString(arg)
	}
	return buildGeneric(t.Name, args)
}

func buildGeneric(name string, args []string) string {
	if len(args) == 0 {
		return name
	}
	return fmt.Sprintf("%s<%s>", name, strings.Join(args, ","))
}

func (fb *functionBuilder) emitLambda(lambda *ast.LambdaExpr) (mirValue, error) {
	// Generate a unique name for the lambda function
	// Lambda names must be unique per module, not per enclosing function.
	lambdaName := fmt.Sprintf("lambda_%d", fb.mb.lambdaCount)
	fb.mb.lambdaCount++

	// The checker recorded the lambda's function type; parameters whose type
	// the context does not determine are int (docs/spec/semantics.md 5c).
	paramTypes, returnType, ok := types.Func(fb.mb.mirType(lambda.FuncType))
	if !ok || len(paramTypes) != len(lambda.Params) {
		paramTypes, returnType = make([]string, len(lambda.Params)), "int"
		for i := range paramTypes {
			paramTypes[i] = "int"
		}
	}

	// Identify captured variables from the enclosing scope
	capturedVars := fb.identifyCapturedVariables(lambda.Body, lambda.Params)

	// Create parameters for the lambda function (including captured variables)
	allParams := make([]mir.Param, len(lambda.Params)+len(capturedVars))

	// Add lambda parameters
	for i, param := range lambda.Params {
		allParams[i] = mir.Param{Name: param.Name, Type: paramTypes[i]}
	}

	// Add captured variables as parameters
	for i, capturedName := range capturedVars {
		allParams[len(lambda.Params)+i] = mir.Param{
			Name: fmt.Sprintf("_captured_%s", capturedName),
			Type: fb.env[capturedName].Type,
		}
	}

	// Create the lambda function
	lambdaFunc := mir.NewFunction(lambdaName, returnType, allParams)

	// Create a new function builder for the lambda
	lambdaBuilder := &functionBuilder{
		fn:    lambdaFunc,
		block: lambdaFunc.NewBlock("entry"),
		env:   make(map[string]symbol),
		sigs:  fb.sigs,
		mb:    fb.mb,
	}

	// Add lambda parameters to the environment
	for _, param := range lambdaFunc.Params {
		lambdaBuilder.env[param.Name] = symbol{Value: param.ID, Type: param.Type, Mutable: true}
	}

	// Map captured variables to their parameter names
	for _, capturedName := range capturedVars {
		capturedParamName := fmt.Sprintf("_captured_%s", capturedName)
		// Find the corresponding parameter
		for _, param := range lambdaFunc.Params {
			if param.Name == capturedParamName {
				// Map the original variable name to the captured parameter
				lambdaBuilder.env[capturedName] = symbol{Value: param.ID, Type: param.Type, Mutable: true}
				break
			}
		}
	}

	// Lower the lambda body
	bodyValue, err := lambdaBuilder.lowerExprAs(lambda.Body, returnType)
	if err != nil {
		return mirValue{}, err
	}

	// Add return statement
	lambdaBuilder.block.Terminator = mir.Terminator{
		Op:       "ret",
		Operands: []mir.Operand{valueOperand(bodyValue.ID, bodyValue.Type)},
	}

	// Create a closure that captures the variables
	// The function type should include both lambda parameters and captured variables
	allParamTypes := make([]string, len(paramTypes)+len(capturedVars))
	copy(allParamTypes, paramTypes)
	for i, name := range capturedVars {
		allParamTypes[len(paramTypes)+i] = fb.env[name].Type
	}

	id := fb.fn.NextValue()
	funcType := types.FormatFunc(allParamTypes, returnType)
	fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
		ID:   id,
		Op:   "func.ref",
		Type: funcType,
		Operands: []mir.Operand{
			{Kind: mir.OperandLiteral, Literal: lambdaName, Type: funcType},
		},
	})

	if err := lambdaBuilder.checkCaptures(); err != nil {
		return mirValue{}, err
	}
	fb.mb.lambdas = append(fb.mb.lambdas, lambdaFunc)

	if len(capturedVars) > 0 {
		info := lambdaCapture{span: lambda.SpanInfo, names: capturedVars}
		for _, name := range capturedVars {
			info.vars = append(info.vars, fb.env[name])
		}
		if fb.lambdaCaptures == nil {
			fb.lambdaCaptures = make(map[mir.ValueID]lambdaCapture)
		}
		fb.lambdaCaptures[id] = info
		// The body receives copies of the captured variables.
		for _, b := range lambdaFunc.Blocks {
			for _, inst := range b.Instructions {
				if inst.Op != "assign" || len(inst.Operands) == 0 || inst.Operands[0].Kind != mir.OperandValue {
					continue
				}
				for i, name := range capturedVars {
					if inst.Operands[0].Value == lambdaFunc.Params[len(lambda.Params)+i].ID {
						return mirValue{}, unsupported(lambda.SpanInfo, "return the new value from the lambda and assign it outside",
							"a lambda cannot assign to the captured variable %s", name)
					}
				}
			}
		}
	}

	return mirValue{ID: id, Type: funcType}, nil
}

// lambdaCapture describes a lambda that captures variables.
type lambdaCapture struct {
	span  lexer.Span
	names []string
	vars  []symbol
}

// checkCaptures rejects lambdas that capture variables and are used as values
// (passed, returned, stored, or bound to a second name). A function value is
// a plain function pointer with nowhere to keep the captured variables, so
// only a direct call through the lambda's own name can supply them.
func (fb *functionBuilder) checkCaptures() error {
	if len(fb.lambdaCaptures) == 0 {
		return nil
	}
	check := func(ops []mir.Operand) error {
		for _, op := range ops {
			if op.Kind != mir.OperandValue {
				continue
			}
			if l, ok := fb.lambdaCaptures[op.Value]; ok {
				names := strings.Join(l.names, ", ")
				return unsupported(l.span, fmt.Sprintf("pass %s as a parameter, or bind the lambda with let and call it by name", names),
					"this lambda captures %s, so it cannot be used as a value", names)
			}
		}
		return nil
	}
	for _, b := range fb.fn.Blocks {
		for _, inst := range b.Instructions {
			ops := inst.Operands
			if inst.Op == "func.call" {
				ops = ops[1:]
			}
			if err := check(ops); err != nil {
				return err
			}
		}
		if err := check(b.Terminator.Operands); err != nil {
			return err
		}
	}
	return nil
}

// identifyCapturedVariables returns the variables of the enclosing scope that
// the lambda body mentions, in order of first use.
func (fb *functionBuilder) identifyCapturedVariables(body ast.Expr, lambdaParams []ast.Param) []string {
	var captured []string
	seen := make(map[string]bool)
	var visit func(v reflect.Value, params map[string]bool)
	withParams := func(outer map[string]bool, ps []ast.Param) map[string]bool {
		inner := make(map[string]bool, len(outer)+len(ps))
		for name := range outer {
			inner[name] = true
		}
		for _, p := range ps {
			inner[p.Name] = true
		}
		return inner
	}
	visit = func(v reflect.Value, params map[string]bool) {
		switch v.Kind() {
		case reflect.Interface, reflect.Ptr:
			if v.IsNil() {
				return
			}
			switch n := v.Interface().(type) {
			case *ast.TypeExpr:
				return
			case *ast.IdentifierExpr:
				if _, isVar := fb.env[n.Name]; isVar && !params[n.Name] && !seen[n.Name] {
					seen[n.Name] = true
					captured = append(captured, n.Name)
				}
				return
			case *ast.LambdaExpr:
				visit(reflect.ValueOf(&n.Body).Elem(), withParams(params, n.Params))
				return
			}
			visit(v.Elem(), params)
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				if v.Type().Field(i).IsExported() {
					visit(v.Field(i), params)
				}
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				visit(v.Index(i), params)
			}
		}
	}
	visit(reflect.ValueOf(&body).Elem(), withParams(nil, lambdaParams))
	return captured
}

// emitCast handles type cast expressions: (type) expression
func (fb *functionBuilder) emitCast(expr *ast.CastExpr) (mirValue, error) {
	// An integer literal cast directly to an integer type becomes a constant
	// of that type (the checker has validated the range).
	if lit, neg, ok := ast.CastIntLiteral(expr); ok {
		targetType := fb.mb.typeString(expr.Type)
		if v, err := types.IntLiteralValue(lit.Value, targetType, neg); err == nil {
			id := fb.fn.NextValue()
			literal := strconv.FormatInt(v, 10)
			fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
				ID:       id,
				Op:       "const",
				Type:     targetType,
				Operands: []mir.Operand{{Kind: mir.OperandLiteral, Literal: literal, Type: targetType}},
			})
			return mirValue{ID: id, Type: targetType}, nil
		}
	}
	// Evaluate the expression being cast
	operand, err := fb.lowerExpr(expr.Expr)
	if err != nil {
		return mirValue{}, err
	}

	// Get the target type
	targetType := fb.mb.typeString(expr.Type)

	// For now, we'll use a simple approach where we just pass through the value
	// In a full implementation, we'd generate actual conversion instructions
	// based on the source and target types

	id := fb.fn.NextValue()

	// Create a cast instruction
	inst := mir.Instruction{
		ID:   id,
		Op:   "cast",
		Type: targetType,
		Operands: []mir.Operand{
			valueOperand(operand.ID, operand.Type),
		},
	}
	fb.block.Instructions = append(fb.block.Instructions, inst)

	return mirValue{ID: id, Type: targetType}, nil
}

// emitStringInterpolation converts string interpolation to a series of concatenations
func (fb *functionBuilder) emitStringInterpolation(expr *ast.StringInterpolationExpr) (mirValue, error) {
	if len(expr.Parts) == 0 {
		// Empty string
		id := fb.fn.NextValue()
		fb.block.Instructions = append(fb.block.Instructions, mir.Instruction{
			ID:   id,
			Op:   "const",
			Type: "string",
			Operands: []mir.Operand{
				{Kind: mir.OperandLiteral, Literal: "\"\"", Type: "string"},
			},
		})
		return mirValue{ID: id, Type: "string"}, nil
	}

	// Start with the first part
	var result mirValue
	for i, part := range expr.Parts {
		var partValue mirValue
		var err error

		if part.IsLiteral {
			// Create a string literal
			partValue, err = fb.emitLiteral(&ast.LiteralExpr{
				SpanInfo: part.Span,
				Kind:     ast.LiteralString,
				Value:    "\"" + part.Literal + "\"",
			})
		} else {
			// Evaluate the expression and convert to string if needed
			partValue, err = fb.lowerExpr(part.Expr)
			if err != nil {
				return mirValue{}, err
			}

			// strcat converts its operands to strings. A lone non-string part
			// ("${n}") has nothing to be concatenated with, so append it to
			// the empty string: an interpolation is always a string.
			if len(expr.Parts) == 1 && partValue.Type != "string" {
				empty, err := fb.emitLiteral(&ast.LiteralExpr{SpanInfo: part.Span, Kind: ast.LiteralString, Value: `""`})
				if err != nil {
					return mirValue{}, err
				}
				return fb.emitStringConcatenation(empty, partValue)
			}
		}

		if err != nil {
			return mirValue{}, err
		}

		if i == 0 {
			// First part - this is our initial result
			result = partValue
		} else {
			// Concatenate with previous result
			result, err = fb.emitStringConcatenation(result, partValue)
			if err != nil {
				return mirValue{}, err
			}
		}
	}

	return result, nil
}

// emitStringConcatenation emits a string concatenation instruction
func (fb *functionBuilder) emitStringConcatenation(left, right mirValue) (mirValue, error) {
	id := fb.fn.NextValue()
	inst := mir.Instruction{
		ID:   id,
		Op:   "strcat",
		Type: "string",
		Operands: []mir.Operand{
			valueOperand(left.ID, left.Type),
			valueOperand(right.ID, right.Type),
		},
	}
	fb.block.Instructions = append(fb.block.Instructions, inst)
	return mirValue{ID: id, Type: "string"}, nil
}
