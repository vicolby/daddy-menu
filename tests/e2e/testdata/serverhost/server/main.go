// Command server is the fixture's server module: probe starts processes and touches a file, and answers what each did.
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/vicolby/daddy-menu/sdk/server"
)

func main() {}

func init() {
	server.Action("probe", func(in []byte) ([]byte, error) {
		var out []string
		note := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }

		r, err := server.Exec([]string{"printf", "%s", "hi"}, server.ExecOptions{})
		note("exec=%s/%d/%v", r.Stdout, r.ExitCode, err)

		path := fmt.Sprintf("/tmp/dm-e2e-serverhost-%d", server.Now().UnixNano())
		err = server.WriteFile(path, []byte("round"))
		data, rerr := server.ReadFile(path)
		note("file=%s/%v/%v", data, err, rerr)
		_, err = server.ReadFile(path + ".missing")
		note("missing=%v", errors.Is(err, fs.ErrNotExist))

		_, err = server.Exec([]string{"head", "-c", "1048577", "/dev/zero"}, server.ExecOptions{})
		note("output=%v", errors.Is(err, server.ErrLimit))
		server.Exec([]string{"rm", "-f", path}, server.ExecOptions{})
		server.Exec([]string{"true"}, server.ExecOptions{})
		_, err = server.Exec([]string{"true"}, server.ExecOptions{})
		note("fifth=%v", errors.Is(err, server.ErrLimit))
		return []byte(strings.Join(out, " ")), nil
	})
}
