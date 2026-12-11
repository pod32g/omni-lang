package lsp

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/omni-lang/omni/internal/ast"
	"github.com/omni-lang/omni/internal/lexer"
)

// Navigation (symbols, definition, hover) works on the parsed AST of the open
// document only, before import merging.

// typeString renders a type expression in OmniLang syntax.
func typeString(t *ast.TypeExpr) string {
	if t == nil {
		return ""
	}
	switch {
	case t.IsFunction:
		params := make([]string, len(t.ParamTypes))
		for i, p := range t.ParamTypes {
			params[i] = typeString(p)
		}
		return "(" + strings.Join(params, ", ") + ") -> " + typeString(t.ReturnType)
	case t.IsUnion:
		members := make([]string, len(t.Members))
		for i, m := range t.Members {
			members[i] = typeString(m)
		}
		return strings.Join(members, " | ")
	case t.IsOptional && t.OptionalType != nil:
		return typeString(t.OptionalType) + "?"
	}
	if len(t.Args) == 0 {
		return t.Name
	}
	args := make([]string, len(t.Args))
	for i, a := range t.Args {
		args[i] = typeString(a)
	}
	return t.Name + "<" + strings.Join(args, ", ") + ">"
}

func funcSignature(f *ast.FuncDecl) string {
	var b strings.Builder
	if f.IsExtern {
		b.WriteString("extern ")
	}
	if f.IsAsync {
		b.WriteString("async ")
	}
	b.WriteString("func ")
	b.WriteString(f.Name)
	if len(f.TypeParams) > 0 {
		names := make([]string, len(f.TypeParams))
		for i, tp := range f.TypeParams {
			names[i] = tp.Name
		}
		b.WriteString("<" + strings.Join(names, ", ") + ">")
	}
	params := make([]string, len(f.Params))
	for i, p := range f.Params {
		params[i] = p.Name + ":" + typeString(p.Type)
	}
	b.WriteString("(" + strings.Join(params, ", ") + ")")
	if f.Return != nil {
		b.WriteString(":" + typeString(f.Return))
	}
	return b.String()
}

func structText(d *ast.StructDecl) string {
	var b strings.Builder
	b.WriteString("struct " + d.Name)
	if len(d.TypeParams) > 0 {
		names := make([]string, len(d.TypeParams))
		for i, tp := range d.TypeParams {
			names[i] = tp.Name
		}
		b.WriteString("<" + strings.Join(names, ", ") + ">")
	}
	b.WriteString(" {\n")
	for _, f := range d.Fields {
		b.WriteString("    " + f.Name + ":" + typeString(f.Type) + "\n")
	}
	b.WriteString("}")
	return b.String()
}

func enumText(d *ast.EnumDecl) string {
	names := make([]string, len(d.Variants))
	for i, v := range d.Variants {
		names[i] = v.Name
	}
	return "enum " + d.Name + " { " + strings.Join(names, ", ") + " }"
}

