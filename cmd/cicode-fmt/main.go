package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/davidjohnmiller/CicodeTools/internal/cicode"
)

func main() {
	writeFiles := flag.Bool("w", false, "write result to source file instead of stdout")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: cicodefmt [-w] files...\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "cicodefmt: at least one file is required")
		os.Exit(2)
	}

	failed := false
	for _, path := range flag.Args() {
		source, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "cicodefmt: %s: %v\n", path, err)
			failed = true
			continue
		}
		formatted := cicode.Format(string(source))
		if *writeFiles {
			if err := os.WriteFile(path, []byte(formatted), 0); err != nil {
				fmt.Fprintf(os.Stderr, "cicodefmt: %s: %v\n", path, err)
				failed = true
			}
			continue
		}
		if _, err := fmt.Print(formatted); err != nil {
			fmt.Fprintf(os.Stderr, "cicodefmt: %s: %v\n", path, err)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}
