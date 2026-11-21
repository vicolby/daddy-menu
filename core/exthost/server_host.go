package exthost

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// ServerConfig configures the privileged dm_server host functions beyond log and clock: process exec and filesystem
// read and write. The zero value is the architecture's defaults.
type ServerConfig struct {
	// ExecPATH returns the PATH a process runs with. It is called at most once, on the first exec, and an empty answer
	// means the core's own PATH. The core's GUI launch resolves a fuller PATH than launchd's, and a caller passes it here.
	ExecPATH func() string
	// AppBundle is the app bundle no write may reach. Empty means the bundle the running executable is inside, if any.
	AppBundle string
	// Limits overrides DefaultServerLimits field by field; a zero field keeps its default.
	Limits ServerLimits
}

// ServerLimits are the limits of the process and filesystem host functions, whose values are in sdk/abi.
type ServerLimits struct {
	// ExecProcesses is how many processes one call into the extension may start.
	ExecProcesses int
	// ExecTimeout is how long one process may run before its process group is killed.
	ExecTimeout time.Duration
	// ExecOutput is the cap on each of a process's stdout and stderr, in bytes.
	ExecOutput int
	// FileBytes is the cap on one file read or written, in bytes.
	FileBytes int
}

// DefaultServerLimits is the host call table of ARCHITECTURE's extension limits for process exec and filesystem access.
func DefaultServerLimits() ServerLimits {
	return ServerLimits{
		ExecProcesses: abi.MaxExecProcesses,
		ExecTimeout:   abi.ExecTimeout,
		ExecOutput:    abi.MaxExecOutput,
		FileBytes:     abi.MaxFileBytes,
	}
}

func (l ServerLimits) withDefaults() ServerLimits {
	d := DefaultServerLimits()
	if l.ExecProcesses > 0 {
		d.ExecProcesses = l.ExecProcesses
	}
	if l.ExecTimeout > 0 {
		d.ExecTimeout = l.ExecTimeout
	}
	if l.ExecOutput > 0 {
		d.ExecOutput = l.ExecOutput
	}
	if l.FileBytes > 0 {
		d.FileBytes = l.FileBytes
	}
	return d
}

// ErrIllegalHostCall is the guest fault of a privileged host call made outside a server action.
var ErrIllegalHostCall = errors.New("exthost: process and filesystem calls are legal only while an action runs")

// serverCalls is the state of the privileged calls one call into an instance has made. It belongs to the call holding
// execMu and starts empty for each.
type serverCalls struct {
	// execs counts the processes the call has started, whether or not they succeeded.
	execs int
	// pending is the response of the last exec or fs call, until take copies it.
	pending []byte
}

// serverImports adds the dm_server functions beyond log and clock to the server kind's table.
func (h *Host) serverImports(b wazero.HostModuleBuilder) wazero.HostModuleBuilder {
	return b.
		NewFunctionBuilder().WithFunc(h.hostExec).Export("exec").
		NewFunctionBuilder().WithFunc(h.hostFS).Export("fs").
		NewFunctionBuilder().WithFunc(hostTake).Export("take")
}

// actionInstance is the instance whose action is running, or a fault: a privileged call from any other export, or from
// instantiation, panics, which wazero returns as the call's error, so it cuts the instance off like any guest fault.
func actionInstance(ctx context.Context) *Instance {
	in, _ := ctx.Value(instanceKey{}).(*Instance)
	if in == nil || in.running != Action {
		panic(ErrIllegalHostCall)
	}
	return in
}

// request reads the request a guest names, which is a fault when it lies outside linear memory.
func request(m api.Module, ptr, n uint32) []byte {
	p, ok := m.Memory().Read(ptr, n)
	if !ok {
		panic(fmt.Errorf("exthost: request %d+%d is outside linear memory", ptr, n))
	}
	return p
}

// respond holds a response for take and returns its length.
func (in *Instance) respond(status abi.HostStatus, body []byte) uint32 {
	in.calls.pending = abi.EncodeHostResponse(status, body)
	return uint32(len(in.calls.pending))
}

func failure(status abi.HostStatus, format string, args ...any) (abi.HostStatus, []byte) {
	return status, []byte(fmt.Sprintf(format, args...))
}

func (h *Host) hostExec(ctx context.Context, m api.Module, ptr, n uint32) uint32 {
	in := actionInstance(ctx)
	req := request(m, ptr, n)
	in.calls.execs++
	if in.calls.execs > h.server.limits.ExecProcesses {
		return in.respond(failure(abi.HostLimitCount, "a call may start %d processes", h.server.limits.ExecProcesses))
	}
	decoded, ok := abi.DecodeExecRequest(req)
	if !ok {
		return in.respond(failure(abi.HostInvalid, "the exec request does not decode"))
	}
	return in.respond(h.exec(ctx, decoded))
}

func (h *Host) hostFS(ctx context.Context, m api.Module, ptr, n uint32) uint32 {
	in := actionInstance(ctx)
	req := request(m, ptr, n)
	decoded, ok := abi.DecodeFSRequest(req)
	if !ok {
		return in.respond(failure(abi.HostInvalid, "the fs request does not decode"))
	}
	return in.respond(h.fs(ctx, decoded))
}

// hostTake copies the pending response into the guest's buffer, which must be exactly its length.
func hostTake(ctx context.Context, m api.Module, ptr, n uint32) {
	in := actionInstance(ctx)
	pending := in.calls.pending
	in.calls.pending = nil
	if pending == nil || uint32(len(pending)) != n || !m.Memory().Write(ptr, pending) {
		panic(fmt.Errorf("exthost: take of %d bytes at %d does not match the pending response of %d bytes", n, ptr, len(pending)))
	}
}

// bundleOf is the .app directory the path is inside, or "".
func bundleOf(path string) string {
	for dir := filepath.Dir(path); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if strings.HasSuffix(dir, ".app") {
			return dir
		}
	}
	return ""
}

// defaultAppBundle is the bundle the running executable is inside, or "" outside one.
func defaultAppBundle() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return bundleOf(exe)
}

// serverState is the resolved ServerConfig.
type serverState struct {
	ServerConfig
	limits ServerLimits
	bundle string
	// path is the PATH processes run with, resolved once by pathOnce.
	path     string
	pathOnce sync.Once
}

func newServerState(c ServerConfig) *serverState {
	s := &serverState{ServerConfig: c, limits: c.Limits.withDefaults(), bundle: c.AppBundle}
	if s.bundle == "" {
		s.bundle = defaultAppBundle()
	}
	return s
}
