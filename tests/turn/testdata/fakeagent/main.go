// Command fakeagent is the scripted fake agent tests run in place of a model: the turn runner's wire tests, and a
// dev core when DM_FAKE_AGENT names this helper.
// It reads one request line from stdin, treats the prompt as a script of lines, and answers on stdout.
// Every wait is on a sentinel file the test creates, never on time.
//
// Script lines:
//
//	write <path> <content>   write a file under the working directory, creating directories
//	copy <from> <to>         copy a file or a directory tree from an absolute path, which a test staged, to a path under the
//	                         working directory, creating directories, so one line stands for a whole extension
//	remove <path>            remove a file or directory under the working directory
//	text <message>           send a text update
//	tool <message>           send a tool update
//	session <file>           write the session id the request carried to file
//	prompt <file>            write the exact request text to file
//	pid <file>               write this process's id to file
//	signal <file>            create file, telling the test the script reached this line
//	wait <file>              block until file exists
//	end <reason>             send an end line with the given stop reason
//	fail <message>           end failed
//	refuse <message>         end refused
//	exit <code>              exit at once with no end line
//
// A line break and the three characters " ; " both end a script line, so a script fits in a prompt typed on one line.
//
// A script that reaches its last line ends completed with session id "fake-session".
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type request struct {
	Session string `json:"session"`
	Prompt  string `json:"prompt"`
}

var out = json.NewEncoder(os.Stdout)

func main() {
	line, err := bufio.NewReader(os.Stdin).ReadBytes('\n')
	if err != nil {
		fatal(err)
	}
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		fatal(err)
	}
	for _, step := range strings.Split(strings.ReplaceAll(req.Prompt, " ; ", "\n"), "\n") {
		verb, arg, _ := strings.Cut(strings.TrimSpace(step), " ")
		switch verb {
		case "":
		case "write":
			path, content, _ := strings.Cut(arg, " ")
			must(os.MkdirAll(filepath.Dir(path), 0o755))
			must(os.WriteFile(path, []byte(content), 0o644))
		case "copy":
			from, to, _ := strings.Cut(arg, " ")
			must(copyTree(from, to))
		case "remove":
			must(os.RemoveAll(arg))
		case "text", "tool":
			send(map[string]string{"update": verb, "text": arg})
		case "session":
			must(os.WriteFile(arg, []byte(req.Session), 0o644))
		case "prompt":
			must(os.WriteFile(arg, []byte(req.Prompt), 0o644))
		case "pid":
			must(os.WriteFile(arg, []byte(strconv.Itoa(os.Getpid())), 0o644))
		case "signal":
			must(os.WriteFile(arg, nil, 0o644))
		case "wait":
			for {
				if _, err := os.Stat(arg); err == nil {
					break
				}
				// Polling for the sentinel only paces this helper; whether it ever proceeds is the test's decision.
				time.Sleep(2 * time.Millisecond)
			}
		case "end":
			send(map[string]string{"end": arg})
			return
		case "fail":
			send(map[string]string{"end": "failed", "error": arg})
			return
		case "refuse":
			send(map[string]string{"end": "refused", "error": arg})
			return
		case "exit":
			code, _ := strconv.Atoi(arg)
			os.Exit(code)
		default:
			fatal(fmt.Errorf("unknown script line %q", step))
		}
	}
	send(map[string]string{"end": "completed", "session": "fake-session"})
}

// copyTree copies the file or directory tree at from to to.
func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

func send(v map[string]string) { must(out.Encode(v)) }

func must(err error) {
	if err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "fakeagent:", err)
	os.Exit(2)
}
