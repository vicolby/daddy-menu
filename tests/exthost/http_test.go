package exthost_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// httpHost is a host whose server deadline is wide and whose HTTP limits are the given ones.
func httpHost(t *testing.T, limits exthost.HTTPLimits) *exthost.Host {
	t.Helper()
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(10 * time.Second), HTTP: limits})
	return h
}

func ok(t *testing.T, in *exthost.Instance, name, input string) string {
	t.Helper()
	status, out, err := action(t, in, name, input)
	if err != nil || status != abi.MessageOK {
		t.Fatalf("%s(%q) = %v %q, %v; want an answer", name, input, status, out, err)
	}
	return out
}

func TestServerActionMakesHTTPRequests(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/echo":
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("X-Reply", r.Method+" "+r.Header.Get("Content-Type"))
			w.Write(body)
		case "/missing":
			http.Error(w, "gone", http.StatusNotFound)
		default:
			fmt.Fprint(w, "hello")
		}
	}))
	defer srv.Close()
	in := loadServer(t, httpHost(t, exthost.HTTPLimits{}), "httpclient")

	if got := ok(t, in, "get", srv.URL+"/x"); got != "200 hello" {
		t.Fatalf("get = %q", got)
	}
	if got := ok(t, in, "get", srv.URL+"/missing"); got != "404 gone\n" {
		t.Fatalf("a 404 is a response, not an error; get = %q", got)
	}
	if got := ok(t, in, "post", srv.URL+"/echo"); got != "POST text/plain|payload" {
		t.Fatalf("post = %q", got)
	}
}

func TestResponseLargerThanTheGuestBufferArrivesWhole(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/"))
		w.Write([]byte(strings.Repeat("x", n)))
	}))
	defer srv.Close()
	in := loadServer(t, httpHost(t, exthost.HTTPLimits{}), "httpclient")
	for _, n := range []int{0, 1, 16 << 10, 100 << 10, 3 << 20} {
		if got := ok(t, in, "size", srv.URL+"/"+strconv.Itoa(n)); got != strconv.Itoa(n) {
			t.Fatalf("body of %d bytes arrived as %s", n, got)
		}
	}
}

func TestSeventeenthRequestInACallFailsWithALimitError(t *testing.T) {
	var served atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()
	in := loadServer(t, httpHost(t, exthost.HTTPLimits{}), "httpclient")

	got := ok(t, in, "many", "17 "+srv.URL)
	if !strings.HasPrefix(got, "16|limit: ") || !strings.Contains(got, "16") {
		t.Fatalf("17 requests = %q, want 16 successes and a limit error", got)
	}
	if served.Load() != 16 {
		t.Fatalf("server saw %d requests, want 16: the 17th must not be sent", served.Load())
	}
	// The count is per call into the extension, so the next call starts again.
	if got := ok(t, in, "many", "16 "+srv.URL); got != "16|" {
		t.Fatalf("a second call of 16 = %q, want all to succeed", got)
	}
}

func TestResponseBodyOverTheCapFailsInsteadOfTruncating(t *testing.T) {
	const cap = 4096
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/"))
		if r.URL.Query().Get("chunked") != "" {
			w.(http.Flusher).Flush()
		}
		w.Write([]byte(strings.Repeat("x", n)))
	}))
	defer srv.Close()
	in := loadServer(t, httpHost(t, exthost.HTTPLimits{MaxBody: cap}), "httpclient")

	if got := ok(t, in, "kind", srv.URL+"/"+strconv.Itoa(cap)); got != "none" {
		t.Fatalf("a body of exactly the cap = %s, want success", got)
	}
	for _, path := range []string{"/" + strconv.Itoa(cap+1), "/" + strconv.Itoa(1<<20), "/" + strconv.Itoa(cap+1) + "?chunked=1"} {
		if got := ok(t, in, "kind", srv.URL+path); got != "limit" {
			t.Fatalf("%s kind = %s, want limit", path, got)
		}
		status, out, err := action(t, in, "size", srv.URL+path)
		if err != nil || status != abi.MessageError || !strings.Contains(out, "limit") || !strings.Contains(out, strconv.Itoa(cap)) {
			t.Fatalf("%s = %v %q, %v; want an error naming the limit", path, status, out, err)
		}
	}
}

