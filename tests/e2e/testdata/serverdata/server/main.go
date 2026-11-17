// Command server is the fixture's server module: greet answers with its input.
package main

import "github.com/vicolby/daddy-menu/sdk/server"

func main() {}

func init() {
	server.Action("greet", func(in []byte) ([]byte, error) { return append([]byte("hello from server to "), in...), nil })
}
