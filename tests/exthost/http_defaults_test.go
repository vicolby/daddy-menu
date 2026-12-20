package exthost_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// Exercise the shipped body cap through the SDK in a real Wasm action, including
// both a declared length and a stream whose size is unknown until it is read.
func TestDefaultHTTPBodyCapThroughWasm(t *testing.T) {
	const cap = 4 << 20
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/"))
		if r.URL.Query().Has("chunked") {
			w.(http.Flusher).Flush()
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(n))
		}
		fmt.Fprint(w, strings.Repeat("x", n))
	}))
	defer srv.Close()
	h, _ := newHost(t, exthost.Config{})
	in := loadServer(t, h, "httpclient")
	for _, chunked := range []bool{false, true} {
		for _, size := range []int{0, cap, cap + 1} {
			target := fmt.Sprintf("%s/%d", srv.URL, size)
			if chunked {
				target += "?chunked"
			}
			status, out, err := action(t, in, "size", target)
			if size <= cap {
				if err != nil || status != abi.MessageOK || out != strconv.Itoa(size) {
					t.Fatalf("size=%d chunked=%v: status=%v output=%q err=%v", size, chunked, status, out, err)
				}
			} else if err != nil || status != abi.MessageError || !strings.Contains(out, "body is larger than 4194304 bytes") {
				t.Fatalf("oversized response: status=%v output=%q err=%v", status, out, err)
			}
			t.Logf("Wasm SDK response: bytes=%d chunked=%v status=%v output=%q", size, chunked, status, out)
		}
	}
}

func TestDefaultHTTPTimeoutThroughWasm(t *testing.T) {
	for _, phase := range []string{"headers", "body"} {
		t.Run(phase, func(t *testing.T) {
			// Each phase waits out the whole default timeout against its own origin and host, so they wait together.
			t.Parallel()
			closed := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if phase == "body" {
					w.Header().Set("Content-Length", "100")
					fmt.Fprint(w, "part")
					w.(http.Flusher).Flush()
				}
				<-r.Context().Done()
				close(closed)
			}))
			defer srv.Close()
			h, _ := newHost(t, exthost.Config{})
			in := loadServer(t, h, "httpclient")
			start := time.Now()
			status, out, err := action(t, in, "get", srv.URL)
			elapsed := time.Since(start)
			if err != nil || status != abi.MessageError || !strings.Contains(out, "request timed out after 10s") {
				t.Fatalf("default timeout: status=%v output=%q err=%v", status, out, err)
			}
			if elapsed < 10*time.Second || elapsed > 13*time.Second {
				t.Fatalf("default timeout elapsed=%v, want 10s within 3s scheduling tolerance", elapsed)
			}
			select {
			case <-closed:
			case <-time.After(2 * time.Second):
				t.Fatal("origin connection outlived the timeout")
			}
			t.Logf("Wasm SDK stalled %s: elapsed=%v status=%v output=%q; origin observed cancellation", phase, elapsed, status, out)
		})
	}
}
