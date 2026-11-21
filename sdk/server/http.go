package server

import (
	"errors"
	"sort"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

// Header is the header lines of a Request or Response, by name. The host canonicalizes the names of a response.
type Header map[string][]string

// Add appends value to the values of name.
func (h Header) Add(name, value string) { h[name] = append(h[name], value) }

// Set replaces the values of name with value.
func (h Header) Set(name, value string) { h[name] = []string{value} }

// Get returns the first value of name, or "". The name must be spelled as it was stored, which for a Response is the
// canonical form, such as "Content-Type".
func (h Header) Get(name string) string {
	if v := h[name]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// Request is one HTTP request. Method defaults to GET. A header set here, such as a credential, stays in the module and
// the core: it is never part of an error.
type Request struct {
	Method string
	// URL is absolute and has the scheme http or https.
	URL    string
	Header Header
	Body   []byte
}

// Response is the answer to a Request. Redirects are not followed: a 3xx is the response.
type Response struct {
	StatusCode int
	Header     Header
	Body       []byte
}

// HTTPErrorKind says why a request failed.
type HTTPErrorKind int

// The kinds of HTTP failure. Test for one with errors.Is against ErrLimit, ErrTimeout, ErrNetwork, or ErrInvalid.
const (
	// KindLimit is a request over a host limit: the per-call request count, or the response body cap.
	KindLimit HTTPErrorKind = iota + 1
	// KindTimeout is a request that ran past its own time limit or the action's deadline.
	KindTimeout
	// KindNetwork is a request that could not reach the server or read its answer.
	KindNetwork
	// KindInvalid is a request the host refused before sending it.
	KindInvalid
)

// HTTPError is a failed request. Its Message is written by the host, carries no request header or URL, and is safe to
// return from an action.
type HTTPError struct {
	Kind    HTTPErrorKind
	Message string
}

func (e *HTTPError) Error() string { return "server: http: " + e.Message }

// Is lets errors.Is match an *HTTPError against the sentinels by Kind.
func (e *HTTPError) Is(target error) bool {
	t, ok := target.(*HTTPError)
	return ok && t.Message == "" && t.Kind == e.Kind
}

// The sentinels of the kinds of HTTPError.
var (
	ErrLimit   error = &HTTPError{Kind: KindLimit}
	ErrTimeout error = &HTTPError{Kind: KindTimeout}
	ErrNetwork error = &HTTPError{Kind: KindNetwork}
	ErrInvalid error = &HTTPError{Kind: KindInvalid}
)

// ErrNoHost is returned by Do when the code does not run in a Wasm module under the host.
var ErrNoHost = errors.New("server: http: no host")

// Do makes req over the host's HTTP, under the limits of the architecture: 16 requests per call into the module, 10 s
// each, and a response body of at most 4 MiB. An action's deadline cancels the request in flight. A failure is an
// *HTTPError; a non-2xx status is not one.
func Do(req *Request) (*Response, error) {
	enc := abi.HTTPRequest{Method: req.Method, URL: req.URL, Body: req.Body}
	names := make([]string, 0, len(req.Header))
	for name := range req.Header {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		for _, v := range req.Header[name] {
			enc.Header = append(enc.Header, abi.HTTPHeader{Name: name, Value: v})
		}
	}
	raw, err := roundTrip(abi.EncodeHTTPRequest(enc))
	if err != nil {
		return nil, err
	}
	r, ok := abi.DecodeHTTPResponse(raw)
	if !ok {
		return nil, errors.New("server: http: the host's response does not decode")
	}
	switch r.Kind {
	case abi.HTTPOK:
		resp := &Response{StatusCode: int(r.Status), Header: Header{}, Body: r.Body}
		for _, h := range r.Header {
			resp.Header.Add(h.Name, h.Value)
		}
		return resp, nil
	case abi.HTTPLimit:
		return nil, &HTTPError{Kind: KindLimit, Message: r.Message}
	case abi.HTTPTimeout:
		return nil, &HTTPError{Kind: KindTimeout, Message: r.Message}
	case abi.HTTPInvalid:
		return nil, &HTTPError{Kind: KindInvalid, Message: r.Message}
	}
	return nil, &HTTPError{Kind: KindNetwork, Message: r.Message}
}

// Get makes a GET request to url.
func Get(url string) (*Response, error) { return Do(&Request{URL: url}) }

// Post makes a POST request to url with body, and contentType when it is not empty.
func Post(url, contentType string, body []byte) (*Response, error) {
	req := &Request{Method: "POST", URL: url, Body: body}
	if contentType != "" {
		req.Header = Header{}
		req.Header.Set("Content-Type", contentType)
	}
	return Do(req)
}
