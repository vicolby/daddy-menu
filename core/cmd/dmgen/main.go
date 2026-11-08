// Command dmgen writes the shell's generated codecs under one directory.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/vicolby/daddy-menu/core/codecgen"
	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

func main() {
	out := flag.String("o", "", "write the Odin codecs under this directory")
	flag.Parse()
	if *out == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: dmgen -o dir")
		os.Exit(2)
	}
	if err := run(*out); err != nil {
		fmt.Fprintf(os.Stderr, "dmgen: %v\n", err)
		os.Exit(1)
	}
}

func run(dir string) error {
	wireCodec, err := codecgen.EmitOdin(wire.Schema())
	if err != nil {
		return err
	}
	viewTree, err := codecgen.EmitViewTree(abi.ViewTreeSchema())
	if err != nil {
		return err
	}
	if err := write(filepath.Join(dir, "wire", "codec.odin"), wireCodec); err != nil {
		return err
	}
	return write(filepath.Join(dir, "abi", "codec.odin"), viewTree)
}

func write(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
