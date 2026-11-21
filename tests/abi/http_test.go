package abi_test

import (
	"reflect"
	"testing"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

func TestHTTPRequestRoundTrips(t *testing.T) {
	for _, want := range []abi.HTTPRequest{
		{},
		{Method: "GET", URL: "https://example.com/a?b=c"},
		{Method: "POST", URL: "http://x", Header: []abi.HTTPHeader{{Name: "A", Value: "1"}, {Name: "A", Value: "2"}, {Name: "B", Value: ""}}, Body: []byte("body")},
	} {
		got, ok := abi.DecodeHTTPRequest(abi.EncodeHTTPRequest(want))
		if !ok || got.Method != want.Method || got.URL != want.URL || !reflect.DeepEqual(got.Header, want.Header) || string(got.Body) != string(want.Body) {
			t.Errorf("%+v decoded as %+v, %v", want, got, ok)
		}
	}
}

func TestHTTPResponseRoundTrips(t *testing.T) {
	for _, want := range []abi.HTTPResponse{
		{Kind: abi.HTTPOK, Status: 204},
		{Kind: abi.HTTPOK, Status: 200, Header: []abi.HTTPHeader{{Name: "Content-Type", Value: "text/plain"}}, Body: []byte("hi")},
		{Kind: abi.HTTPLimit, Message: "too big"},
		{Kind: abi.HTTPTimeout, Message: "slow"},
		{Kind: abi.HTTPNetwork, Message: "down"},
		{Kind: abi.HTTPInvalid, Message: "bad"},
	} {
		got, ok := abi.DecodeHTTPResponse(abi.EncodeHTTPResponse(want))
		if !ok || got.Kind != want.Kind || got.Message != want.Message || got.Status != want.Status || !reflect.DeepEqual(got.Header, want.Header) || string(got.Body) != string(want.Body) {
			t.Errorf("%+v decoded as %+v, %v", want, got, ok)
		}
	}
}

func TestMalformedHTTPEncodingsAreRefused(t *testing.T) {
	req := abi.EncodeHTTPRequest(abi.HTTPRequest{Method: "GET", URL: "http://x", Header: []abi.HTTPHeader{{Name: "A", Value: "1"}}, Body: []byte("b")})
	resp := abi.EncodeHTTPResponse(abi.HTTPResponse{Kind: abi.HTTPOK, Status: 200, Header: []abi.HTTPHeader{{Name: "A", Value: "1"}}, Body: []byte("b")})
	for n := range req {
		if _, ok := abi.DecodeHTTPRequest(req[:n]); ok {
			t.Errorf("request cut to %d bytes decoded", n)
		}
	}
	for n := range resp {
		if _, ok := abi.DecodeHTTPResponse(resp[:n]); ok {
			t.Errorf("response cut to %d bytes decoded", n)
		}
	}
	if _, ok := abi.DecodeHTTPRequest(append(req, 0)); ok {
		t.Error("request with a trailing byte decoded")
	}
	if _, ok := abi.DecodeHTTPResponse(append(resp, 0)); ok {
		t.Error("response with a trailing byte decoded")
	}
	if _, ok := abi.DecodeHTTPResponse([]byte{0}); ok {
		t.Error("kind 0 decoded")
	}
	if _, ok := abi.DecodeHTTPResponse([]byte{99, 0, 0, 0, 0}); ok {
		t.Error("an unknown kind decoded")
	}
	// A header count that promises more than the input holds must not allocate for it.
	huge := []byte{0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, 0xff, 0xff}
	if _, ok := abi.DecodeHTTPRequest(huge); ok {
		t.Error("a request with an impossible header count decoded")
	}
}
