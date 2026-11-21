// Command httpclient is a server module whose actions make HTTP requests, one action for each way a request can end.
package main

import (
	"errors"
	"strconv"
	"strings"
	"unsafe"

	"github.com/vicolby/daddy-menu/sdk/server"
)

func main() {}

//go:wasmimport dm_server http
func rawHTTP(reqPtr, reqLen, bufPtr, bufCap uint32) uint32

// render is not a server entry point; reaching the http import from it is the illegal call the host traps.
//
//go:wasmexport render
func render(ptr, n uint32) uint64 {
	var b [1]byte
	return uint64(rawHTTP(uint32(uintptr(unsafe.Pointer(&b[0]))), 1, 0, 0))
}

func init() {
	server.Action("head", func(in []byte) ([]byte, error) {
		resp, err := server.Do(&server.Request{Method: "HEAD", URL: string(in)})
		if err != nil {
			return nil, err
		}
		return []byte(strconv.Itoa(resp.StatusCode) + " " + resp.Header.Get("Content-Length") + " " + string(resp.Body)), nil
	})
	// get: the input is a URL; the answer is "<status> <body>".
	server.Action("get", func(in []byte) ([]byte, error) {
		resp, err := server.Get(string(in))
		if err != nil {
			return nil, err
		}
		return []byte(strconv.Itoa(resp.StatusCode) + " " + string(resp.Body)), nil
	})
	// size: the input is a URL; the answer is the length of its body.
	server.Action("size", func(in []byte) ([]byte, error) {
		resp, err := server.Get(string(in))
		if err != nil {
			return nil, err
		}
		return []byte(strconv.Itoa(len(resp.Body))), nil
	})
	// many: the input is "<n> <url>"; it makes n requests and answers how many succeeded and how the first failure ended.
	server.Action("many", func(in []byte) ([]byte, error) {
		count, url, _ := strings.Cut(string(in), " ")
		n, _ := strconv.Atoi(count)
		ok, failure := 0, ""
		for range n {
			if _, err := server.Get(url); err != nil {
				failure = err.Error()
				if errors.Is(err, server.ErrLimit) {
					failure = "limit: " + failure
				}
				break
			}
			ok++
		}
		return []byte(strconv.Itoa(ok) + "|" + failure), nil
	})
	// secret: the input is a URL; it sends a credential in a header and answers with the error text.
	server.Action("secret", func(in []byte) ([]byte, error) {
		req := &server.Request{URL: string(in), Header: server.Header{}}
		req.Header.Set("Authorization", "Bearer hunter2-header-secret")
		_, err := server.Do(req)
		if err == nil {
			return []byte("no error"), nil
		}
		return []byte(err.Error()), nil
	})
	// kind: the input is a URL; the answer names the kind of the failure.
	server.Action("kind", func(in []byte) ([]byte, error) {
		_, err := server.Get(string(in))
		switch {
		case err == nil:
			return []byte("none"), nil
		case errors.Is(err, server.ErrLimit):
			return []byte("limit"), nil
		case errors.Is(err, server.ErrTimeout):
			return []byte("timeout"), nil
		case errors.Is(err, server.ErrNetwork):
			return []byte("network"), nil
		case errors.Is(err, server.ErrInvalid):
			return []byte("invalid"), nil
		}
		return []byte("other"), nil
	})
	// post: the input is a URL; it posts "payload" and answers with the response headers it asked about and the body.
	server.Action("post", func(in []byte) ([]byte, error) {
		resp, err := server.Post(string(in), "text/plain", []byte("payload"))
		if err != nil {
			return nil, err
		}
		return []byte(resp.Header.Get("X-Reply") + "|" + string(resp.Body)), nil
	})
}
