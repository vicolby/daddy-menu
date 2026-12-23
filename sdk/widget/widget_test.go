// This test stays beside the code instead of in tests/ because it drives the unexported handleEvent, the entry point the
// host calls through the module's export, with an input buffer it then overwrites.

package widget

import (
	"testing"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func TestStoredEventValueSurvivesBufferReuse(t *testing.T) {
	var stored []byte
	OnEvent(func(_ *Context, ev view.Event) {
		stored = ev.Value
	})
	t.Cleanup(func() { OnEvent(nil) })

	for _, ev := range []abi.Event{
		{Kind: abi.EventInput, Handler: 1, Payload: []byte("n"), Value: []byte("Ada!")},
		{Kind: abi.EventChange, Handler: 3, Payload: []byte("s"), Value: []byte("Dark")},
	} {
		input := abi.EncodeEvent(ev)
		handleEvent(input)
		for i := range input {
			input[i] = 0xFF
		}
		if string(stored) != string(ev.Value) {
			t.Fatalf("kind %d: render read %q, want %q", ev.Kind, stored, ev.Value)
		}
	}
}