func TestSlowServerTimesOutAtTheRequestLimit(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	in := loadServer(t, httpHost(t, exthost.HTTPLimits{Timeout: 150 * time.Millisecond}), "httpclient")

	start := time.Now()
	if got := ok(t, in, "kind", srv.URL); got != "timeout" {
		t.Fatalf("kind = %s, want timeout", got)
	}
	if d := time.Since(start); d < 150*time.Millisecond || d > 3*time.Second {
		t.Fatalf("the request ended after %v, want about its 150ms limit", d)
	}
	_, out, _ := action(t, in, "get", srv.URL)
	if !strings.Contains(out, "timed out after 150ms") {
		t.Fatalf("error text %q does not name the limit", out)
	}
	// A body that stalls midway is under the same limit.
	stall := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.Write([]byte("part"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer stall.Close()
	if got := ok(t, in, "kind", stall.URL); got != "timeout" {
		t.Fatalf("a stalled body kind = %s, want timeout", got)
	}
}

func TestUpgradeResponseDoesNotOutliveHTTPDeadlines(t *testing.T) {
	for _, tc := range []struct {
		name         string
		requestLimit time.Duration
		callLimit    time.Duration
	}{
		{"request timeout", 150 * time.Millisecond, 10 * time.Second},
		{"call deadline", 10 * time.Second, 300 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			closed := make(chan error, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/ordinary" {
					fmt.Fprint(w, "hello")
					return
				}
				conn, rw, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				t.Cleanup(func() { conn.Close() })
				defer conn.Close()
				fmt.Fprint(rw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\nupgraded stream")
				if err := rw.Flush(); err != nil {
					t.Error(err)
					return
				}
				var b [1]byte
				_, err = conn.Read(b[:])
				closed <- err
			}))
			defer srv.Close()
			h, _ := newHost(t, exthost.Config{
				Deadlines: deadlines(tc.callLimit),
				HTTP:      exthost.HTTPLimits{Timeout: tc.requestLimit},
			})
			in := loadServer(t, h, "httpclient")
			var res exthost.Result
			done := make(chan error, 1)
			go func() {
				var err error
				res, err = in.Call(context.Background(), exthost.Action, abi.EncodeAction("get", []byte(srv.URL)))
				done <- err
			}()
			select {
			case err := <-done:
				status, payload, decoded := abi.DecodeResult(res.Output)
				if err != nil || !decoded || status != abi.MessageOK || string(payload) != "101 " {
					t.Fatalf("upgrade = %v %q, %v; want 101 with no body", status, payload, err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("upgraded response hung beyond the HTTP deadline")
			}
			select {
			case err := <-closed:
				if err == nil {
					t.Fatal("the client wrote to the upgraded connection")
				}
			case <-time.After(time.Second):
				t.Fatal("the upgraded connection was not closed")
			}
			if got := ok(t, in, "get", srv.URL+"/ordinary"); got != "200 hello" {
				t.Fatalf("ordinary request after upgrade = %q", got)
			}
		})
	}
}

func TestHEADWithLargeContentLengthSucceeds(t *testing.T) {
	const length = 8 << 20
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(length))
	}))
	defer srv.Close()
	in := loadServer(t, httpHost(t, exthost.HTTPLimits{}), "httpclient")
	if got := ok(t, in, "head", srv.URL); got != "200 8388608 " {
		t.Fatalf("HEAD = %q; want the status and Content-Length with no body", got)
	}
	if got := ok(t, in, "kind", srv.URL); got != "limit" {
		t.Fatalf("GET with the same Content-Length = %q; want limit", got)
	}
}

func TestCallDeadlineCancelsAnInFlightRequest(t *testing.T) {
	started, canceled := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(canceled)
	}))
	defer srv.Close()
	// The request limit is the default 10 s, far past the 300 ms action deadline.
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(300 * time.Millisecond)})
	in := loadServer(t, h, "httpclient")

	begin := time.Now()
	_, err := in.Call(context.Background(), exthost.Action, abi.EncodeAction("get", []byte(srv.URL)))
	cut := asCutOff(t, err)
	if cut.Reason != exthost.ReasonDeadline {
		t.Fatalf("cut off for %v, want the deadline", cut.Reason)
	}
	if d := time.Since(begin); d > 3*time.Second {
		t.Fatalf("the call took %v to be cut off", d)
	}
	<-started
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("the request was still in flight after the call's deadline")
	}
}

func TestClosingTheInstanceCancelsAnInFlightRequest(t *testing.T) {
	started, canceled := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(canceled)
	}))
	defer srv.Close()
	in := loadServer(t, httpHost(t, exthost.HTTPLimits{}), "httpclient")
	done := make(chan error, 1)
	go func() {
		_, err := in.Call(context.Background(), exthost.Action, abi.EncodeAction("get", []byte(srv.URL)))
		done <- err
	}()
	<-started
	in.Close(context.Background())
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("the request outlived its instance")
	}
	if err := <-done; err == nil {
		t.Fatal("the call of a closed instance succeeded")
	}
}

