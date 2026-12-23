package abi

import "encoding/binary"

// This file is the only statement of the dm_server.http encodings. All integers are little-endian and a str is
// len:u32 bytes:[len]u8.
//
//	request  = method:str url:str header_count:u32 (name:str value:str)* body_len:u32 body:[body_len]u8
//	response = HTTPOK status:u32 header_count:u32 (name:str value:str)* body_len:u32 body:[body_len]u8
//	         | kind:u8 message:str                       (kind is HTTPLimit, HTTPTimeout, HTTPNetwork, or HTTPInvalid)
//
// A header that has several values is repeated. The message of an error response is written by the core and carries
// no request header, credential, or URL.

// HTTPKind is the first byte of an http response: HTTPOK, or the kind of failure.
type HTTPKind uint8

// The http response kinds. Zero is never a kind.
const (
	HTTPOK HTTPKind = iota + 1
	// HTTPLimit is a request over a host limit: the per-call request count, or the response body cap.
	HTTPLimit
	// HTTPTimeout is a request that ran past its own time limit or the call's deadline.
	HTTPTimeout
	// HTTPNetwork is a request that could not reach the server or read its answer.
	HTTPNetwork
	// HTTPInvalid is a request the host refused before sending it: an unsupported scheme, a malformed URL, method, or
	// header.
	HTTPInvalid
)

// HTTPHeader is one header line.
type HTTPHeader struct{ Name, Value string }

// HTTPRequest is a decoded http request.
type HTTPRequest struct {
	Method, URL string
	Header      []HTTPHeader
	Body        []byte
}

// HTTPResponse is a decoded http response. For a kind other than HTTPOK only Message is set.
type HTTPResponse struct {
	Kind    HTTPKind
	Message string
	Status  uint32
	Header  []HTTPHeader
	Body    []byte
}

// EncodeHTTPRequest returns r in the http request encoding.
func EncodeHTTPRequest(r HTTPRequest) []byte {
	buf := appendStr(nil, r.Method)
	buf = appendStr(buf, r.URL)
	buf = appendHeaders(buf, r.Header)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(r.Body)))
	return append(buf, r.Body...)
}

// DecodeHTTPRequest bounds-checks data and returns its request, or false for input that is short, overruns itself, or
// has trailing bytes. The body aliases data.
func DecodeHTTPRequest(data []byte) (HTTPRequest, bool) {
	d := &reader{data: data}
	var r HTTPRequest
	r.Method, r.URL = d.str(), d.str()
	r.Header = d.headers()
	r.Body = d.bytes()
	if d.bad || len(d.data) != 0 {
		return HTTPRequest{}, false
	}
	return r, true
}

// EncodeHTTPResponse returns r in the http response encoding.
func EncodeHTTPResponse(r HTTPResponse) []byte {
	buf := []byte{byte(r.Kind)}
	if r.Kind != HTTPOK {
		return appendStr(buf, r.Message)
	}
	buf = binary.LittleEndian.AppendUint32(buf, r.Status)
	buf = appendHeaders(buf, r.Header)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(r.Body)))
	return append(buf, r.Body...)
}

// DecodeHTTPResponse bounds-checks data and returns its response, or false for input that is short, overruns itself,
// has trailing bytes, or has an unknown kind. The body aliases data.
func DecodeHTTPResponse(data []byte) (HTTPResponse, bool) {
	if len(data) == 0 {
		return HTTPResponse{}, false
	}
	r := HTTPResponse{Kind: HTTPKind(data[0])}
	d := &reader{data: data[1:]}
	switch r.Kind {
	case HTTPOK:
		r.Status = d.u32()
		r.Header = d.headers()
		r.Body = d.bytes()
	case HTTPLimit, HTTPTimeout, HTTPNetwork, HTTPInvalid:
		r.Message = d.str()
	default:
		return HTTPResponse{}, false
	}
	if d.bad || len(d.data) != 0 {
		return HTTPResponse{}, false
	}
	return r, true
}

func appendStr(buf []byte, s string) []byte {
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(s)))
	return append(buf, s...)
}

func appendHeaders(buf []byte, headers []HTTPHeader) []byte {
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(headers)))
	for _, h := range headers {
		buf = appendStr(appendStr(buf, h.Name), h.Value)
	}
	return buf
}

// reader consumes a bounds-checked encoding; after the first overrun every read returns zero values and bad is set.
type reader struct {
	data []byte
	bad  bool
}

func (d *reader) u32() uint32 {
	if len(d.data) < 4 {
		d.bad, d.data = true, nil
		return 0
	}
	v := binary.LittleEndian.Uint32(d.data)
	d.data = d.data[4:]
	return v
}

func (d *reader) bytes() []byte {
	n := d.u32()
	if uint64(n) > uint64(len(d.data)) {
		d.bad, d.data = true, nil
		return nil
	}
	b := d.data[:n:n]
	d.data = d.data[n:]
	return b
}

func (d *reader) str() string { return string(d.bytes()) }

func (d *reader) headers() []HTTPHeader {
	n := d.u32()
	// Each header is at least two length words, so a count past that is an overrun, not an allocation to make.
	if uint64(n)*8 > uint64(len(d.data)) {
		d.bad, d.data = true, nil
		return nil
	}
	var headers []HTTPHeader
	for range n {
		name, value := d.str(), d.str()
		headers = append(headers, HTTPHeader{name, value})
	}
	return headers
}
