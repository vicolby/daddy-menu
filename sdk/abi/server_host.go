package abi

import (
	"encoding/binary"
	"time"
)

// This file is the only statement of the dm_server process exec and filesystem contracts: the three host functions, their
// request and response encodings, their limits, and the error each failure has. All integers are little-endian.
//
// A server module calls exec or fs with a request in its own memory and gets back the length of the response, which the
// host holds until the module asks for it with take, naming a buffer of exactly that length. The host never allocates in
// the module's memory. Calling exec, fs, or take outside a server action traps and cuts the instance off, like any other
// guest fault. A response taken is gone, and a response left untaken is dropped when the action returns.
//
//	dm_server.exec(req_ptr, req_len) u32     runs one process and returns the response length.
//	dm_server.fs(req_ptr, req_len) u32       reads or writes one whole file and returns the response length.
//	dm_server.take(ptr, len)                 copies the pending response into the buffer. len must be the length the call returned.
//
//	response = status:u8 body:[rest]
//
// A status other than HostOK says the call failed, and its body is a UTF-8 message for the person to read; it never
// carries data. Only a failed call has such a body. Typed failures are the statuses, so a module tells a missing file from a
// refused one without parsing text.
//
//	exec request  = argc:u32 { len:u32 arg:[len]u8 }*argc  envc:u32 { len:u32 kv:[len]u8 }*envc  stdin:[rest]u8
//	exec response = HostOK exit:i32 stdout_len:u32 stdout:[stdout_len]u8 stderr:[rest]u8
//
// Exec runs argv with the core's environment, in which PATH is the one the core resolved for a GUI launch, plus the env
// additions, each "KEY=value" and the later one winning. A name in argv[0] without a slash is looked up on that PATH, with
// the additions applied. The process gets the stdin bytes and then end of file. A process that exits with any code is a
// success: exit is the code, or -1 for a process a signal ended.
//
//	fs request    = op:u8 path_len:u32 path:[path_len]u8 data:[rest]u8
//	fs response   = HostOK file:[rest]u8      for FSRead
//	              = HostOK                    for FSWrite
//
// A path must be absolute. It is cleaned, so "." and ".." elements and repeated separators mean what they do in a shell,
// and "~" and environment variables are not expanded. FSRead returns the whole file, which must be a regular file. FSWrite
// replaces the whole file, creating it with mode 0644 if it does not exist, and never creates a directory. A write whose
// path, after the symbolic links of its existing part are followed, is inside the running app bundle fails with
// HostPermission, so a module can never change the code it runs from.

// The limits of the host calls. Counts are per call into the extension: each action starts again from zero.
const (
	// MaxExecProcesses is how many processes one call may start, whether or not they succeed.
	MaxExecProcesses = 4
	// ExecTimeout is how long one process may run before its process group is killed.
	ExecTimeout = 10 * time.Second
	// MaxExecOutput is the cap on each of a process's stdout and stderr, in bytes.
	MaxExecOutput = 1 << 20
	// MaxFileBytes is the cap on one file read or written, in bytes.
	MaxFileBytes = 1 << 20
)

// HostStatus is the first byte of every exec and fs response. Zero is never a status.
type HostStatus uint8

// The host statuses.
const (
	// HostOK says the call succeeded.
	HostOK HostStatus = iota + 1
	// HostInvalid is a request the host refuses before doing anything: a relative path, an empty argv, a malformed
	// environment entry, or a file that is not a regular file.
	HostInvalid
	// HostNotFound is a missing file or directory, or a program that is not on PATH.
	HostNotFound
	// HostPermission is an operating system refusal, or a write inside the app bundle.
	HostPermission
	// HostLimitCount is a call past the process count.
	HostLimitCount
	// HostLimitTime is a process that ran past ExecTimeout and was killed with its process group.
	HostLimitTime
	// HostLimitOutput is a process whose stdout or stderr went past MaxExecOutput. It was killed, and no output is returned.
	HostLimitOutput
	// HostLimitSize is a file read or write past MaxFileBytes. Nothing is returned or written.
	HostLimitSize
	// HostFailed is any other failure, such as an I/O error.
	HostFailed
)

func (s HostStatus) String() string {
	switch s {
	case HostOK:
		return "ok"
	case HostInvalid:
		return "invalid"
	case HostNotFound:
		return "not found"
	case HostPermission:
		return "permission denied"
	case HostLimitCount:
		return "limit: process count"
	case HostLimitTime:
		return "limit: time"
	case HostLimitOutput:
		return "limit: output size"
	case HostLimitSize:
		return "limit: file size"
	case HostFailed:
		return "failed"
	}
	return "unknown status"
}

// Valid reports whether s is a status this version defines.
func (s HostStatus) Valid() bool { return s >= HostOK && s <= HostFailed }

// EncodeHostResponse returns the response of an exec or fs call.
func EncodeHostResponse(status HostStatus, body []byte) []byte {
	return append([]byte{byte(status)}, body...)
}

