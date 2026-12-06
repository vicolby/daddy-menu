// Command zoneserver is a server module whose action formats the Unix epoch in its local time zone.
package main

import (
	"time"

	"github.com/vicolby/daddy-menu/sdk/server"
)

func main() {}

func init() {
	server.Action("epoch", func([]byte) ([]byte, error) { return []byte(time.Unix(0, 0).Format("15:04 MST")), nil })
}
