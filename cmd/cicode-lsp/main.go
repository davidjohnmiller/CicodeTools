package main

import (
	"fmt"
	"os"

	"github.com/davidjohnmiller/CicodeTools/internal/lsp"
)

func main() {
	exitCode, err := lsp.Serve(os.Stdin, os.Stdout, lsp.NewServer().Handler())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if exitCode != 0 {
		os.Exit(exitCode)
	}
}
