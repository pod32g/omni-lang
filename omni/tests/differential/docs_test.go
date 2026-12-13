package differential

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	docProgram = regexp.MustCompile("(?ms)^```omni\n(.*?)^```$")
	docFile    = regexp.MustCompile(`(?m)^// (\w+\.omni)\n`)
)

// TestDocPrograms compiles the programs of the documentation: the omni code
// blocks with a main function. A block that shows several files starts each
// with a line `// name.omni`, main.omni last. A program may be for one backend
// only if the other one says that this is why it refuses it.
func TestDocPrograms(t *testing.T) {
	repo := filepath.Dir(omniRoot)
	docs := []string{filepath.Join(repo, "README.md")}
	for _, dir := range []string{filepath.Join(repo, "docs"), filepath.Join(omniRoot, "std")} {
		err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
			if filepath.Ext(path) == ".md" {
				docs = append(docs, path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	count := 0
	for _, doc := range docs {
		text, err := os.ReadFile(doc)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(repo, doc)
		for _, at := range docProgram.FindAllStringSubmatchIndex(string(text), -1) {
			src := string(text[at[2]:at[3]])
			if !strings.Contains(src, "\nfunc main(") && !strings.HasPrefix(src, "func main(") && !strings.Contains(src, "\nasync func main(") {
				continue
			}
			count++
			line := 1 + strings.Count(string(text[:at[0]]), "\n")
			t.Run(rel+":"+strconv.Itoa(line), func(t *testing.T) {
				t.Parallel()
				compileDocProgram(t, src)
			})
		}
	}
	if count < 50 {
		t.Errorf("found %d programs in the documentation, expected more: has the way they are written changed?", count)
	}
}

func compileDocProgram(t *testing.T, src string) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.omni")
	files := map[string]string{"main.omni": src}
	if names := docFile.FindAllStringSubmatchIndex(src, -1); names != nil {
		for i, at := range names {
			end := len(src)
			if i+1 < len(names) {
				end = names[i+1][0]
			}
			files[src[at[2]:at[3]]] = src[at[1]:end]
		}
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	vm, err := execute(omniRoot, omnicBin, "-backend", "vm", "-emit", "mir", "-o", filepath.Join(dir, "out.mir"), path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := execute(omniRoot, omnicBin, "-backend", "c", "-emit", "exe", "-o", filepath.Join(dir, "out"), path)
	if err != nil {
		t.Fatal(err)
	}
	if vm.Exit != 0 && (c.Exit != 0 || !strings.Contains(vm.Stderr, "the VM") && !strings.Contains(vm.Stderr, "compiled programs")) {
		t.Errorf("VM:\n%s", vm)
	}
	if c.Exit != 0 && (vm.Exit != 0 || !strings.Contains(c.Stderr, "the VM") && !strings.Contains(c.Stderr, "with omnir")) {
		t.Errorf("C backend:\n%s", c)
	}
}
