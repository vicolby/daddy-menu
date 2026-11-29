package hostcounters_test

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/hostcounters"
)

func TestTheCountersGrowWithTheWorkTheyCount(t *testing.T) {
	before := hostcounters.Read()
	hostcounters.WireMessage()
	hostcounters.WireMessage()
	hostcounters.WasmCall()
	after := hostcounters.Read()
	if got := after.WireMessages - before.WireMessages; got != 2 {
		t.Fatalf("wire messages grew by %d, want 2", got)
	}
	if got := after.WasmCalls - before.WasmCalls; got != 1 {
		t.Fatalf("wasm calls grew by %d, want 1", got)
	}
}

func TestTheSnapshotReportsTheProcessItself(t *testing.T) {
	s := hostcounters.Read()
	if s.RSS == 0 {
		t.Fatal("the resident size of a running process is zero")
	}
	// Work makes a process wake, so a process that has run a goroutine and a timer has woken at least once.
	time.Sleep(5 * time.Millisecond)
	if again := hostcounters.Read(); again.Wakeups < s.Wakeups {
		t.Fatalf("wakeups went from %d to %d", s.Wakeups, again.Wakeups)
	}
}

// readLines dials the counters socket and returns the name and value of each line it answers.
func readLines(t *testing.T, path string) map[string]uint64 {
	t.Helper()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	got := map[string]uint64{}
	scanner := bufio.NewScanner(conn)
	for scanner.Scan() {
		name, value, ok := strings.Cut(scanner.Text(), " ")
		n, err := strconv.ParseUint(value, 10, 64)
		if !ok || err != nil {
			t.Fatalf("line %q is not \"name value\"", scanner.Text())
		}
		got[name] = n
	}
	return got
}

func TestServeAnswersEachConnectionWithOneLinePerCounterAndCloses(t *testing.T) {
	dir, err := os.MkdirTemp("", "dm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "c")
	ctx, cancel := context.WithCancel(context.Background())
	if err := hostcounters.Serve(ctx, path); err != nil {
		t.Fatal(err)
	}

	first := readLines(t, path)
	for _, name := range []string{"wire_messages", "wasm_calls", "wakeups", "rss_bytes"} {
		if _, ok := first[name]; !ok {
			t.Fatalf("no counter %q in %v", name, first)
		}
	}
	hostcounters.WasmCall()
	if second := readLines(t, path); second["wasm_calls"] != first["wasm_calls"]+1 {
		t.Fatalf("wasm_calls went from %d to %d across one call", first["wasm_calls"], second["wasm_calls"])
	}

	cancel()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(path); err != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the socket is still there after the context ended")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestServeRefusesAPathItCannotBind(t *testing.T) {
	if err := hostcounters.Serve(context.Background(), filepath.Join(t.TempDir(), "missing", "c")); err == nil {
		t.Fatal("served on a path in a directory that does not exist")
	}
}

// socketDir is a short directory, since a Unix socket path has a length limit that t.TempDir can exceed on macOS.
func socketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// A core that is killed never runs its cleanup, so its socket file stays on disk. Closing a listener that does not
// unlink on close leaves the same file behind.
func TestServeBindsOverASocketFileALostCoreLeftBehind(t *testing.T) {
	path := filepath.Join(socketDir(t), "c")
	dead, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	dead.SetUnlinkOnClose(false)
	dead.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the leftover socket file is not on disk: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := hostcounters.Serve(ctx, path); err != nil {
		t.Fatalf("serve over a leftover socket file: %v", err)
	}
	got := readLines(t, path)
	for _, name := range []string{"wire_messages", "wasm_calls", "wakeups", "rss_bytes"} {
		if _, ok := got[name]; !ok {
			t.Fatalf("the restarted core has no counter %q in %v", name, got)
		}
	}
}

// A socket another live process is serving is not stale, so Serve refuses it and leaves it alone.
func TestServeDoesNotTakeOverASocketThatIsStillServed(t *testing.T) {
	path := filepath.Join(socketDir(t), "c")
	live, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { live.Close() })
	if err := hostcounters.Serve(context.Background(), path); err == nil {
		t.Fatal("served over a socket another process is still serving")
	}
	if _, err := net.Dial("unix", path); err != nil {
		t.Fatalf("the live socket was disturbed: %v", err)
	}
}

// Only a socket file is stale. Serve does not delete a regular file that happens to be at the path.
func TestServeDoesNotDeleteARegularFileAtThePath(t *testing.T) {
	path := filepath.Join(socketDir(t), "c")
	if err := os.WriteFile(path, []byte("not a socket"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := hostcounters.Serve(context.Background(), path); err == nil {
		t.Fatal("served over a regular file")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the regular file was removed: %v", err)
	}
}
