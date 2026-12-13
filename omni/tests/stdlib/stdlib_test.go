// Package stdlib inventories the standard library: for every public function
// declared in omni/std it determines how each backend provides it.
//
//	go test ./tests/stdlib                            # policy check (fast)
//	OMNI_STDLIB_INVENTORY=1 go test ./tests/stdlib    # + probes, writes docs/STDLIB.md
package stdlib

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/omni-lang/omni/internal/ast"
	cbackend "github.com/omni-lang/omni/internal/backend/c"
	"github.com/omni-lang/omni/internal/compiler"
	"github.com/omni-lang/omni/internal/moduleloader"
)

// Status of a std function on one backend.
const (
	Runtime       = "runtime"       // C runtime function / VM intrinsic
	OmniLang      = "omnilang"      // real OmniLang body compiled/executed
	Stub          = "stub"          // placeholder body runs silently
	Unimplemented = "unimplemented" // @unimplemented: compile-time error
	Missing       = "missing"       // probe program does not compile/link
)

type stdFunc struct {
	Module, Name, Signature string
	Decl                    *ast.FuncDecl
	Placeholder             bool // body only returns a default value / its input, or ignores a parameter
	Tag                     moduleloader.Unimplemented
	Tagged                  bool
	VM, C                   string
	CRuntime                string // C runtime function, if any
	Probe                   string // probe result notes (inventory mode)
}

func (f *stdFunc) Qualified() string { return f.Module + "." + f.Name }

var root = func() string { r, _ := filepath.Abs("../.."); return r }()

// stdModules lists the std modules by import path, following the module
// loader's file layout (std/io/print.omni, std/<m>/<m>.omni, std/std.omni).
func stdModules(t *testing.T) []string {
	mods := []string{"std"}
	entries, err := os.ReadDir(filepath.Join(root, "std"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		file := e.Name() + ".omni"
		if e.Name() == "io" {
			file = "print.omni"
		}
		if _, err := os.Stat(filepath.Join(root, "std", e.Name(), file)); err == nil {
			mods = append(mods, "std."+e.Name())
		}
	}
	sort.Strings(mods)
	return mods
}

var vmIntrinsicRe = regexp.MustCompile(`"(std\.[A-Za-z0-9_.]+)"`)

// vmIntrinsics extracts the names handled natively by the VM (execIntrinsic's
// switch and the stdIntrinsics table).
func vmIntrinsics(t *testing.T) map[string]bool {
	out := map[string]bool{}
	files, _ := filepath.Glob(filepath.Join(root, "internal", "vm", "*.go"))
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(src), "\n") {
			t := strings.TrimSpace(line)
			// `case "std.x.y":` in execIntrinsic, `"std.x.y": func...` in
			// the stdIntrinsics table.
			if !strings.HasPrefix(t, "case ") && !(strings.HasPrefix(t, `"std.`) && strings.Contains(t, `":`)) {
				continue
			}
			for _, m := range vmIntrinsicRe.FindAllStringSubmatch(line, -1) {
				out[m[1]] = true
			}
		}
	}
	return out
}

// isPlaceholder reports whether a body only produces a default value: empty,
// or a single `return` of a literal, an empty collection, or a parameter.
func isPlaceholder(fn *ast.FuncDecl) bool {
	if fn.IsExtern {
		return false
	}
	var ret ast.Expr
	switch {
	case fn.ExprBody != nil:
		ret = fn.ExprBody
	case fn.Body == nil || len(fn.Body.Statements) == 0:
		return true
	case len(fn.Body.Statements) == 1:
		rs, ok := fn.Body.Statements[0].(*ast.ReturnStmt)
		if !ok {
			return false
		}
		ret = rs.Value
	default:
		return false
	}
	switch e := ret.(type) {
	case nil:
		return true
	case *ast.LiteralExpr:
		return true
	case *ast.ArrayLiteralExpr:
		for _, el := range e.Elements {
			if _, lit := el.(*ast.LiteralExpr); !lit {
				return false
			}
		}
		return true
	case *ast.MapLiteralExpr:
		return len(e.Entries) == 0
	case *ast.StructLiteralExpr:
		for _, f := range e.Fields {
			if _, lit := f.Expr.(*ast.LiteralExpr); !lit {
				return false
			}
		}
		return true
	case *ast.UnaryExpr:
		_, lit := e.Expr.(*ast.LiteralExpr)
		return lit
	case *ast.IdentifierExpr:
		for _, p := range fn.Params {
			if p.Name == e.Name {
				return true
			}
		}
	}
	return false
}

