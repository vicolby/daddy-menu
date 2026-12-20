package e2e_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestStartupCleanupLetsTheCoreCancelItsBuild(t *testing.T) {
	t.Parallel()
	tinygo, err := exec.LookPath("tinygo")
	if err != nil {
		t.Fatal(err)
	}
	shim := shortTemp(t)
	started := filepath.Join(shim, "started")
	if err := syscall.Mkfifo(started, 0o600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
if [ "$1" = build ]; then
 printf '%s\n' "$$" > "$DM_BUILD_STARTED"
 exec sleep 300
fi
exec "$DM_REAL_TINYGO" "$@"
`
	if err := os.WriteFile(filepath.Join(shim, "tinygo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	pid := 0
	t.Cleanup(func() {
		if pid != 0 {
			syscall.Kill(-pid, syscall.SIGKILL)
		}
	})
	var cmd *exec.Cmd
	t.Run("launch", func(t *testing.T) {
		home := shortTemp(t)
		coldModuleCache(home)
		cmd, _, _, _ = startStartupCore(t, buildCore(t, ""), home,
			"PATH="+shim+string(os.PathListSeparator)+os.Getenv("PATH"),
			"DM_REAL_TINYGO="+tinygo, "DM_BUILD_STARTED="+started)
		type result struct {
			data []byte
			err  error
		}
		done := make(chan result, 1)
		go func() { data, err := os.ReadFile(started); done <- result{data, err} }()
		select {
		case r := <-done:
			if r.err != nil {
				t.Fatal(r.err)
			}
			pid, err = strconv.Atoi(strings.TrimSpace(string(r.data)))
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(hangGuard()):
			t.Fatal("build never reached the barrier")
		}
	})
	if cmd == nil || cmd.ProcessState == nil || !cmd.ProcessState.Success() {
		t.Fatal("startup cleanup killed the core before it could cancel its build")
	}
	if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
		t.Fatalf("compiler outlived startup cleanup: %v", err)
	}
}
