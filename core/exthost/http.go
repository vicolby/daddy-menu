package exthost

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/tetratelabs/wazero/api"
	"github.com/vicolby/daddy-menu/sdk/abi"
	"golang.org/x/net/idna"
)

// HTTPLimits are the limits of ARCHITECTURE's HTTP request row. A zero field in Config.HTTP means its default.
type HTTPLimits struct {
	// Requests is the number of requests one call into the extension may make.
	Requests int
	// Timeout is the time limit of one request, including connection setup and reading its response body.
	Timeout time.Duration
	// MaxBody is the largest response body, in bytes, that is returned. A larger one fails the request.
	MaxBody int64
}

// DefaultHTTPLimits is the HTTP row of ARCHITECTURE's extension limits.
func DefaultHTTPLimits() HTTPLimits {
	return HTTPLimits{Requests: 16, Timeout: 10 * time.Second, MaxBody: 4 << 20}
}

func (l HTTPLimits) withDefaults() (HTTPLimits, error) {
	if l.Requests < 0 || l.Timeout < 0 || l.MaxBody < 0 {
		return l, fmt.Errorf("exthost: HTTP limits %+v must not be negative", l)
	}
	d := DefaultHTTPLimits()
	if l.Requests == 0 {
		l.Requests = d.Requests
	}
	if l.Timeout == 0 {
		l.Timeout = d.Timeout
	}
	if l.MaxBody == 0 {
		l.MaxBody = d.MaxBody
	}
	return l, nil
}

// ErrIllegalHTTP is the guest fault of a raw http import call made outside a server action.
var ErrIllegalHTTP = errors.New("exthost: http called outside a server action")

// httpClient is the host's HTTP side: one transport shared by every server instance.
type httpClient struct {
	limits    HTTPLimits
	transport *http.Transport
}

func newHTTPClient(limits HTTPLimits) *httpClient {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.MaxResponseHeaderBytes = 1 << 20
	return &httpClient{limits: limits, transport: tr}
}

// httpCall is the HTTP state of one call into a server module. It belongs to the call holding the instance's turn.
type httpCall struct {
	requests int
	// pending is an encoded response that did not fit the buffer the guest offered, until the guest collects it.
	pending []byte
}

// hostHTTP is dm_server.http: see sdk/abi/host.go. Like invoke it is legal in one export only, and a call from any other
// export, or from instantiation, panics, which is a guest fault.
func hostHTTP(ctx context.Context, m api.Module, reqPtr, reqLen, bufPtr, bufCap uint32) uint32 {
	in, _ := ctx.Value(instanceKey{}).(*Instance)
	if in == nil || in.running != Action {
		panic(ErrIllegalHTTP)
	}
	mem := m.Memory()
	call := &in.http
	var resp []byte
	switch {
	case reqLen > 0:
		req, ok := mem.Read(reqPtr, reqLen)
		if !ok {
			panic(fmt.Errorf("exthost: http request is outside linear memory"))
		}
		call.pending = nil
		resp = in.host.http.do(ctx, call, req)
		if uint32(len(resp)) > bufCap {
			call.pending = resp
			return uint32(len(resp))
		}
	case len(call.pending) == 0:
		return 0
	case uint32(len(call.pending)) > bufCap:
		return uint32(len(call.pending))
	default:
		resp, call.pending = call.pending, nil
	}
	if !mem.Write(bufPtr, resp) {
		panic(fmt.Errorf("exthost: http buffer is outside linear memory"))
	}
	return uint32(len(resp))
}

