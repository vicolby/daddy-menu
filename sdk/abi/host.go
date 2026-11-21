package abi

// This file is the only statement of the host import tables (ADR-0005). The privilege split is which table a module
// kind can import from: a view module gets ModuleView and nothing else, and only a server module gets ModuleServer.
// A new host function is a new versioned entry here, for every extension, never a function for one widget.
//
// Every function takes and returns wasm numbers; a string or byte slice is a (ptr, len) pair into the caller's memory.
//
//	dm_view.log(ptr, len)            writes the bytes to the extension log.
//	dm_view.clock() u64              is the wall clock in Unix nanoseconds.
//	dm_view.invoke(ext_ptr, ext_len, action_ptr, action_len, input_ptr, input_len) u32
//	                                 asks a server action to run and returns the id its on_message answer carries. An
//	                                 empty extension names the caller's own; otherwise it names any installed extension.
//	                                 It is legal only while on_event runs, and any other call traps and cuts the instance
//	                                 off. The answer arrives as one on_message.
//	dm_server.log(ptr, len)          as dm_view.log.
//	dm_server.clock() u64            as dm_view.clock.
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
var ViewImports = []string{"log", "clock", "invoke"}

// ServerImports are the functions of ModuleServer, in the order the ABI introduced them.
var ServerImports = []string{"log", "clock", "exec", "fs", "take"}

// ActionExport is the export of a server module that runs a named action: input EncodeAction, output EncodeResult.
const ActionExport = "action"
