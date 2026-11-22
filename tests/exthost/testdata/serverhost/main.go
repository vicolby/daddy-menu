// Command serverhost is a server module with an action for each process and filesystem call, answering failures with the kind they match.
package main

import (
	"errors"
	"io/fs"
	"strconv"
	"strings"

	"github.com/vicolby/daddy-menu/sdk/server"
)

func main() {}

// kind names what an error matches, so a test can assert the typed failure without parsing text.
func kind(err error) error {
	var k string
	switch {
	case errors.Is(err, fs.ErrNotExist):
		k = "notexist"
	case errors.Is(err, fs.ErrPermission):
		k = "permission"
	case errors.Is(err, server.ErrLimit):
		k = "limit"
	case errors.Is(err, server.ErrInvalid):
		k = "invalid"
	default:
		k = "other"
	}
	return errors.New(k + ": " + err.Error())
}

func init() {
	server.Action("execinvalidenv", func(in []byte) ([]byte, error) {
		_, err := server.Exec([]string{"/bin/true"}, server.ExecOptions{Env: []string{string(in)}})
		if err != nil {
			return nil, kind(err)
		}
		return nil, nil
	})
	// exec takes argv separated by NUL bytes and answers "code NUL stdout NUL stderr".
	server.Action("exec", func(in []byte) ([]byte, error) {
		r, err := server.Exec(strings.Split(string(in), "\x00"), server.ExecOptions{})
		if err != nil {
			return nil, kind(err)
		}
		return []byte(strconv.Itoa(r.ExitCode) + "\x00" + string(r.Stdout) + "\x00" + string(r.Stderr)), nil
	})
	// execenv takes env, argv, and stdin separated by SOH bytes, each list's entries by NUL bytes.
	server.Action("execenv", func(in []byte) ([]byte, error) {
		parts := strings.SplitN(string(in), "\x01", 3)
		var env []string
		if parts[0] != "" {
			env = strings.Split(parts[0], "\x00")
		}
		r, err := server.Exec(strings.Split(parts[1], "\x00"), server.ExecOptions{Env: env, Stdin: []byte(parts[2])})
		if err != nil {
			return nil, kind(err)
		}
		return r.Stdout, nil
	})
	// execmany takes a count, an SOH, and argv, runs it that many times, and answers one line per run.
	server.Action("execmany", func(in []byte) ([]byte, error) {
		count, argv, _ := strings.Cut(string(in), "\x01")
		n, _ := strconv.Atoi(count)
		var lines []string
		for range n {
			if _, err := server.Exec(strings.Split(argv, "\x00"), server.ExecOptions{}); err != nil {
				lines = append(lines, kind(err).Error())
			} else {
				lines = append(lines, "ok")
			}
		}
		return []byte(strings.Join(lines, "\n")), nil
	})
	server.Action("read", func(in []byte) ([]byte, error) {
		data, err := server.ReadFile(string(in))
		if err != nil {
			return nil, kind(err)
		}
		return data, nil
	})
	// write takes a path, a NUL, and the content.
	server.Action("write", func(in []byte) ([]byte, error) {
		path, data, _ := strings.Cut(string(in), "\x00")
		if err := server.WriteFile(path, []byte(data)); err != nil {
			return nil, kind(err)
		}
		return []byte("written"), nil
	})
}
