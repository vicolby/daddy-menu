package exthost_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

func TestHTTPNormalizesConnectionHostnames(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		for _, tc := range []struct{ authority, hostname, port string }{
			{"bücher.de", "xn--bcher-kva.de", ""},
			{"bücher.de:8080", "xn--bcher-kva.de", "8080"},
			{"xn--bcher-kva.de:8080", "xn--bcher-kva.de", "8080"},
			{"[::1]", "::1", ""},
			{"[::1]:8080", "::1", "8080"},
			{"127.0.0.1:8080", "127.0.0.1", "8080"},
		} {
			t.Run(scheme+"/"+tc.authority, func(t *testing.T) {
				origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					fmt.Fprint(w, "hello")
				}))
				if scheme == "https" {
					origin.TLS = &tls.Config{GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
						want := tc.hostname
						if net.ParseIP(want) != nil {
							want = ""
						}
						if hello.ServerName != want {
							t.Errorf("TLS server name = %q, want %q", hello.ServerName, want)
						}
						return nil, nil
					}}
					origin.StartTLS()
				} else {
					origin.Start()
				}
				defer origin.Close()
				original := http.DefaultTransport
				tr := original.(*http.Transport).Clone()
				if scheme == "https" {
					tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
				}
				port := tc.port
				if port == "" {
					port = "80"
					if scheme == "https" {
						port = "443"
					}
				}
				wantAddress := net.JoinHostPort(tc.hostname, port)
				tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
					if address != wantAddress {
						return nil, fmt.Errorf("dial address = %q, want %q", address, wantAddress)
					}
					return (&net.Dialer{}).DialContext(ctx, network, origin.Listener.Addr().String())
				}
				http.DefaultTransport = tr
				t.Cleanup(func() { http.DefaultTransport = original })
				in := loadServer(t, httpHost(t, exthost.HTTPLimits{}), "httpclient")
				target := scheme + "://" + tc.authority
				for action, want := range map[string]string{"get": "200 hello", "post": "|hello", "secret": "no error"} {
					if got := ok(t, in, action, target); got != want {
						t.Fatalf("%s = %q, want %q", action, got, want)
					}
				}
			})
		}
	}
}

func TestHTTPRejectsInvalidInternationalHostnames(t *testing.T) {
	in := loadServer(t, httpHost(t, exthost.HTTPLimits{}), "httpclient")
	if got := ok(t, in, "kind", "http://\u200d.invalid/"); got != "invalid" {
		t.Fatalf("invalid IDNA hostname = %q, want invalid", got)
	}
}

func TestHTTPGzipBodyLimitPrecedesChecksumErrors(t *testing.T) {
	const limit = 256
	for _, http2 := range []bool{false, true} {
		t.Run(fmt.Sprintf("http2=%v", http2), func(t *testing.T) {
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if (r.ProtoMajor == 2) != http2 {
					t.Errorf("request protocol = %s", r.Proto)
				}
				n, _ := strconv.Atoi(r.URL.Query().Get("size"))
				var buf bytes.Buffer
				zw := gzip.NewWriter(&buf)
				if _, err := zw.Write(bytes.Repeat([]byte("x"), n)); err != nil {
					t.Error(err)
				}
				if err := zw.Close(); err != nil {
					t.Error(err)
				}
				body := buf.Bytes()
				if r.URL.Query().Get("corrupt") == "true" {
					body[len(body)-8] ^= 0xff
				}
				w.Header().Set("Content-Encoding", "gzip")
				w.Write(body)
			}))
			srv.EnableHTTP2 = http2
			srv.StartTLS()
			defer srv.Close()
			original := http.DefaultTransport
			tr := original.(*http.Transport).Clone()
			tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
			http.DefaultTransport = tr
			t.Cleanup(func() { http.DefaultTransport = original })
			in := loadServer(t, httpHost(t, exthost.HTTPLimits{MaxBody: limit}), "httpclient")
			for _, size := range []int{0, limit - 1, limit, limit + 1} {
				for _, corrupt := range []bool{false, true} {
					target := fmt.Sprintf("%s/?size=%d&corrupt=%v", srv.URL, size, corrupt)
					want := "none"
					if size > limit {
						want = "limit"
					} else if corrupt {
						want = "network"
					}
					if got := ok(t, in, "kind", target); got != want {
						t.Fatalf("size=%d, corrupt=%v: kind=%q, want %q", size, corrupt, got, want)
					}
					if want == "none" {
						if got := ok(t, in, "get", target); got != "200 "+strings.Repeat("x", size) {
							t.Fatalf("size=%d: response=%q", size, got)
						}
					}
				}
			}
		})
	}
}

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