// do runs one request and returns its encoded response. Every failure is an encoded response, so the guest sees a
// typed error, and none of its text carries a header, a credential, or the URL.
func (c *httpClient) do(ctx context.Context, call *httpCall, raw []byte) []byte {
	fail := func(kind abi.HTTPKind, format string, args ...any) []byte {
		return abi.EncodeHTTPResponse(abi.HTTPResponse{Kind: kind, Message: fmt.Sprintf(format, args...)})
	}
	call.requests++
	if call.requests > c.limits.Requests {
		return fail(abi.HTTPLimit, "request limit reached: at most %d HTTP requests per call", c.limits.Requests)
	}
	r, ok := abi.DecodeHTTPRequest(raw)
	if !ok {
		return fail(abi.HTTPInvalid, "request does not decode")
	}
	req, err := c.build(ctx, r)
	if err != nil {
		return fail(abi.HTTPInvalid, "%v", err)
	}
	hostname := req.URL.Hostname()
	if strings.ContainsFunc(hostname, func(r rune) bool { return r > 0x7f }) {
		hostname, err = idna.Lookup.ToASCII(hostname)
		if err != nil {
			return fail(abi.HTTPInvalid, "invalid request hostname")
		}
	}
	reqCtx, cancel := context.WithTimeout(ctx, c.limits.Timeout)
	defer cancel()
	req = req.WithContext(reqCtx)
	conn, err := c.transport.NewClientConn(reqCtx, req.URL.Scheme, net.JoinHostPort(hostname, req.URL.Port()))
	if err != nil {
		return c.failure(ctx, reqCtx, err)
	}
	defer conn.Close()
	client := &http.Client{
		Transport: conn,
		// A redirect is a request the extension did not make, and following it would forward headers it set to a host
		// it did not name, so the 3xx is the answer.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return c.failure(ctx, reqCtx, err)
	}
	defer resp.Body.Close()
	var body []byte
	if req.Method != http.MethodHead && resp.StatusCode >= 200 && resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified {
		if resp.ContentLength > c.limits.MaxBody {
			return fail(abi.HTTPLimit, "response limit reached: the body is larger than %d bytes", c.limits.MaxBody)
		}
		body, err = io.ReadAll(io.LimitReader(resp.Body, c.limits.MaxBody+1))
		if int64(len(body)) > c.limits.MaxBody {
			return fail(abi.HTTPLimit, "response limit reached: the body is larger than %d bytes", c.limits.MaxBody)
		}
		if err != nil {
			return c.failure(ctx, reqCtx, err)
		}
	}
	out := abi.HTTPResponse{Kind: abi.HTTPOK, Status: uint32(resp.StatusCode), Body: body}
	names := make([]string, 0, len(resp.Header))
	for name := range resp.Header {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		for _, v := range resp.Header[name] {
			out.Header = append(out.Header, abi.HTTPHeader{Name: name, Value: v})
		}
	}
	return abi.EncodeHTTPResponse(out)
}

// build validates r and returns the request to send. Its errors name what is wrong, never the value that is.
func (c *httpClient) build(ctx context.Context, r abi.HTTPRequest) (*http.Request, error) {
	if r.Method == "" {
		r.Method = http.MethodGet
	}
	if !validToken(r.Method) {
		return nil, errors.New("invalid request method")
	}
	u, err := url.Parse(r.URL)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("invalid request URL: want an absolute http or https URL")
	}
	var body io.Reader
	if len(r.Body) > 0 {
		body = bytes.NewReader(bytes.Clone(r.Body))
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, u.String(), body)
	if err != nil {
		return nil, errors.New("invalid request")
	}
	for _, h := range r.Header {
		if !validToken(h.Name) {
			return nil, errors.New("invalid request header name")
		}
		if strings.ContainsFunc(h.Value, func(c rune) bool { return c < ' ' && c != '\t' || c == 0x7f }) {
			return nil, fmt.Errorf("invalid value for request header %s", h.Name)
		}
		if strings.EqualFold(h.Name, "Host") {
			req.Host = h.Value
			continue
		}
		req.Header.Add(h.Name, h.Value)
	}
	return req, nil
}

// failure classifies a failed request into the typed response the guest sees. The text is fixed per class: the error Go
// returns embeds the URL and the peer address, and a URL can carry a token.
func (c *httpClient) failure(call, req context.Context, err error) []byte {
	kind, msg := abi.HTTPNetwork, "network error: the request failed"
	var netErr net.Error
	var dns *net.DNSError
	var certErr x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var tlsErr tls.RecordHeaderError
	switch {
	case call.Err() != nil:
		kind, msg = abi.HTTPTimeout, "the call's deadline passed before the request finished"
	case errors.Is(req.Err(), context.DeadlineExceeded) || errors.As(err, &netErr) && netErr.Timeout():
		kind, msg = abi.HTTPTimeout, fmt.Sprintf("request timed out after %v", c.limits.Timeout)
	case errors.As(err, &dns):
		msg = "network error: the host name did not resolve"
	case errors.Is(err, syscall.ECONNREFUSED):
		msg = "network error: connection refused"
	case errors.As(err, &certErr), errors.As(err, &hostErr), errors.As(err, &tlsErr):
		msg = "network error: TLS handshake failed"
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		msg = "network error: the connection closed before the response finished"
	}
	return abi.EncodeHTTPResponse(abi.HTTPResponse{Kind: kind, Message: msg})
}

// validToken reports whether s is an RFC 9110 token, which is what a method and a header name are.
func validToken(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}
