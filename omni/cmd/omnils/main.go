// Command omnils is the OmniLang language server. It speaks the Language
// Server Protocol over stdin/stdout and uses the compiler's own frontend for
// diagnostics and navigation (see docs/tooling.md).
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/omni-lang/omni/internal/lsp"
)

var Version = "dev"

func main() {
	version := flag.Bool("version", false, "print version and exit")
	flag.Bool("stdio", true, "communicate over stdin/stdout (the only transport)")
	flag.Parse()
	if *version {
		fmt.Printf("omnils %s\n", Version)
		return
	}
	// stdout carries the protocol: route the compiler's logging and any
	// stray prints to stderr.
	os.Setenv("LOG_OUTPUT", "stderr")
	protocol := os.Stdout
	os.Stdout = os.Stderr
	srv := lsp.NewServer(os.Stdin, protocol)
	srv.Log = os.Stderr
	os.Exit(srv.Run())
}
