// pro-memory-history is an optional, standalone read-only history client.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/Zker67/pro-memory/internal/historycli"
	"github.com/Zker67/pro-memory/internal/version"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "pro-memory-history error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, input io.Reader, output io.Writer) error {
	if len(args) > 0 && args[0] == "history" {
		args = args[1:]
	}
	if len(args) > 0 && (args[0] == "version" || args[0] == "--version") {
		_, err := fmt.Fprintln(output, "pro-memory-history", version.CLI)
		return err
	}
	return historycli.Run(args, input, output)
}