func TestFailureTextCarriesNoHeadersOrCredentials(t *testing.T) {
	// A listener that is closed gives a refused connection whose Go error embeds the address.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := l.Addr().String()
	l.Close()
	hangup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
	}))
	defer hangup.Close()
	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(make([]byte, 100)) }))
	defer big.Close()
	in := loadServer(t, httpHost(t, exthost.HTTPLimits{MaxBody: 10}), "httpclient")

	for name, url := range map[string]string{
		"refused":       "http://" + dead + "/path?token=hunter2-query-secret",
		"hangup":        hangup.URL + "/path?token=hunter2-query-secret",
		"limit":         big.URL + "/path?token=hunter2-query-secret",
		"invalid":       "ftp://example.invalid/path?token=hunter2-query-secret",
		"unresolvable":  "http://no-such-host.invalid/path?token=hunter2-query-secret",
		"not a url":     "://hunter2-query-secret",
		"missing host":  "http:///hunter2-query-secret",
		"control bytes": "http://127.0.0.1/\x7fhunter2-query-secret",
	} {
		for _, act := range []string{"secret", "get"} {
			status, out, err := action(t, in, act, url)
			// secret answers with the error's text; get fails with it.
			if err != nil || status != map[string]abi.MessageStatus{"secret": abi.MessageOK, "get": abi.MessageError}[act] {
				t.Fatalf("%s/%s = %v %q, %v; want the error text", name, act, status, out, err)
			}
			for _, leak := range []string{"hunter2", "Bearer", "Authorization", "token=", "127.0.0.1", "no-such-host", "/path"} {
				if strings.Contains(out, leak) {
					t.Errorf("%s/%s error text %q leaks %q", name, act, out, leak)
				}
			}
			if !strings.HasPrefix(out, "server: http: ") {
				t.Errorf("%s/%s error text %q is not a typed http error", name, act, out)
			}
		}
	}
	for name, want := range map[string]string{"refused": "network", "hangup": "network", "limit": "limit", "invalid": "invalid", "not a url": "invalid"} {
		urls := map[string]string{"refused": "http://" + dead, "hangup": hangup.URL, "limit": big.URL, "invalid": "ftp://example.invalid/", "not a url": "://x"}
		if got := ok(t, in, "kind", urls[name]); got != want {
			t.Errorf("%s kind = %s, want %s", name, got, want)
		}
	}
}

func TestRequestHeadersReachTheServerAndRedirectsAreNotFollowed(t *testing.T) {
	var hops atomic.Int64
	var auth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hops.Add(1)
		auth.Store(r.Header.Get("Authorization"))
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		fmt.Fprint(w, "final")
	}))
	defer srv.Close()
	in := loadServer(t, httpHost(t, exthost.HTTPLimits{}), "httpclient")

	if got := ok(t, in, "get", srv.URL+"/redirect"); !strings.HasPrefix(got, "302 ") {
		t.Fatalf("get = %q, want the 302 itself", got)
	}
	if hops.Load() != 1 {
		t.Fatalf("server saw %d requests, want 1", hops.Load())
	}
	_, out, _ := action(t, in, "secret", srv.URL+"/final")
	if out != "no error" || auth.Load() != "Bearer hunter2-header-secret" {
		t.Fatalf("the server saw Authorization %q, want the guest's header", auth.Load())
	}
}

func TestHTTPFromOutsideAServerActionCutsTheInstanceOff(t *testing.T) {
	in := loadServer(t, httpHost(t, exthost.HTTPLimits{}), "httpclient")
	_, err := in.Call(context.Background(), exthost.Render, nil)
	cut := asCutOff(t, err)
	if cut.Reason != exthost.ReasonTrap || !strings.Contains(cut.Error(), exthost.ErrIllegalHTTP.Error()) {
		t.Fatalf("render's http call = %v, want a trap naming %v", err, exthost.ErrIllegalHTTP)
	}
}

func TestNegativeHTTPLimitsAreRefused(t *testing.T) {
	for _, l := range []exthost.HTTPLimits{{Requests: -1}, {Timeout: -1}, {MaxBody: -1}} {
		if _, err := exthost.New(context.Background(), t.TempDir(), exthost.Config{HTTP: l}); err == nil {
			t.Errorf("New accepted %+v", l)
		}
	}
}