// unusedParameter returns the name of a parameter that the body of fn does not
// mention: whatever the caller passes, the result is the same.
func unusedParameter(fn *ast.FuncDecl) string {
	used := map[string]bool{}
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Interface, reflect.Pointer:
			if !v.IsNil() {
				if id, ok := v.Interface().(*ast.IdentifierExpr); ok {
					used[strings.Split(id.Name, ".")[0]] = true
				}
				walk(v.Elem())
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				walk(v.Index(i))
			}
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				walk(v.Field(i))
			}
		}
	}
	walk(reflect.ValueOf(&fn.Body))
	walk(reflect.ValueOf(&fn.ExprBody))
	for _, p := range fn.Params {
		if !used[p.Name] {
			return p.Name
		}
	}
	return ""
}

func typeString(t *ast.TypeExpr) string {
	switch {
	case t == nil:
		return "void"
	case t.IsUnion:
		parts := make([]string, len(t.Members))
		for i, m := range t.Members {
			parts[i] = typeString(m)
		}
		return strings.Join(parts, " | ")
	case t.IsFunction:
		parts := make([]string, len(t.ParamTypes))
		for i, m := range t.ParamTypes {
			parts[i] = typeString(m)
		}
		return "(" + strings.Join(parts, ", ") + ") -> " + typeString(t.ReturnType)
	case len(t.Args) > 0:
		parts := make([]string, len(t.Args))
		for i, m := range t.Args {
			parts[i] = typeString(m)
		}
		return t.Name + "<" + strings.Join(parts, ",") + ">"
	}
	return t.Name
}

func signature(fn *ast.FuncDecl) string {
	params := make([]string, len(fn.Params))
	for i, p := range fn.Params {
		params[i] = p.Name + ":" + typeString(p.Type)
	}
	return fmt.Sprintf("(%s):%s", strings.Join(params, ", "), typeString(fn.Return))
}

// ignoresParameter reports whether the definition of the C function name has a
// "(void)parameter;": it says it cannot do what its caller asks for.
func ignoresParameter(source, name string) bool {
	def := regexp.MustCompile(`(?ms)^[a-z][\w *]*\b` + regexp.QuoteMeta(name) + `\([^)]*\) \{\n.*?^\}`).FindString(source)
	return regexp.MustCompile(`\(void\)\s*\w+;`).MatchString(def)
}

func inventory(t *testing.T) []*stdFunc {
	loader := moduleloader.NewModuleLoader()
	loader.AddSearchPath(root)
	intrinsics := vmIntrinsics(t)
	var out []*stdFunc
	for _, mod := range stdModules(t) {
		m, err := loader.LoadModule(strings.Split(mod, "."))
		if err != nil {
			t.Fatalf("load %s: %v", mod, err)
		}
		for _, d := range m.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || strings.HasPrefix(fn.Name, "_") {
				continue
			}
			f := &stdFunc{Module: mod, Name: fn.Name, Decl: fn, Signature: signature(fn), Placeholder: isPlaceholder(fn) || unusedParameter(fn) != ""}
			out = append(out, f)
		}
	}
	tags := loader.Unimplemented()
	runtimeC, err := os.ReadFile(filepath.Join(root, "runtime", "omni_rt.c"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range out {
		f.Tag, f.Tagged = tags[f.Qualified()]
		body := OmniLang
		if f.Placeholder {
			body = Stub
		}
		switch {
		case f.Tagged && f.Tag.Applies("vm"):
			f.VM = Unimplemented
		case intrinsics[f.Qualified()]:
			f.VM = Runtime
		default:
			f.VM = body
		}
		c, runtime := cbackend.StdRuntimeFunction(f.Qualified())
		switch {
		case f.Tagged && f.Tag.Applies("c"):
			f.C = Unimplemented
		case runtime:
			f.C, f.CRuntime = Runtime, c
			if ignoresParameter(string(runtimeC), c) {
				f.C = Stub
			}
		default:
			f.C = body
		}
	}
	return out
}

// TestNoSilentStubs is the std policy: a std function either works on both
// backends or is tagged @unimplemented (calling it is a compile error).
func TestNoSilentStubs(t *testing.T) {
	var bad []string
	for _, f := range inventory(t) {
		if f.VM == Stub || f.C == Stub {
			bad = append(bad, fmt.Sprintf("%s%s (vm %s, c %s)", f.Qualified(), f.Signature, f.VM, f.C))
		}
	}
	if len(bad) > 0 {
		t.Errorf("%d std functions run a placeholder body on some backend; implement them on both backends or tag them // @unimplemented:\n  %s",
			len(bad), strings.Join(bad, "\n  "))
	}
}

// TestInventory probes every std function on both backends and writes
// docs/STDLIB.md. Opt-in: OMNI_STDLIB_INVENTORY=1 (compiles ~400 programs).
func TestInventory(t *testing.T) {
	if os.Getenv("OMNI_STDLIB_INVENTORY") != "1" {
		t.Skip("set OMNI_STDLIB_INVENTORY=1 to probe every std function and regenerate docs/STDLIB.md")
	}
	omnic := os.Getenv("OMNI_INVENTORY_OMNIC") // probe another build (e.g. an older one)
	if omnic == "" {
		omnic = filepath.Join(t.TempDir(), "omnic")
		build := exec.Command("go", "build", "-o", omnic, "./cmd/omnic")
		build.Dir = root
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build omnic: %v\n%s", err, out)
		}
	}
	funcs := inventory(t)
	dir := t.TempDir()
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, f := range funcs {
		if f.Tagged && f.Tag.Backend == "" {
			continue
		}
		src, ok := probeProgram(f)
		if !ok {
			f.Probe = "not probed (argument types)"
			continue
		}
		wg.Add(1)
		go func(i int, f *stdFunc) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			path := filepath.Join(dir, fmt.Sprintf("probe%d.omni", i))
			if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
				t.Error(err)
				return
			}
			for _, be := range []string{"vm", "c"} {
				if f.Tagged && f.Tag.Applies(be) {
					continue
				}
				args := []string{"-backend", be, "-emit", "exe", "-o", path + "." + be, path}
				if be == "vm" {
					args = []string{"-backend", "vm", "-emit", "mir", "-o", path + ".mir", path}
				}
				cmd := exec.Command(omnic, args...)
				cmd.Dir = root
				cmd.Env = append(os.Environ(), "OMNI_STD_PATH="+root)
				if out, err := cmd.CombinedOutput(); err != nil {
					msg := firstError(string(out))
					if be == "vm" {
						f.VM = Missing
					} else {
						f.C = Missing
					}
					f.Probe += be + ": " + msg + " "
				}
			}
		}(i, f)
	}
	wg.Wait()
	if err := os.WriteFile(filepath.Join(root, "..", "docs", "STDLIB.md"), []byte(render(funcs)), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Log(summary(funcs))
}

