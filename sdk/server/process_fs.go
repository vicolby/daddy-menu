package server

import (
	"errors"
	"io/fs"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

// hostFunc is a privileged host function of the server import table that takes a request and answers a response.
type hostFunc uint8

const (
	callExec hostFunc = iota + 1
	callFS
)

// HostError is a failed Exec, ReadFile, or WriteFile. Its Status is the typed failure of sdk/abi, and it matches
// fs.ErrNotExist, fs.ErrPermission, ErrLimit, and ErrInvalid through errors.Is.
// Its text is meant for a person and can be returned from an action as it is; it carries no secret the call did not
// itself name.
type HostError struct {
	Status  abi.HostStatus
	Message string
}

func (e *HostError) Error() string { return e.Message }

// Is lets a HostError match the standard file errors and the limit and invalid sentinels.
func (e *HostError) Is(target error) bool {
	switch target {
	case fs.ErrNotExist:
		return e.Status == abi.HostNotFound
	case fs.ErrPermission:
		return e.Status == abi.HostPermission
	case ErrLimit:
		return e.Status >= abi.HostLimitCount && e.Status <= abi.HostLimitSize
	case ErrInvalid:
		return e.Status == abi.HostInvalid
	}
	return false
}

// The kinds of failure a host call has, for errors.Is. A missing file or program is fs.ErrNotExist and a refusal by the
// operating system or for a write inside the app bundle is fs.ErrPermission.
var (
	// ErrLimit is a count, time, output, or file size limit. The host says which in the HostError's Status.
	ErrLimit = errors.New("server: host limit exceeded")
	// ErrInvalid is a request the host refuses, such as a relative path.
	ErrInvalid = errors.New("server: invalid host request")
)

// call sends a request to a host function and decodes its response, returning the body of a HostOK one.
func call(fn hostFunc, req []byte) ([]byte, error) {
	resp, err := hostCall(fn, req)
	if err != nil {
		return nil, err
	}
	status, body, ok := abi.DecodeHostResponse(resp)
	if !ok {
		return nil, errors.New("server: the host's response does not decode")
	}
	if status != abi.HostOK {
		return nil, &HostError{Status: status, Message: string(body)}
	}
	return body, nil
}

// ExecOptions are the optional parts of an Exec.
type ExecOptions struct {
	// Env adds "KEY=value" entries to the core's environment, a later entry winning over an earlier one.
	Env []string
	// Stdin is what the process reads, followed by end of file.
	Stdin []byte
}

// ExecResult is a process that ran to its exit.
type ExecResult struct {
	// ExitCode is the process's exit code, which is not an error; it is -1 when a signal ended the process.
	ExitCode int
	Stdout   []byte
	Stderr   []byte
}

// Exec runs argv to its exit and returns its exit code and output. A program name without a slash is looked up on the
// PATH the core resolved for a GUI launch.
//
// An action may start 4 processes, each at most 10 s and 1 MiB each of stdout and stderr. A process that passes the time
// limit is killed with its process group, and one that passes the output cap is killed as well; each fails with an error
// matching ErrLimit and returns no output rather than a truncated one. A program that cannot be found matches
// fs.ErrNotExist, and one that cannot be run fs.ErrPermission.
func Exec(argv []string, opts ExecOptions) (ExecResult, error) {
	body, err := call(callExec, abi.EncodeExecRequest(abi.ExecRequest{Argv: argv, Env: opts.Env, Stdin: opts.Stdin}))
	if err != nil {
		return ExecResult{}, err
	}
	r, ok := abi.DecodeExecResult(body)
	if !ok {
		return ExecResult{}, errors.New("server: the host's exec result does not decode")
	}
	// The body is the SDK's own copy of the response, which no later call overwrites.
	return ExecResult{ExitCode: int(r.ExitCode), Stdout: r.Stdout, Stderr: r.Stderr}, nil
}

// ReadFile reads the whole of the regular file at an absolute path. A file over 1 MiB fails with an error matching
// ErrLimit, a missing one matches fs.ErrNotExist, and one the core may not read matches fs.ErrPermission.
func ReadFile(path string) ([]byte, error) {
	body, err := call(callFS, abi.EncodeFSRequest(abi.FSRequest{Op: abi.FSRead, Path: path}))
	if err != nil {
		return nil, err
	}
	return body, nil
}

// WriteFile replaces the whole of the file at an absolute path, creating it with mode 0644 when it does not exist. It
// creates no directory, so a missing parent matches fs.ErrNotExist. Data over 1 MiB fails with an error matching
// ErrLimit, and a path inside the running app bundle, or one the core may not write, matches fs.ErrPermission.
// The write is not atomic: a failure part way leaves the file short.
func WriteFile(path string, data []byte) error {
	_, err := call(callFS, abi.EncodeFSRequest(abi.FSRequest{Op: abi.FSWrite, Path: path, Data: data}))
	return err
}
