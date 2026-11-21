// Command serverinitexec is a server module that starts a process while it initializes, which is outside any action.
package main

import "github.com/vicolby/daddy-menu/sdk/server"

func main() {}

func init() {
	server.Exec([]string{"true"}, server.ExecOptions{})
}
