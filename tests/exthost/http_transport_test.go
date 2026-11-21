package exthost_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

func TestHTTPSetupStopsWithTheRequest(t *testing.T) {
	for _, phase := range []string{"dial", "tls", "proxy connect", "proxy tls", "socks"} {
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
					if phase == "tls" {
						target = "https://" + listener.Addr().String()
					} else {
						scheme := "http"
						if phase == "socks" {
							scheme = "socks5"
						}
						tr.Proxy = http.ProxyURL(&url.URL{Scheme: scheme, Host: listener.Addr().String()})
					}
					go func() {
						conn, err := listener.Accept()
						if err != nil {
							return
						}
						t.Cleanup(func() { conn.Close() })
						defer conn.Close()
						r := bufio.NewReader(conn)
						if phase == "proxy tls" {
							req, err := http.ReadRequest(r)
							if err != nil || req.Method != http.MethodConnect {
								return
							}
							fmt.Fprint(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
						}
						if _, err := r.ReadByte(); err != nil {
							return
						}
						close(started)
						io.Copy(io.Discard, r)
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
