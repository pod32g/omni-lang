// Package fuzzseeds provides seed inputs shared by the frontend fuzz targets:
// every .omni file in the repository plus hand-written malformed snippets.
package fuzzseeds

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// moduleRoot walks up from the working directory to the directory holding go.mod.
func moduleRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// OmniSources returns the contents of every .omni file under examples/, tests/
// and std/ of the omni module.
func OmniSources() []string {
	root := moduleRoot()
	if root == "" {
		return nil
	}
	var out []string
	for _, sub := range []string{"examples", "tests", "std"} {
		_ = filepath.WalkDir(filepath.Join(root, sub), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".omni") {
				return nil
			}
			if data, err := os.ReadFile(path); err == nil && len(data) <= 64<<10 {
				out = append(out, string(data))
			}
			return nil
		})
	}
	return out
}

// Malformed returns hand-written malformed or adversarial snippets.
func Malformed() []string {
	seeds := []string{
		``,
		`"unterminated`,
		`let s = "abc`,
		`let s = "a\`,
		`let s = "\q"`,
		`let s = "\x4"`,
		`let s = "\u12"`,
		`let s = "${"`,
		`let s = "${x"`,
		`let s = "${ "a" }"`,
		`let s = "${ '}' }"`,
		`let s = "${ /* } */ 1 }"`,
		`let s = "${}"`,
		`let s = "${1 2}"`,
		`/* unterminated`,
		`/* /* nested */`,
		`'`,
		`'a`,
		`'ab'`,
		`'\`,
		`'\q'`,
		`''`,
		`let c = '\u00e9'`,
		`let x = 99999999999999999999999999999`,
		`let x = 0xFFFFFFFFFFFFFFFFFFFFFFFF`,
		`let x = 0b` + strings.Repeat("1", 100),
		`let x = 1e999999`,
		`let x = 1e`,
		`let x = 1__0`,
		`let x = 1_`,
		`let x = 0x`,
		`let x = 0x_1`,
		`let x = ٣`,
		`let x = 1.`,
		`let x = .5`,
		"let x = \xff\xfe",
		"func main() { \xc3\x28 }",
		"\xef\xbb\xbffunc main() {}",
		"\x00",
		`func`,
		`func main`,
		`func main(`,
		`func main(a`,
		`func main(a:`,
		`func main(a: int`,
		`func main(a: int)`,
		`func main(a: int):`,
		`func main(a: int): int {`,
		`func main(a: int): int { return`,
		`func f<`,
		`func f<T`,
		`func f() =>`,
		`async`,
		`async func f() { await }`,
		`struct`,
		`struct S`,
		`struct S {`,
		`struct S { a`,
		`struct S { a:`,
		`struct S<T { a: T }`,
		`enum`,
		`enum E {`,
		`enum E { A B`,
		`type`,
		`type T`,
		`type T =`,
		`type T<A = int`,
		`type T = int |`,
		`import`,
		`import std.`,
		`import std as`,
		`let`,
		`let x`,
		`let x:`,
		`let x: int =`,
		`let x: array<int`,
		`let x: map<string, array<int>> = {}`,
		`let x: (int, int) -> = 1`,
		`let x: *(int | string) = null`,
		`let x: int?? = null`,
		`var`,
		`func main() { if }`,
		`func main() { if x {`,
		`func main() { if x { } else }`,
		`func main() { while }`,
		`func main() { for }`,
		`func main() { for i in }`,
		`func main() { for ;; }`,
		`func main() { for i: int = 0; i < 3; i++ }`,
		`func main() { try }`,
		`func main() { try { } }`,
		`func main() { try { } catch ( }`,
		`func main() { try { } catch (e: ) { } }`,
		`func main() { throw }`,
		`func main() { return return }`,
		`func main() { break continue }`,
		`func main() { x = }`,
		`func main() { x[ }`,
		`func main() { x. }`,
		`func main() { x-> }`,
		`func main() { f( }`,
		`func main() { f(1, }`,
		`func main() { [1, 2 }`,
		`func main() { {1: }`,
		`func main() { |a, b }`,
		`func main() { |a b| a }`,
		`func main() { new }`,
		`func main() { delete }`,
		`func main() { (int) }`,
		`func main() { (int }`,
		`func main() { P{x: }`,
		`func main() { P<int>{x: 1} }`,
		`func main() { a < b >> c }`,
		`func main() { x++ ++ -- }`,
		`) ] } , ; : . -> => | & ^ ~ ? @ # $ \`,
		`func main() { ) }`,
		`func main() { } }`,
		`}}}}}}`,
		`func main() { let x = std. }`,
		`func main() { std.io.println(1 }`,
	}
	for _, n := range []int{64, 1000} {
		seeds = append(seeds,
			"func main() { let x = "+strings.Repeat("(", n)+"1"+strings.Repeat(")", n)+" }",
			"func main() "+strings.Repeat("{", n)+strings.Repeat("}", n),
			"func main() { let x = "+strings.Repeat("-", n)+"1 }",
			"func main() { let x = "+strings.Repeat("[", n)+strings.Repeat("]", n)+" }",
			"let x: "+strings.Repeat("array<", n)+"int"+strings.Repeat(">", n)+" = 1",
			"let x: "+strings.Repeat("*", n)+"int = 1",
			"func main() { "+strings.Repeat("if x { ", n)+strings.Repeat("} ", n)+"}",
			"func main() { let x = 1"+strings.Repeat(" + 1", n)+" }",
			"func main() { let x = a"+strings.Repeat(".b", n)+" }",
			"func main() { let x = f"+strings.Repeat("(1)", n)+" }",
			strings.Repeat("(", n),
			strings.Repeat("{", n),
		)
	}
	return seeds
}
