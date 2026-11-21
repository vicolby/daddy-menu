package abi_test

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

// The numbers below restate the encodings by hand, so an edit that moves one fails here.
func TestExecRequestEncoding(t *testing.T) {
	got := abi.EncodeExecRequest(abi.ExecRequest{Argv: []string{"ls", "-l"}, Env: []string{"A=b"}, Stdin: []byte("in")})
	want := []byte{
		2, 0, 0, 0, 2, 0, 0, 0, 'l', 's', 2, 0, 0, 0, '-', 'l',
		1, 0, 0, 0, 3, 0, 0, 0, 'A', '=', 'b',
		'i', 'n',
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("request %x want %x", got, want)
	}
}

func TestExecRequestRoundTrip(t *testing.T) {
	for _, in := range []abi.ExecRequest{
		{},
		{Argv: []string{"true"}},
		{Argv: []string{"a", "", "c"}, Env: []string{"K=v", "L="}, Stdin: []byte{0, 1, 2}},
	} {
		got, ok := abi.DecodeExecRequest(abi.EncodeExecRequest(in))
		if !ok || len(got.Argv) != len(in.Argv) || len(got.Env) != len(in.Env) || !bytes.Equal(got.Stdin, in.Stdin) {
			t.Fatalf("got %+v %t want %+v", got, ok, in)
		}
		for i := range in.Argv {
			if got.Argv[i] != in.Argv[i] {
				t.Fatalf("argv %v want %v", got.Argv, in.Argv)
			}
		}
	}
}

func TestExecRequestRejectsMalformedInput(t *testing.T) {
	good := abi.EncodeExecRequest(abi.ExecRequest{Argv: []string{"ab"}, Env: []string{"K=v"}})
	for name, in := range map[string][]byte{
		"empty":               nil,
		"short count":         {1, 0},
		"count past input":    {255, 255, 255, 255},
		"string past input":   {1, 0, 0, 0, 9, 0, 0, 0, 'a'},
		"truncated":           good[:len(good)-1],
		"no environment list": good[:12],
	} {
		if _, ok := abi.DecodeExecRequest(in); ok {
			t.Errorf("%s: decoded", name)
		}
	}
}

func TestExecResultEncodingAndRoundTrip(t *testing.T) {
	got := abi.EncodeExecResult(abi.ExecResult{ExitCode: -1, Stdout: []byte("o"), Stderr: []byte("ee")})
	want := []byte{255, 255, 255, 255, 1, 0, 0, 0, 'o', 'e', 'e'}
	if !bytes.Equal(got, want) {
		t.Fatalf("result %x want %x", got, want)
	}
	r, ok := abi.DecodeExecResult(got)
	if !ok || r.ExitCode != -1 || string(r.Stdout) != "o" || string(r.Stderr) != "ee" {
		t.Fatalf("got %+v %t", r, ok)
	}
	for name, in := range map[string][]byte{"empty": nil, "short": got[:7], "stdout past input": {0, 0, 0, 0, 9, 0, 0, 0, 'x'}} {
		if _, ok := abi.DecodeExecResult(in); ok {
			t.Errorf("%s: decoded", name)
		}
	}
}

func TestFSRequestEncodingAndRoundTrip(t *testing.T) {
	got := abi.EncodeFSRequest(abi.FSRequest{Op: abi.FSWrite, Path: "/a", Data: []byte("xy")})
	want := []byte{2, 2, 0, 0, 0, '/', 'a', 'x', 'y'}
	if !bytes.Equal(got, want) {
		t.Fatalf("request %x want %x", got, want)
	}
	r, ok := abi.DecodeFSRequest(got)
	if !ok || !reflect.DeepEqual(r, abi.FSRequest{Op: abi.FSWrite, Path: "/a", Data: []byte("xy")}) {
		t.Fatalf("got %+v %t", r, ok)
	}
	for name, in := range map[string][]byte{
		"empty":        nil,
		"short":        {1, 0, 0, 0},
		"unknown op":   {3, 0, 0, 0, 0},
		"zero op":      {0, 0, 0, 0, 0},
		"path overrun": {1, 9, 0, 0, 0, '/'},
	} {
		if _, ok := abi.DecodeFSRequest(in); ok {
			t.Errorf("%s: decoded", name)
		}
	}
}

func TestHostResponseEncoding(t *testing.T) {
	if got := abi.EncodeHostResponse(abi.HostNotFound, []byte("m")); !bytes.Equal(got, []byte{3, 'm'}) {
		t.Fatalf("response %x", got)
	}
	status, body, ok := abi.DecodeHostResponse([]byte{1})
	if !ok || status != abi.HostOK || len(body) != 0 {
		t.Fatalf("got %v %q %t", status, body, ok)
	}
	for name, in := range map[string][]byte{"empty": nil, "zero status": {0}, "unknown status": {10}} {
		if _, _, ok := abi.DecodeHostResponse(in); ok {
			t.Errorf("%s: decoded", name)
		}
	}
}

func TestHostLimitsAreTheArchitectureOnes(t *testing.T) {
	if abi.MaxExecProcesses != 4 || abi.ExecTimeout.Seconds() != 10 || abi.MaxExecOutput != 1<<20 || abi.MaxFileBytes != 1<<20 {
		t.Fatalf("limits = %d processes, %v, %d output bytes, %d file bytes", abi.MaxExecProcesses, abi.ExecTimeout, abi.MaxExecOutput, abi.MaxFileBytes)
	}
}
