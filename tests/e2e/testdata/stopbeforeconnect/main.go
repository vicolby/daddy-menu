package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := syscall.Kill(os.Getppid(), syscall.SIGSTOP); err != nil {
		return err
	}
	core := filepath.Join(filepath.Dir(exe), "realcore")
	return syscall.Exec(core, append([]string{core}, os.Args[1:]...), os.Environ())
}