func firstError(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(line, "error"); i >= 0 {
			line = strings.TrimSpace(line[i:])
			if len(line) > 90 {
				line = line[:90] + "..."
			}
			return strings.ReplaceAll(line, "|", "/")
		}
	}
	return "failed"
}

// probeArg returns an argument expression of the given type.
func probeArg(t string) (string, bool) {
	t = strings.ReplaceAll(t, " ", "")
	switch t {
	case "int", "T":
		return "1", true
	case "long":
		return "(long)1", true
	case "byte":
		return "(byte)1", true
	case "float", "double":
		return "1.5", true
	case "bool":
		return "true", true
	case "char":
		return "'a'", true
	case "string":
		return `"a,b"`, true
	case "array<int>", "array<T>", "[]<int>":
		return "[1, 2]", true
	case "array<string>":
		return `["a", "b"]`, true
	case "map<string,int>":
		return `{"a": 1}`, true
	case "map<string,string>":
		return `{"a": "b"}`, true
	}
	return "", false
}

func probeProgram(f *stdFunc) (string, bool) {
	args := make([]string, len(f.Decl.Params))
	body := ""
	for i, p := range f.Decl.Params {
		pt := strings.ReplaceAll(typeString(p.Type), " ", "")
		a, ok := probeArg(pt)
		if !ok {
			return "", false
		}
		// Typed variables: generic array<T> parameters do not accept literals
		// (typed []<int>) yet.
		if strings.HasPrefix(pt, "array<") || strings.HasPrefix(pt, "map<") {
			concrete := strings.ReplaceAll(pt, "<T>", "<int>")
			body += fmt.Sprintf("    let a%d:%s = %s\n", i, concrete, a)
			a = fmt.Sprintf("a%d", i)
		}
		args[i] = a
	}
	call := fmt.Sprintf("%s(%s)", f.Qualified(), strings.Join(args, ", "))
	body += "    " + call + "\n"
	if f.Decl.Return != nil {
		body = strings.TrimSuffix(body, "    "+call+"\n") + "    let r = " + call + "\n"
	}
	return "import std\n\nfunc main():int {\n" + body + "    return 0\n}\n", true
}

