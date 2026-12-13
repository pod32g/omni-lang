package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStdModulesStandAlone imports each std module alone: the compiler
// type-checks it, and it has to import the modules it uses.
func TestStdModulesStandAlone(t *testing.T) {
	dirs, err := filepath.Glob("../../std/*")
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no std modules found (%v)", err)
	}
	for _, dir := range dirs {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			continue
		}
		module := "std." + filepath.Base(dir)
		main := filepath.Join(t.TempDir(), "main.omni")
		src := "import " + module + "\nfunc main():int { return 0 }\n"
		if err := os.WriteFile(main, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := BuildMIR(main, "vm", false); err != nil {
			t.Errorf("import %s: %v", module, err)
		}
	}
}

// TestImportedModulesAreChecked: an error in an imported module is reported in
// its own file, also when a module in between imports it, and modules may
// import each other.
func TestImportedModulesAreChecked(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	main := write("main.omni", "import a\nfunc main():int { return a.f(1) }\n")
	write("a.omni", "import b\nfunc f(n:int):int { return b.g(n) }\nfunc one():int { return 1 }\n")
	b := write("b.omni", "import a\nfunc g(n:int):int { return n + a.one() }\n")
	for _, backend := range []string{"vm", "c"} {
		if _, err := BuildMIR(main, backend, false); err != nil {
			t.Errorf("%s: unexpected error: %v", backend, err)
		}
	}
	write("b.omni", "import a\nfunc g(n:int):int {\n    let s:string = n\n    return n\n}\n")
	for _, backend := range []string{"vm", "c"} {
		_, err := BuildMIR(main, backend, false)
		if want := b + ":3:5: error: type mismatch: cannot assign int to string"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error containing %q", backend, err, want)
		}
	}
}

// TestModuleNextToTheProgram: a module comes from the directory of the program,
// also when the current directory has one of the same name.
func TestModuleNextToTheProgram(t *testing.T) {
	dir, elsewhere := t.TempDir(), t.TempDir()
	for path, src := range map[string]string{
		filepath.Join(dir, "main.omni"):         "import helper\nfunc main():int { return helper.mine() }\n",
		filepath.Join(dir, "helper.omni"):       "func mine():int { return 1 }\n",
		filepath.Join(elsewhere, "helper.omni"): "func other():int { return 2 }\n",
	} {
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(elsewhere)
	if _, err := BuildMIR(filepath.Join(dir, "main.omni"), "vm", false); err != nil {
		t.Error(err)
	}
}
