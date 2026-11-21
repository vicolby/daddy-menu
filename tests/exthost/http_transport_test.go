package exthost_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

func TestHTTPSetupStopsWithTheRequest(t *testing.T) {
	for _, phase := range []string{"dial", "tls"} {
		for _, end := range []string{"request timeout", "call deadline", "cancel", "instance close", "host close"} {
			t.Run(phase+"/"+end, func(t *testing.T) {
				original := http.DefaultTransport
				tr := original.(*http.Transport).Clone()
				tr.Proxy = nil
				http.DefaultTransport = tr
				t.Cleanup(func() { http.DefaultTransport = original })
				started, stopped := make(chan struct{}), make(chan struct{})
				target := "https://example.invalid/"
				if phase == "dial" {
					release := make(chan struct{})
					t.Cleanup(func() { close(release) })
					tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
						close(started)
						defer close(stopped)
						select {
						case <-ctx.Done():
							return nil, ctx.Err()
						case <-release:
							return nil, context.Canceled
						}
					}
				} else {
					listener, err := net.Listen("tcp", "127.0.0.1:0")
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { listener.Close() })
					target = "https://" + listener.Addr().String()
					go func() {
						conn, err := listener.Accept()
						if err != nil {
							return
						}
						t.Cleanup(func() { conn.Close() })
						defer conn.Close()
						var b [1]byte
						if _, err := conn.Read(b[:]); err != nil {
							return
						}
						close(started)
						io.Copy(io.Discard, conn)
						close(stopped)
					}()
				}
				cfg := exthost.Config{Deadlines: deadlines(10 * time.Second)}
				if end == "request timeout" {
					cfg.HTTP.Timeout = 300 * time.Millisecond
				}
				if end == "call deadline" {
					cfg.Deadlines = deadlines(300 * time.Millisecond)
				}
				h, _ := newHost(t, cfg)
				in := loadServer(t, h, "httpclient")
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var res exthost.Result
				done := make(chan error, 1)
				go func() {
					var err error
					res, err = in.Call(ctx, exthost.Action, abi.EncodeAction("kind", []byte(target)))
					done <- err
				}()
				select {
				case <-started:
				case <-time.After(2 * time.Second):
					t.Fatal("connection setup did not start")
				}
				switch end {
				case "cancel":
					cancel()
				case "instance close":
					if err := in.Close(context.Background()); err != nil {
						t.Fatal(err)
					}
				case "host close":
					if err := h.Close(context.Background()); err != nil {
						t.Fatal(err)
					}
				}
				select {
				case err := <-done:
					if end == "request timeout" {
						status, payload, decoded := abi.DecodeResult(res.Output)
						if err != nil || !decoded || status != abi.MessageOK || string(payload) != "timeout" {
							t.Fatalf("request timeout = %v %q, %v", status, payload, err)
						}
					} else if err == nil {
						t.Fatal("canceled action succeeded")
					} else if end == "call deadline" && asCutOff(t, err).Reason != exthost.ReasonDeadline {
						t.Fatalf("deadline = %v", err)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("action did not finish after cancellation")
				}
				select {
				case <-stopped:
				case <-time.After(time.Second):
					t.Fatal("connection setup outlived the request")
				}
			})
		}
	}
}

func TestExtensionHTTPDoesNotInheritProxyRouting(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		for _, authority := range []string{"internal.example:8080", "[::1]:8080"} {
			t.Run(scheme+"/"+authority, func(t *testing.T) {
				var proxied, requests, authorized, posts atomic.Int64
				proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					proxied.Add(1)
					http.Error(w, "unexpected proxy request", http.StatusBadGateway)
				}))
				defer proxy.Close()
				origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests.Add(1)
					if r.Host != authority {
						t.Errorf("request host = %q, want %q", r.Host, authority)
					}
					if r.Header.Get("Authorization") == "Bearer hunter2-header-secret" {
						authorized.Add(1)
					}
					if r.Method == http.MethodPost {
						body, err := io.ReadAll(r.Body)
						if err != nil || string(body) != "payload" {
							t.Errorf("request body = %q, %v", body, err)
						}
						posts.Add(1)
					}
					fmt.Fprint(w, "hello")
				}))
				if scheme == "https" {
					origin.StartTLS()
				} else {
					origin.Start()
				}
				defer origin.Close()
				original := http.DefaultTransport
				tr := original.(*http.Transport).Clone()
				proxyURL, err := url.Parse(proxy.URL)
				if err != nil {
					t.Fatal(err)
				}
				tr.Proxy = http.ProxyURL(proxyURL)
				if scheme == "https" {
					tr.TLSClientConfig = origin.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
					tr.TLSClientConfig.ServerName = "127.0.0.1"
				}
				tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
					if address == authority {
						address = origin.Listener.Addr().String()
					} else if address != proxy.Listener.Addr().String() {
						return nil, fmt.Errorf("unexpected dial address %q", address)
					}
					return (&net.Dialer{}).DialContext(ctx, network, address)
				}
				http.DefaultTransport = tr
				t.Cleanup(func() { http.DefaultTransport = original })
				in := loadServer(t, httpHost(t, exthost.HTTPLimits{}), "httpclient")
				target := scheme + "://" + authority + "/path?token=secret"
				if got := ok(t, in, "secret", target); got != "no error" {
					t.Fatalf("credential request = %q", got)
				}
				if got := ok(t, in, "post", target); got != "|hello" {
					t.Fatalf("POST = %q", got)
				}
				if got := ok(t, in, "get", target); got != "200 hello" {
					t.Fatalf("GET = %q", got)
				}
				if proxied.Load() != 0 || requests.Load() != 3 || authorized.Load() != 1 || posts.Load() != 1 {
					t.Fatalf("proxy=%d, origin=%d, authorized=%d, posts=%d; want 0, 3, 1, 1", proxied.Load(), requests.Load(), authorized.Load(), posts.Load())
				}
			})
		}
	}
}

func TestHTTPBodylessResponses(t *testing.T) {
	for _, http2 := range []bool{false, true} {
		t.Run(fmt.Sprintf("http2=%v", http2), func(t *testing.T) {
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if (r.ProtoMajor == 2) != http2 {
					t.Errorf("request protocol = %s", r.Proto)
				}
				if r.URL.Path == "/ordinary" {
					fmt.Fprint(w, "hello")
					return
				}
				var status, length int
				fmt.Sscanf(r.URL.Path, "/%d/%d", &status, &length)
				if status == http.StatusNotModified {
					w.Header().Set("Content-Length", strconv.Itoa(length))
				}
				w.WriteHeader(status)
			}))
			srv.EnableHTTP2 = http2
			srv.StartTLS()
			defer srv.Close()
			original := http.DefaultTransport
			tr := original.(*http.Transport).Clone()
			tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
			http.DefaultTransport = tr
			t.Cleanup(func() { http.DefaultTransport = original })
			in := loadServer(t, httpHost(t, exthost.HTTPLimits{}), "httpclient")
			for _, tc := range []struct{ status, length int }{
				{http.StatusNoContent, 0},
				{http.StatusNotModified, 0},
				{http.StatusNotModified, 1024},
				{http.StatusNotModified, 8 << 20},
			} {
				path := fmt.Sprintf("/%d/%d", tc.status, tc.length)
				if got := ok(t, in, "get", srv.URL+path); got != strconv.Itoa(tc.status)+" " {
					t.Fatalf("GET %s = %q; want status with no body", path, got)
				}
			}
			if got := ok(t, in, "get", srv.URL+"/ordinary"); got != "200 hello" {
				t.Fatalf("ordinary request = %q", got)
			}
		})
	}
}
