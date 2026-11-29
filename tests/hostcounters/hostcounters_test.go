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
