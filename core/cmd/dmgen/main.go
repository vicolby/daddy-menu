// Command dmgen writes the shell codec for the wire schema.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/vicolby/daddy-menu/core/codecgen"
	"github.com/vicolby/daddy-menu/core/wire"
)

func main() {
	out := flag.String("o", "", "write the Odin codec to this path")
	flag.Parse()
	if *out == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: dmgen -o path")
		os.Exit(2)
	}
	// The wire schema is the only source registered.
	// sdk/abi joins it when that package defines messages.
	schema, err := wire.Schema()
	if err != nil {
		fmt.Fprintf(os.Stderr, "dmgen: %v\n", err)
		os.Exit(1)
	}
	buf, err := codecgen.EmitOdin(schema)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dmgen: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, buf, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "dmgen: %v\n", err)
		os.Exit(1)
	}
}
