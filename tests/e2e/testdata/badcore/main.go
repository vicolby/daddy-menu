// Command badcore is a core from the future: it answers every shell with an incompatible hello.
package main

import (
	"fmt"
	"net"
	"os"

	"github.com/vicolby/daddy-menu/core/wire"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "badcore:", err)
		os.Exit(1)
	}
}

func run() error {
	ln, err := net.Listen("unix", os.Args[2])
	if err != nil {
		return err
	}
	defer ln.Close()
	conn, err := ln.Accept()
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := wire.Read(conn); err != nil {
		return err
	}
	return wire.Write(conn, wire.Hello{ProtocolMajor: wire.ProtocolMajor + 8, ProtocolMinor: 3, Role: wire.RoleCore})
}
