package abi

// This file is the only statement of the host import tables (ADR-0005). The privilege split is which table a module
// kind can import from: a view module gets ModuleView and nothing else, and only a server module gets ModuleServer.
// A new host function is a new versioned entry here, for every extension, never a function for one widget.
//
// Every function takes and returns wasm numbers; a string or byte slice is a (ptr, len) pair into the caller's memory.
//
//	dm_view.log(ptr, len)            writes the bytes to the extension log.
//	dm_view.clock() u64              is the wall clock in Unix nanoseconds.
//	dm_view.zone(buf_ptr, buf_cap) u32
//	                                 writes the host's local time zone to buf as TZif data (RFC 8536) when it fits, and
//	                                 returns its length, so a call with buf_cap 0 asks for the length. 0 means UTC. The
//	                                 SDK calls it once as the module starts and makes the zone time.Local, which WASI
//	                                 otherwise leaves UTC. A module started later sees a later change of zone.
//	dm_view.invoke(ext_ptr, ext_len, action_ptr, action_len, input_ptr, input_len) u32
//	                                 asks a server action to run and returns the id its on_message answer carries. An
//	                                 empty extension names the caller's own; otherwise it names any installed extension.
//	                                 It is legal only while on_event runs, and any other call traps and cuts the instance
//	                                 off. The answer arrives as one on_message.
//	dm_server.log(ptr, len)          as dm_view.log.
//	dm_server.clock() u64            as dm_view.clock.
//	dm_server.zone(buf_ptr, buf_cap) u32
//	                                 as dm_view.zone.
//	dm_server.http(req_ptr, req_len, buf_ptr, buf_cap) u32
//	                                 makes one HTTP request, encoded as in http.go, and writes the encoded response to
//	                                 buf when it fits; the result is the response's length, or 0 when there is none.
//	                                 A response longer than buf_cap is kept, and a call with req_len 0 collects it into a
//	                                 buffer of that length. Limits follow ARCHITECTURE.md's Extension limits; failures
//	                                 use the response kinds defined in http.go, never truncated data.
//	                                 It is legal only while a server action runs, and any other call
//	                                 traps and cuts the instance off.
//	dm_server.exec(req_ptr, req_len) u32
//	dm_server.fs(req_ptr, req_len) u32
//	dm_server.take(ptr, len)         run one process, read or write one whole file, and fetch the pending response.
//	                                 Their contracts, encodings, and limits are in server_host.go.

// The host module names.
const (
	ModuleView   = "dm_view"
	ModuleServer = "dm_server"
)

// ViewImports are the functions of ModuleView, in the order the ABI introduced them.
var ViewImports = []string{"log", "clock", "invoke", "zone"}

// ServerImports are the functions of ModuleServer, in the order the ABI introduced them.
var ServerImports = []string{"log", "clock", "http", "exec", "fs", "take", "zone"}

// ActionExport is the export of a server module that runs a named action: input EncodeAction, output EncodeResult.
const ActionExport = "action"
