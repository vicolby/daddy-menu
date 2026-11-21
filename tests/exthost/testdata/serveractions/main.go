// Command serveractions is a server module with one action for each outcome a call can have.
package main

import (
	"errors"
	"strconv"

	"github.com/vicolby/daddy-menu/sdk/server"
)

func main() {}

func init() {
	server.Action("echo", func(in []byte) ([]byte, error) { return append([]byte("echo:"), in...), nil })
	server.Action("fail", func(in []byte) ([]byte, error) { return nil, errors.New("no luck") })
	server.Action("now", func(in []byte) ([]byte, error) {
		server.Log("now asked")
		return []byte(strconv.FormatInt(server.Now().UnixNano(), 10)), nil
	})
	server.Action("hang", func(in []byte) ([]byte, error) {
		for {
		}
	})
	server.Action("panic", func(in []byte) ([]byte, error) { panic("action panic") })
}