// DecodeHostResponse returns a response's status and body, or false for an empty response or an unknown status.
// The body aliases data.
func DecodeHostResponse(data []byte) (HostStatus, []byte, bool) {
	if len(data) < 1 || !HostStatus(data[0]).Valid() {
		return 0, nil, false
	}
	return HostStatus(data[0]), data[1:], true
}

// ExecRequest is one process to run.
type ExecRequest struct {
	Argv  []string
	Env   []string
	Stdin []byte
}

// EncodeExecRequest returns r in the exec request encoding.
func EncodeExecRequest(r ExecRequest) []byte {
	buf := binary.LittleEndian.AppendUint32(nil, uint32(len(r.Argv)))
	for _, a := range r.Argv {
		buf = binary.LittleEndian.AppendUint32(buf, uint32(len(a)))
		buf = append(buf, a...)
	}
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(r.Env)))
	for _, kv := range r.Env {
		buf = binary.LittleEndian.AppendUint32(buf, uint32(len(kv)))
		buf = append(buf, kv...)
	}
	return append(buf, r.Stdin...)
}

// DecodeExecRequest bounds-checks data and returns its request, or false for input that is short or overruns. The Stdin
// aliases data.
func DecodeExecRequest(data []byte) (ExecRequest, bool) {
	var r ExecRequest
	var ok bool
	if r.Argv, data, ok = decodeStrings(data); !ok {
		return ExecRequest{}, false
	}
	if r.Env, data, ok = decodeStrings(data); !ok {
		return ExecRequest{}, false
	}
	r.Stdin = data
	return r, true
}

func decodeStrings(data []byte) ([]string, []byte, bool) {
	if len(data) < 4 {
		return nil, nil, false
	}
	n := binary.LittleEndian.Uint32(data)
	data = data[4:]
	// Each string takes at least its 4-byte length, which bounds n by the input before anything is allocated.
	if uint64(n) > uint64(len(data))/4 {
		return nil, nil, false
	}
	out := make([]string, 0, n)
	for range n {
		if len(data) < 4 {
			return nil, nil, false
		}
		l := binary.LittleEndian.Uint32(data)
		data = data[4:]
		if uint64(l) > uint64(len(data)) {
			return nil, nil, false
		}
		out = append(out, string(data[:l]))
		data = data[l:]
	}
	return out, data, true
}

// ExecResult is the body of a HostOK exec response.
type ExecResult struct {
	// ExitCode is the process's exit code, or -1 when a signal ended it.
	ExitCode int32
	Stdout   []byte
	Stderr   []byte
}

// EncodeExecResult returns r as the body of a HostOK exec response.
func EncodeExecResult(r ExecResult) []byte {
	buf := binary.LittleEndian.AppendUint32(nil, uint32(r.ExitCode))
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(r.Stdout)))
	buf = append(buf, r.Stdout...)
	return append(buf, r.Stderr...)
}

// DecodeExecResult bounds-checks a HostOK exec body and returns its result, or false for one that is short or overruns.
// The output aliases data.
func DecodeExecResult(data []byte) (ExecResult, bool) {
	if len(data) < 8 {
		return ExecResult{}, false
	}
	r := ExecResult{ExitCode: int32(binary.LittleEndian.Uint32(data))}
	n := binary.LittleEndian.Uint32(data[4:])
	data = data[8:]
	if uint64(n) > uint64(len(data)) {
		return ExecResult{}, false
	}
	r.Stdout, r.Stderr = data[:n], data[n:]
	return r, true
}

// FSOp is the operation of an fs request. Zero is never an operation.
type FSOp uint8

// The filesystem operations.
const (
	// FSRead reads a whole file.
	FSRead FSOp = iota + 1
	// FSWrite replaces a whole file.
	FSWrite
)

// FSRequest is one file operation. Data is the new content for FSWrite and empty for FSRead.
type FSRequest struct {
	Op   FSOp
	Path string
	Data []byte
}

// EncodeFSRequest returns r in the fs request encoding.
func EncodeFSRequest(r FSRequest) []byte {
	buf := append(make([]byte, 0, 5+len(r.Path)+len(r.Data)), byte(r.Op))
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(r.Path)))
	buf = append(buf, r.Path...)
	return append(buf, r.Data...)
}

// DecodeFSRequest bounds-checks data and returns its request, or false for input that is short, overruns, or has an
// unknown operation. The Data aliases data.
func DecodeFSRequest(data []byte) (FSRequest, bool) {
	if len(data) < 5 {
		return FSRequest{}, false
	}
	r := FSRequest{Op: FSOp(data[0])}
	n := binary.LittleEndian.Uint32(data[1:])
	data = data[5:]
	if r.Op != FSRead && r.Op != FSWrite || uint64(n) > uint64(len(data)) {
		return FSRequest{}, false
	}
	r.Path, r.Data = string(data[:n]), data[n:]
	return r, true
}