// documentSymbols lists the top-level declarations of mod.
func documentSymbols(mod *ast.Module, lines []string) []DocumentSymbol {
	syms := []DocumentSymbol{}
	for _, decl := range mod.Decls {
		var sym DocumentSymbol
		switch d := decl.(type) {
		case *ast.FuncDecl:
			sym = DocumentSymbol{Name: d.Name, Kind: SymbolFunction, Detail: funcSignature(d)}
		case *ast.StructDecl:
			sym = DocumentSymbol{Name: d.Name, Kind: SymbolStruct, Detail: "struct"}
			for _, f := range d.Fields {
				r := spanRange(lines, f.Span)
				sym.Children = append(sym.Children, DocumentSymbol{Name: f.Name, Kind: SymbolField, Detail: typeString(f.Type), Range: r, SelectionRange: r})
			}
		case *ast.EnumDecl:
			sym = DocumentSymbol{Name: d.Name, Kind: SymbolEnum, Detail: "enum"}
			for _, v := range d.Variants {
				r := spanRange(lines, v.Span)
				sym.Children = append(sym.Children, DocumentSymbol{Name: v.Name, Kind: SymbolEnumMember, Range: r, SelectionRange: r})
			}
		case *ast.LetDecl:
			sym = DocumentSymbol{Name: d.Name, Kind: SymbolConstant, Detail: globalType(d.Type, d.Value)}
		case *ast.VarDecl:
			sym = DocumentSymbol{Name: d.Name, Kind: SymbolVariable, Detail: globalType(d.Type, d.Value)}
		case *ast.TypeAliasDecl:
			sym = DocumentSymbol{Name: d.Name, Kind: SymbolClass, Detail: "type = " + typeString(d.Type)}
		default:
			continue
		}
		sym.Range = spanRange(lines, decl.Span())
		sym.SelectionRange = spanRange(lines, nameSpan(lines, decl.Span(), sym.Name))
		syms = append(syms, sym)
	}
	return syms
}

func globalType(t *ast.TypeExpr, v ast.Expr) string {
	if t != nil {
		return typeString(t)
	}
	return literalType(v)
}

// literalType infers the type of simple initialisers (literals, struct
// literals, casts); "" when it is not obvious from the syntax.
func literalType(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.LiteralExpr:
		switch v.Kind {
		case ast.LiteralInt, ast.LiteralHex, ast.LiteralBinary:
			return "int"
		case ast.LiteralFloat:
			return "float"
		case ast.LiteralString:
			return "string"
		case ast.LiteralBool:
			return "bool"
		case ast.LiteralChar:
			return "char"
		}
	case *ast.StructLiteralExpr:
		return v.TypeName
	case *ast.CastExpr:
		return typeString(v.Type)
	case *ast.StringInterpolationExpr:
		return "string"
	}
	return ""
}

// ---------------------------------------------------------------- AST walk

var spanType = reflect.TypeOf(lexer.Span{})

// walk visits every AST node below n in source order, passing the stack of
// enclosing nodes (outermost first). It uses reflection so new node types are
// traversed without changes here.
func walk(n ast.Node, visit func(n ast.Node, stack []ast.Node)) {
	var rec func(v reflect.Value, stack []ast.Node)
	rec = func(v reflect.Value, stack []ast.Node) {
		switch v.Kind() {
		case reflect.Interface:
			if !v.IsNil() {
				rec(v.Elem(), stack)
			}
		case reflect.Ptr:
			if v.IsNil() {
				return
			}
			if node, ok := v.Interface().(ast.Node); ok {
				visit(node, stack)
				stack = append(stack, node)
			}
			rec(v.Elem(), stack)
		case reflect.Struct:
			if v.Type() == spanType {
				return
			}
			for i := 0; i < v.NumField(); i++ {
				if v.Type().Field(i).IsExported() {
					rec(v.Field(i), stack)
				}
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				rec(v.Index(i), stack)
			}
		}
	}
	rec(reflect.ValueOf(n), nil)
}

// ------------------------------------------------------------- resolution

// symbolRef is what a position in the document refers to.
type symbolRef struct {
	name     string
	declSpan lexer.Span // span of the declaring construct
	nameSpan lexer.Span // span of the declared name
	hover    string     // markdown code block body
}

// localDecl is a variable or parameter declaration inside a function.
type localDecl struct {
	ref   symbolRef
	scope lexer.Span // where the name is visible
}

