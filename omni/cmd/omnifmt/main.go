// Command omnifmt formats OmniLang source files.
//
//	omnifmt file.omni         print the formatted file
//	omnifmt -w file.omni ...  rewrite files in place
//	omnifmt -l dir ...        list files whose formatting differs
//	omnifmt -check dir ...    exit 1 if any file would change
//
// Directories are walked for .omni files. With no arguments omnifmt formats
// standard input.
package main

import (
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/omni-lang/omni/internal/format"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("omnifmt", flag.ContinueOnError)
	fl.SetOutput(stderr)
	write := fl.Bool("w", false, "write the result to the file instead of standard output")
	list := fl.Bool("l", false, "list files whose formatting differs")
	check := fl.Bool("check", false, "exit with status 1 if any file is not formatted")
	fl.Usage = func() {
		fmt.Fprintln(stderr, "usage: omnifmt [-w] [-l] [-check] [file.omni | dir ...]")
		fl.PrintDefaults()
	}
	if err := fl.Parse(args); err != nil {
		return 2
	}

	if fl.NArg() == 0 {
		if *write {
			fmt.Fprintln(stderr, "omnifmt: -w needs file arguments")
			return 2
		}
		src, err := io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintln(stderr, "omnifmt:", err)
			return 2
		}
		out, err := format.Source(string(src))
		if err != nil {
			fmt.Fprintln(stderr, "omnifmt: <stdin>:", err)
			return 2
		}
		if *check || *list {
			if out != string(src) {
				if *list {
					fmt.Fprintln(stdout, "<stdin>")
				}
				return 1
			}
			return 0
		}
		fmt.Fprint(stdout, out)
		return 0
	}

	var files []string
	for _, arg := range fl.Args() {
		info, err := os.Stat(arg)
		if err != nil {
			fmt.Fprintln(stderr, "omnifmt:", err)
			return 2
		}
		if !info.IsDir() {
			files = append(files, arg)
			continue
		}
		_ = filepath.WalkDir(arg, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(path, ".omni") {
				files = append(files, path)
			}
			return nil
		})
	}

	status := 0
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintln(stderr, "omnifmt:", err)
			status = 2
			continue
		}
		out, err := format.Source(string(src))
		if err != nil {
			// The file does not lex; report it and leave it alone.
			fmt.Fprintf(stderr, "omnifmt: %s: %v\n", path, firstLine(err.Error()))
			status = 2
			continue
		}
		changed := out != string(src)
		switch {
		case *list || *check:
			if changed {
				if *list {
					fmt.Fprintln(stdout, path)
				} else {
					fmt.Fprintf(stderr, "omnifmt: %s is not formatted\n", path)
				}
				if status == 0 {
					status = 1
				}
			}
			if *write && changed {
				if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
					fmt.Fprintln(stderr, "omnifmt:", err)
					status = 2
				}
			}
		case *write:
			if changed {
				if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
					fmt.Fprintln(stderr, "omnifmt:", err)
					status = 2
				}
			}
		default:
			fmt.Fprint(stdout, out)
		}
	}
	return status
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
