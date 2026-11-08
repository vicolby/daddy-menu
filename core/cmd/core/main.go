// Command core is the host process the shell spawns as a helper.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"github.com/vicolby/daddy-menu/core/wireserver"
)

// shellDeadline bounds the wait for a shell, so a core whose shell died before connecting cannot outlive it.
const shellDeadline = 15 * time.Second

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

func run(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("core", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socket := fs.String("socket", "", "Unix domain socket path the shell named")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *socket == "" {
		fmt.Fprintln(stderr, "core: --socket is required")
		return 2
	}
	if err := serve(*socket, stderr); err != nil {
		fmt.Fprintf(stderr, "core: %v\n", err)
		return 1
	}
	return 0
}

func serve(socket string, stderr io.Writer) error {
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return err
	}
	// The path stays bound after the first accept so that a second shell is refused instead of finding nothing.
	ln.SetUnlinkOnClose(false)
	defer os.Remove(socket)
	fmt.Fprintf(stderr, "core: listening pid=%d\n", os.Getpid())

	ctx, cancel := context.WithTimeout(context.Background(), shellDeadline)
	defer cancel()
	srv, err := wireserver.Serve(ctx, ln)
	if err != nil {
		return err
	}
	defer srv.Close()
	fmt.Fprintf(stderr, "core: negotiated protocol %s\n", srv.Version())

	for msg := range srv.Messages() {
		fmt.Fprintf(stderr, "core: ignoring unexpected %T\n", msg)
	}
	if err := srv.Err(); err != nil {
		return err
	}
	fmt.Fprintln(stderr, "core: shell gone, exiting")
	return nil
}