// topLevel returns the top-level declaration named name.
func topLevel(mod *ast.Module, lines []string, name string) (symbolRef, bool) {
	for _, decl := range mod.Decls {
		ref := symbolRef{declSpan: decl.Span()}
		switch d := decl.(type) {
		case *ast.FuncDecl:
			ref.name, ref.hover = d.Name, funcSignature(d)
		case *ast.StructDecl:
			ref.name, ref.hover = d.Name, structText(d)
		case *ast.EnumDecl:
			ref.name, ref.hover = d.Name, enumText(d)
		case *ast.LetDecl:
			ref.name, ref.hover = d.Name, varText("let", d.Name, globalType(d.Type, d.Value))
		case *ast.VarDecl:
			ref.name, ref.hover = d.Name, varText("var", d.Name, globalType(d.Type, d.Value))
		case *ast.TypeAliasDecl:
			ref.name, ref.hover = d.Name, "type "+d.Name+" = "+typeString(d.Type)
		default:
			continue
		}
		if ref.name == name {
			ref.nameSpan = nameSpan(lines, ref.declSpan, name)
			return ref, true
		}
	}
	return symbolRef{}, false
}

func varText(kind, name, typ string) string {
	if typ == "" {
		return kind + " " + name
	}
	return kind + " " + name + ":" + typ
}

// localDecls collects the parameters and local variables of the function or
// lambda fn with their scopes.
func localDecls(mod *ast.Module, fn ast.Node, lines []string) []localDecl {
	var out []localDecl
	fnSpan := fn.Span()
	addParams := func(params []ast.Param, scope lexer.Span) {
		for _, p := range params {
			out = append(out, localDecl{
				ref:   symbolRef{name: p.Name, declSpan: p.Span, nameSpan: p.Span, hover: "(parameter) " + p.Name + ":" + typeString(p.Type)},
				scope: scope,
			})
		}
	}
	switch f := fn.(type) {
	case *ast.FuncDecl:
		addParams(f.Params, fnSpan)
	case *ast.LambdaExpr:
		addParams(f.Params, fnSpan)
	}
	walk(fn, func(n ast.Node, stack []ast.Node) {
		// The scope of a local is the innermost enclosing block or for
		// statement, from the declaration to its end.
		scope := fnSpan
		for i := len(stack) - 1; i >= 0; i-- {
			if _, ok := stack[i].(*ast.BlockStmt); ok {
				scope = stack[i].Span()
				break
			}
			if _, ok := stack[i].(*ast.ForStmt); ok {
				scope = stack[i].Span()
				break
			}
		}
		switch d := n.(type) {
		case *ast.BindingStmt:
			kind := "let"
			if d.Mutable {
				kind = "var"
			}
			typ := typeString(d.Type)
			if typ == "" {
				typ = inferType(mod, d.Value)
			}
			ns := nameSpan(lines, d.SpanInfo, d.Name)
			out = append(out, localDecl{ref: symbolRef{name: d.Name, declSpan: d.SpanInfo, nameSpan: ns, hover: varText(kind, d.Name, typ)}, scope: lexer.Span{Start: d.SpanInfo.Start, End: scope.End}})
		case *ast.ShortVarDeclStmt:
			typ := typeString(d.Type)
			if typ == "" {
				typ = inferType(mod, d.Value)
			}
			ns := nameSpan(lines, d.SpanInfo, d.Name)
			out = append(out, localDecl{ref: symbolRef{name: d.Name, declSpan: d.SpanInfo, nameSpan: ns, hover: varText("var", d.Name, typ)}, scope: lexer.Span{Start: d.SpanInfo.Start, End: scope.End}})
		case *ast.ForStmt:
			if d.IsRange && d.Target != nil {
				out = append(out, localDecl{ref: symbolRef{name: d.Target.Name, declSpan: d.Target.SpanInfo, nameSpan: d.Target.SpanInfo, hover: varText("let", d.Target.Name, elementType(mod, d.Iterable))}, scope: d.SpanInfo})
			}
		case *ast.LambdaExpr:
			addParams(d.Params, d.SpanInfo)
		}
	})
	return out
}

