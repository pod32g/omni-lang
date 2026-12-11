package mir

import "fmt"

// ValueID uniquely identifies an SSA value produced within a function.
type ValueID int

// InvalidValue is used when an instruction does not define a result.
const InvalidValue ValueID = -1

// String renders the SSA value name (e.g. %0).
func (v ValueID) String() string {
	if v == InvalidValue {
		return "<invalid>"
	}
	return fmt.Sprintf("%%%d", int(v))
}

// Module contains the MIR for an OmniLang compilation unit.
type Module struct {
	Structs   []Struct
	Globals   []Global
	Functions []*Function
}

// Struct describes a struct type declared in the program, with its fields in
// declaration order (which backends with C-compatible layout preserve).
// Field types use the same spelling as other MIR types; generic structs list
// their type parameters, which appear as field types.
type Struct struct {
	Name       string
	TypeParams []string
	Fields     []StructField
}

// StructField is one field of a Struct.
type StructField struct {
	Name string
	Type string
}

// FindStruct returns the struct with the given name.
func (m *Module) FindStruct(name string) (*Struct, bool) {
	for i := range m.Structs {
		if m.Structs[i].Name == name {
			return &m.Structs[i], true
		}
	}
	return nil, false
}

// Global is a module-level variable. Functions access it only through the
// `global.load` and `global.store` instructions, whose first operand is a
// literal holding the global's Name.
type Global struct {
	Name    string
	Type    string
	Mutable bool // `var` (true) or `let` (false)
	// Init is the initial value as a const literal of Type (e.g. "42", "-1",
	// "true", "1.5", "\"text\""), or "" for the type's zero value.
	Init string
}

// FindGlobal returns the global with the given name.
func (m *Module) FindGlobal(name string) (Global, bool) {
	for _, g := range m.Globals {
		if g.Name == name {
			return g, true
		}
	}
	return Global{}, false
}

// Function represents a lowered function in SSA form.
type Function struct {
	Name       string
	ReturnType string
	Params     []Param
	Blocks     []*BasicBlock
	// Extern marks a declaration of an external (C-ABI) symbol; extern
	// functions have no blocks and are skipped by all MIR passes.
	Extern bool

	nextValue ValueID
}

// Param captures a function parameter and its SSA value.
type Param struct {
	Name string
	Type string
	ID   ValueID
}

// BasicBlock groups a sequence of instructions terminated by a control-flow edge.
type BasicBlock struct {
	Name         string
	Instructions []Instruction
	Terminator   Terminator
}

// Instruction captures a single SSA instruction.
type Instruction struct {
	ID       ValueID
	Op       string
	Type     string
	Operands []Operand
}

// Terminator marks the end of a basic block.
type Terminator struct {
	Op       string
	Operands []Operand
}

// OperandKind distinguishes literal and SSA value operands.
type OperandKind int

const (
	OperandValue OperandKind = iota
	OperandLiteral
)

// Operand references either another SSA value or a literal constant.
type Operand struct {
	Kind    OperandKind
	Value   ValueID
	Literal string
	Type    string
}

// NewFunction constructs an empty function with the provided signature.
func NewFunction(name, returnType string, params []Param) *Function {
	fn := &Function{Name: name, ReturnType: returnType, Params: params, Blocks: []*BasicBlock{}}
	var next ValueID
	for i := range params {
		params[i].ID = next
		next++
	}
	fn.nextValue = next
	fn.Params = params
	return fn
}

// NewBlock appends a block to the function.
func (f *Function) NewBlock(name string) *BasicBlock {
	block := &BasicBlock{Name: name}
	f.Blocks = append(f.Blocks, block)
	return block
}

// NextValue allocates a fresh SSA value identifier for the function.
func (f *Function) NextValue() ValueID {
	id := f.nextValue
	f.nextValue++
	return id
}

// HasTerminator reports whether the basic block already has a terminator.
func (b *BasicBlock) HasTerminator() bool {
	return b.Terminator.Op != ""
}
