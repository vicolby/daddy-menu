package claude

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// killProcessTree stops the CLI and its descendants before killing them, so tools
// cannot escape by creating a new process group or forking during cancellation.
func killProcessTree(pid int) (err error) {
	pids := []int{pid}
	seen := map[int]bool{pid: true}
	defer func() {
		// Kill leaves first while their ancestry is still intact.
		for i := len(pids) - 1; i > 0; i-- {
			_ = syscall.Kill(pids[i], syscall.SIGKILL)
		}
		err = errors.Join(err, syscall.Kill(-pid, syscall.SIGKILL))
		// Signal delivery and orphan reaping are asynchronous. Do not return while
		// a killed tool is still visible, including as a zombie awaiting reaping.
		deadline := time.Now().Add(killDelay)
		for _, child := range pids[1:] {
			for syscall.Kill(child, 0) != syscall.ESRCH {
				if time.Now().After(deadline) {
					err = errors.Join(err, errors.New("tools started by Claude Code did not exit"))
					return
				}
				time.Sleep(time.Millisecond)
			}
		}
	}()
	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		return err
	}
	for {
		// Use only PID relationships, never commands or arguments that could hold secrets.
		ctx, cancel := context.WithTimeout(context.Background(), killDelay)
		cmd := exec.CommandContext(ctx, "/bin/ps", "-axo", "pid=,ppid=")
		cmd.WaitDelay = killDelay
		out, err := cmd.Output()
		cancel()
		if err != nil {
			return err
		}
		children := map[int][]int{}
		for _, line := range strings.Split(string(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) != 2 {
				continue
			}
			child, childErr := strconv.Atoi(fields[0])
			parent, parentErr := strconv.Atoi(fields[1])
			if childErr == nil && parentErr == nil && child > 1 {
				children[parent] = append(children[parent], child)
			}
		}
		before := len(pids)
		for i := 0; i < len(pids); i++ {
			for _, child := range children[pids[i]] {
				if !seen[child] {
					seen[child] = true
					pids = append(pids, child)
					_ = syscall.Kill(child, syscall.SIGSTOP)
				}
			}
		}
		// Recheck after stopping new descendants to catch children they just forked.
		if len(pids) == before {
			return nil
		}
	}
}