// inferType gives the type of an initialiser when it follows from the syntax
// or from a top-level declaration: literals, struct literals, casts, calls of
// top-level functions, and top-level globals.
func inferType(mod *ast.Module, e ast.Expr) string {
	if t := literalType(e); t != "" {
		return t
	}
	switch v := e.(type) {
	case *ast.CallExpr:
		if id, ok := v.Callee.(*ast.IdentifierExpr); ok {
			for _, d := range mod.Decls {
				if f, ok := d.(*ast.FuncDecl); ok && f.Name == id.Name {
					if f.Return == nil {
						return "void"
					}
					return typeString(f.Return)
				}
			}
		}
	case *ast.BinaryExpr:
		switch v.Op {
		case "==", "!=", "<", "<=", ">", ">=", "&&", "||":
			return "bool"
		}
		return inferType(mod, v.Left)
	case *ast.ArrayLiteralExpr:
		if len(v.Elements) > 0 {
			if t := inferType(mod, v.Elements[0]); t != "" {
				return "array<" + t + ">"
			}
		}
	}
	return ""
}

func elementType(mod *ast.Module, iterable ast.Expr) string {
	t := inferType(mod, iterable)
	if strings.HasPrefix(t, "array<") && strings.HasSuffix(t, ">") {
		return t[len("array<") : len(t)-1]
	}
	return ""
}

// resolve finds what the position p refers to: a declaration name, an
// identifier (local, parameter or top-level), a type name, or the type name
// of a struct literal.
func resolve(mod *ast.Module, lines []string, p lexer.Position) (symbolRef, bool) {
	// The innermost function or lambda around p, and the identifier, type
	// expression or struct literal under p.
	var fns []ast.Node
	var ident *ast.IdentifierExpr
	var typeName string
	walk(mod, func(n ast.Node, stack []ast.Node) {
		switch v := n.(type) {
		case *ast.FuncDecl, *ast.LambdaExpr:
			if containsIncl(n.Span(), p) {
				fns = append(fns, n)
			}
		case *ast.IdentifierExpr:
			if containsIncl(v.SpanInfo, p) {
				ident = v
			}
		case *ast.TypeExpr:
			if !v.IsFunction && !v.IsUnion && containsIncl(nameSpan(lines, v.SpanInfo, v.Name), p) {
				typeName = v.Name
			}
		case *ast.StructLiteralExpr:
			if containsIncl(nameSpan(lines, v.SpanInfo, v.TypeName), p) {
				typeName = v.TypeName
			}
		}
	})

	if ident != nil {
		name := ident.Name
		for i := len(fns) - 1; i >= 0; i-- {
			var best *localDecl
			for _, d := range localDecls(mod, fns[i], lines) {
				d := d
				if d.ref.name != name || !containsIncl(d.scope, p) || before(p, d.ref.nameSpan.Start) {
					continue
				}
				if best == nil || before(best.ref.declSpan.Start, d.ref.declSpan.Start) {
					best = &d
				}
			}
			if best != nil {
				return best.ref, true
			}
		}
		return topLevel(mod, lines, name)
	}
	if typeName != "" {
		return topLevel(mod, lines, typeName)
	}
	// On a declaration's own name.
	for _, fn := range fns {
		for _, d := range localDecls(mod, fn, lines) {
			if containsIncl(d.ref.nameSpan, p) {
				return d.ref, true
			}
		}
	}
	for _, decl := range mod.Decls {
		name := declName(decl)
		if name != "" && containsIncl(nameSpan(lines, decl.Span(), name), p) {
			return topLevel(mod, lines, name)
		}
	}
	return symbolRef{}, false
}

func declName(d ast.Decl) string {
	switch v := d.(type) {
	case *ast.FuncDecl:
		return v.Name
	case *ast.StructDecl:
		return v.Name
	case *ast.EnumDecl:
		return v.Name
	case *ast.LetDecl:
		return v.Name
	case *ast.VarDecl:
		return v.Name
	case *ast.TypeAliasDecl:
		return v.Name
	}
	return ""
}

func hoverMarkdown(ref symbolRef) string {
	return fmt.Sprintf("```omni\n%s\n```", ref.hover)
}
