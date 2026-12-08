package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/davidjohnmiller/CicodeTools/internal/cicodemcp"
)

func main() {
	workspace := flag.String("workspace", ".", "workspace directory to index")
	printInstructions := flag.Bool("instructions", false, "print model guidance and exit")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: cicode-mcp [-workspace directory] [-instructions]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "cicode-mcp: positional arguments are not supported")
		os.Exit(2)
	}
	if *printInstructions {
		fmt.Fprintln(os.Stdout, cicodemcp.Instructions())
		return
	}

	server, err := cicodemcp.NewServer(*workspace)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cicode-mcp:", err)
		os.Exit(1)
	}
	if err := server.Run(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "cicode-mcp:", err)
		os.Exit(1)
	}
}
