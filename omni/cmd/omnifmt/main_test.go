package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOmnifmt(t *testing.T) {
	dir := t.TempDir()
	messy := filepath.Join(dir, "messy.omni")
	clean := filepath.Join(dir, "clean.omni")
	broken := filepath.Join(dir, "broken.omni")
	const messySrc = "func main():int{\nreturn 1+2\n}"
	const cleanSrc = "func main():int{\n    return 1 + 2\n}\n"
	for path, src := range map[string]string{messy: messySrc, clean: cleanSrc, broken: "let s = \"x"} {
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runCmd := func(stdin string, args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := run(args, strings.NewReader(stdin), &out, &errOut)
		return code, out.String(), errOut.String()
	}

	if code, out, _ := runCmd("", messy); code != 0 || out != cleanSrc {
		t.Errorf("print: code %d, out %q", code, out)
	}
	if code, out, _ := runCmd(messySrc); code != 0 || out != cleanSrc {
		t.Errorf("stdin: code %d, out %q", code, out)
	}
	if code, out, _ := runCmd("", "-l", messy, clean); code != 1 || out != messy+"\n" {
		t.Errorf("-l: code %d, out %q", code, out)
	}
	if code, _, errOut := runCmd("", "-check", messy, clean); code != 1 || !strings.Contains(errOut, "messy.omni is not formatted") {
		t.Errorf("-check: code %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runCmd("", "-check", broken); code != 2 || !strings.Contains(errOut, "unterminated string literal") {
		t.Errorf("-check broken: code %d, stderr %q", code, errOut)
	}
	if code, _, _ := runCmd("", "-w", messy); code != 0 {
		t.Errorf("-w: code %d", code)
	}
	if got, _ := os.ReadFile(messy); string(got) != cleanSrc {
		t.Errorf("-w wrote %q", got)
	}
	if got, _ := os.ReadFile(broken); string(got) != "let s = \"x" {
		t.Errorf("broken file modified: %q", got)
	}
	// Directories are walked; now only the broken file is left unformatted.
	if code, out, _ := runCmd("", "-l", dir); code != 2 || out != "" {
		t.Errorf("-l dir: code %d, out %q", code, out)
	}
}
