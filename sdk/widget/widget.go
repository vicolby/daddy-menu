// Package widget connects a view module to the host's render, event, and server-action ABI.
// Importing it exports render, on_event, and on_message, so every view module imports it and sets its tree with Render.
//
// A widget handles user input and the host's shown event with OnEvent, whose Context is the only place a view can ask a
// server action to run, and handles the answers with OnMessage. render never invokes, and neither does OnMessage, so a
// server result cannot start another fetch.
package widget

import (
	"bytes"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

// Request identifies one invoke. Its answer's Message carries the same ID.
type Request uint32

// Context is what an OnEvent handler receives. It is valid only while the handler runs.
type Context struct{}

// Invoke asks the named action of this extension's server module to run with input, and returns at once.
// The answer arrives later through OnMessage.
func (Context) Invoke(action string, input []byte) Request {
	return Context{}.InvokeExtension("", action, input)
}

// InvokeExtension is Invoke on another extension's server module. An empty extension names this one.
func (Context) InvokeExtension(extension, action string, input []byte) Request {
	return Request(invoke(extension, action, input))
}

// Message is the answer to one invoke.
type Message struct {
	// ID is the Request the answer belongs to.
	ID Request
	// Err is the failure text, empty when the action succeeded.
	Err string
	// Output is the action's output on success.
	Output []byte
}

var (
	render    func() view.Node
	onEvent   func(*Context, view.Event)
	onMessage func(Message)
	//lint:ignore U1000 Used only by the wasip1 exports.
	out []byte
)

// Render sets the function that describes what the widget shows. Call it from init.
// The host calls it whenever the widget needs a frame, so it must be pure and cheap: read module variables and build a tree.
// A tree view.Finish refuses, or no Render at all, panics inside render, which the host handles as a cut-off.
func Render(f func() view.Node) { render = f }

// OnEvent sets the handler for user input and the shown event. Call it from init.
// The handler receives a copy of the event payload and value and may retain them after returning.
func OnEvent(h func(*Context, view.Event)) { onEvent = h }

// OnMessage sets the handler for server-action answers. Call it from init.
func OnMessage(h func(Message)) { onMessage = h }

//lint:ignore U1000 Used only by the wasip1 exports.
func renderTree() []byte {
	if render == nil {
		panic("widget: no Render set; call widget.Render from init")
	}
	tree, err := view.Finish(render())
	if err != nil {
		panic("widget: " + err.Error())
	}
	return tree
}

//lint:ignore U1000 Used only by the wasip1 exports.
func handleEvent(input []byte) {
	ev, ok := view.DecodeEvent(input)
	if !ok {
		panic("widget: on_event input does not decode")
	}
	// The input is host memory freed when the export returns, and a handler may keep the payload and value for a later render.
	ev.Payload = bytes.Clone(ev.Payload)
	ev.Value = bytes.Clone(ev.Value)
	if onEvent != nil {
		onEvent(&Context{}, ev)
	}
}

//lint:ignore U1000 Used only by the wasip1 exports.
func handleMessage(input []byte) {
	m, ok := abi.DecodeMessage(input)
	if !ok {
		panic("widget: on_message input does not decode")
	}
	msg := Message{ID: Request(m.ID)}
	if m.Status == abi.MessageError {
		msg.Err = string(m.Payload)
		if msg.Err == "" {
			msg.Err = "the server action failed"
		}
	} else {
		msg.Output = append([]byte(nil), m.Payload...)
	}
	if onMessage != nil {
		onMessage(msg)
	}
}
