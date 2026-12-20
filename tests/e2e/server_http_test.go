package e2e_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const httpProbeServer = `package main
import "github.com/vicolby/daddy-menu/sdk/server"
func main() {}
func init() {
	server.Action("fetch", func(in []byte) ([]byte, error) {
		req := &server.Request{URL: string(in), Header: server.Header{}}
		req.Header.Set("Authorization", "Bearer e2e-secret")
		resp, err := server.Do(req)
		if err != nil { return nil, err }
		return append([]byte(resp.Header.Get("X-Reply") + ":"), resp.Body...), nil
	})
	server.Action("flood", func(in []byte) ([]byte, error) {
		for {
			if _, err := server.Get(string(in)); err != nil { return nil, err }
		}
	})
}
`

// A server action makes HTTP requests from the real core: the answer reaches the widget, the 17th request of a call is
// an explicit limit error, and the credential the module sent never reaches the shell.
func TestServerActionHTTPThroughShell(t *testing.T) {
	t.Parallel()
	var served, authorized atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		if r.Header.Get("Authorization") == "Bearer e2e-secret" {
			authorized.Add(1)
		}
		w.Header().Set("X-Reply", "yes")
		fmt.Fprint(w, "hello")
	}))
	defer srv.Close()

	home := shortTemp(t)
	installServerProbe(t, home, "probe", probeView("", fmt.Sprintf(`
		ctx.Invoke("fetch", []byte(%q))
		ctx.Invoke("flood", []byte(%q))
	`, srv.URL, srv.URL), "", ""), httpProbeServer)
	_, d := startProbe(t, home)
	pressProbe(t, d, "Run")
	waitProbe(t, d, "1:ok:yes:hello")
	got := waitProbe(t, d, "2:err:server: http: request limit reached: at most 16 HTTP requests per call")
	if strings.Contains(got, "e2e-secret") || strings.Contains(got, "Bearer") || strings.Contains(got, "127.0.0.1") {
		t.Fatalf("the shell shows %q, which leaks request data", got)
	}
	// 1 request for fetch and 16 for flood; the 17th of flood must not have been sent.
	if served.Load() != 17 || authorized.Load() != 1 {
		t.Fatalf("server saw %d requests (%d with the credential), want 17 and 1", served.Load(), authorized.Load())
	}
	probeDrawing(t, d, "request limit reached")
}
