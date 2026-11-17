// Command server is the fixture's server module: greet answers with its input.
package main

import (
	"strconv"

	"github.com/vicolby/daddy-menu/sdk/server"
)

func main() {}

var calls int

func init() {
	server.Action("greet", func(in []byte) ([]byte, error) {
		calls++
		server.Log("greet reply #" + strconv.Itoa(calls))
		return []byte("hello from server to " + string(in) + " #" + strconv.Itoa(calls)), nil
	})
}
