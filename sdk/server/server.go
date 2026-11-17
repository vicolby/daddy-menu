// Package server connects a server module to the host's named-action ABI.
// Importing it exports the action entry point; register each action with Action.
//
// A server module is the only place privileged host functions exist. Only the normalized output of an action crosses
// back into a view, as the answer to its invoke.
package server

import (
	"bytes"
	"fmt"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

var actions = map[string]func([]byte) ([]byte, error){}

// Action registers name. A view reaches it through invoke; it runs under the 20 s action deadline, one call at a time.
// A returned error is answered to the view as the invoke's failure text, so it must not carry a secret.
// The handler receives its own copy of input and may retain it after returning.
// Call it from init.
func Action(name string, h func(input []byte) ([]byte, error)) {
	if _, dup := actions[name]; dup {
		panic(fmt.Sprintf("server: action %q is registered twice", name))
	}
	actions[name] = h
}

// run is the action export's body: it decodes the call and encodes the result.
//
//lint:ignore U1000 Used only by the wasip1 exports.
func run(call []byte) []byte {
	name, input, ok := abi.DecodeAction(call)
	if !ok {
		return abi.EncodeResult(abi.MessageError, []byte("server: action input does not decode"))
	}
	h := actions[name]
	if h == nil {
		return abi.EncodeResult(abi.MessageError, []byte(fmt.Sprintf("unknown action %q", name)))
	}
	// The call is host memory freed when the export returns, and an action may keep its input for a later call.
	out, err := h(bytes.Clone(input))
	if err != nil {
		return abi.EncodeResult(abi.MessageError, []byte(err.Error()))
	}
	return abi.EncodeResult(abi.MessageOK, out)
}