func summary(funcs []*stdFunc) string {
	count := func(get func(*stdFunc) string) map[string]int {
		m := map[string]int{}
		for _, f := range funcs {
			m[get(f)]++
		}
		return m
	}
	line := func(name string, m map[string]int) string {
		return fmt.Sprintf("| %s | %d | %d | %d | %d | %d |", name, m[Runtime], m[OmniLang], m[Stub], m[Unimplemented], m[Missing])
	}
	return strings.Join([]string{
		fmt.Sprintf("%d public std functions.", len(funcs)),
		"",
		"| Backend | runtime | omnilang | stub | unimplemented | missing |",
		"|---|---|---|---|---|---|",
		line("VM (omnir)", count(func(f *stdFunc) string { return f.VM })),
		line("C (omnic)", count(func(f *stdFunc) string { return f.C })),
	}, "\n")
}

func render(funcs []*stdFunc) string {
	var b strings.Builder
	b.WriteString(`# Standard library inventory

Generated by ` + "`OMNI_STDLIB_INVENTORY=1 go test ./tests/stdlib`" + ` (in ` + "`omni/`" + `). Do not
edit by hand.

Status per backend:

* **runtime**: implemented natively, as a VM intrinsic or a C runtime function
  (the C column names it).
* **omnilang**: implemented by the OmniLang body in ` + "`omni/std`" + `, executed by the VM
  and compiled into C programs that use it.
* **unimplemented**: tagged ` + "`// @unimplemented`" + ` in ` + "`omni/std`" + `. Using it is a
  compile-time error ("std.x.y is not implemented yet").
* **stub**: the placeholder body runs silently. The policy test
  (` + "`go test ./tests/stdlib`" + `) fails if any function has this status.
* **missing**: a probe program calling the function with sample arguments
  does not compile or link on that backend (details in the last column).

The probe only checks that a call compiles and links. Behaviour is covered by
` + "`tests/differential`" + ` and the std tests.

`)
	b.WriteString(summary(funcs))
	b.WriteString("\n")
	module := ""
	for _, f := range funcs {
		if f.Module != module {
			module = f.Module
			fmt.Fprintf(&b, "\n## %s\n\n| Function | Signature | VM | C | Notes |\n|---|---|---|---|---|\n", module)
		}
		notes := strings.TrimSpace(f.Probe)
		if f.Tagged && f.Tag.Reason != "" {
			notes = strings.TrimSpace(f.Tag.Reason + " " + notes)
		}
		c := f.C
		if f.CRuntime != "" && !strings.HasPrefix(f.CRuntime, "(") {
			c += " `" + f.CRuntime + "`"
		}
		fmt.Fprintf(&b, "| `%s` | `%s` | %s | %s | %s |\n", f.Name, strings.ReplaceAll(f.Signature, "|", "\\|"), f.VM, c, notes)
	}
	return b.String()
}

// TestUnimplementedIsACompileError: calling a std function tagged
// @unimplemented fails at compile time on the backends the tag covers, also
// when the call goes through another std function or an import alias.
func TestUnimplementedIsACompileError(t *testing.T) {
	t.Setenv("OMNI_STD_PATH", root)
	cases := []struct {
		src      string
		vm, c    bool // compile error expected
		contains string
	}{
		{"import std\nfunc main():int {\n  let s = std.collections.set_create()\n  return 0\n}\n", true, true, "std.collections.set_create is not implemented yet"},
		{"import std\nfunc main():int {\n  let q = std.collections.queue<int>{}\n  return 0\n}\n", true, true, "type std.collections.queue is not implemented yet"},
		{"import std.string as str\nfunc main():int {\n  let ok:bool = str.matches(\"a\", \"a\")\n  return 0\n}\n", true, true, "std.string.matches is not implemented yet"},
		{"import std\nfunc main():int {\n  std.web.server_close(std.web.server_create(8080, {}))\n  return 0\n}\n", true, true, "no web server runs yet"},
		{"import std\nfunc main():int {\n  let s = std.network.socket_create()\n  return 0\n}\n", true, false, "on the VM"},
		{"import std\nfunc main():int {\n  std.io.println(std.string.repeat(\"ab\", 2))\n  return 0\n}\n", false, false, ""},
	}
	for i, c := range cases {
		path := filepath.Join(t.TempDir(), fmt.Sprintf("u%d.omni", i))
		if err := os.WriteFile(path, []byte(c.src), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, be := range []struct {
			name string
			want bool
		}{{"vm", c.vm}, {"c", c.c}} {
			_, err := compiler.BuildMIR(path, be.name, false)
			switch {
			case be.want && (err == nil || !strings.Contains(err.Error(), c.contains)):
				t.Errorf("case %d on %s: want error containing %q, got %v", i, be.name, c.contains, err)
			case !be.want && err != nil:
				t.Errorf("case %d on %s: unexpected error %v", i, be.name, err)
			}
		}
	}
}
