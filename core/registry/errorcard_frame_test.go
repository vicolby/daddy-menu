// This test stays beside the code instead of in tests/ because it calls the unexported Registry.fail and reads the
// unexported outcome.tree. The frame it compares against is the shared fixture in tests/metal/testdata.

package registry

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/vicolby/daddy-menu/core/sanitize"
	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// shellErrorCardFrame is the widget_tree frame the shell's error-card reference is drawn from.
func shellErrorCardFrame(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no source file")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "tests", "metal", "testdata", "kit-host-error.frame")
}

// buildFailureFrame is the wire widget_tree fail sends when a widget cannot be built.
func buildFailureFrame(t *testing.T) []byte {
	t.Helper()
	r := &Registry{sanitizer: sanitize.New()}
	o := r.fail(context.Background(), "Widget", "Build failed", errors.New("x"))
	if len(o.tree) == 0 {
		t.Fatal("build failure produced no tree")
	}
	tree, err := abi.Decode(o.tree)
	if err != nil {
		t.Fatal(err)
	}
	if tree.Nodes[0].Kind != abi.KindCard {
		t.Fatalf("root kind %v", tree.Nodes[0].Kind)
	}
	title, reason := "", ""
	unavailable := false
	for _, n := range tree.Nodes {
		for _, p := range n.Props {
			switch {
			case n.Kind == abi.KindCard && p.Type == abi.TypeString:
				title = p.Str
			case n.Kind == abi.KindStatus && p.Type == abi.TypeString:
				reason = p.Str
			}
			if p.ID == abi.PropState && p.U32 == uint32(abi.StateUnavailable) {
				unavailable = true
			}
		}
	}
	if title != "Widget" || reason != "Build failed: x" || !unavailable {
		t.Fatalf("title %q reason %q unavailable %v", title, reason, unavailable)
	}
	var buf bytes.Buffer
	if err := wire.Write(&buf, wire.WidgetTree{ExtensionID: "Widget", Tree: o.tree}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestBuildFailureFrameIsTheShellErrorCard(t *testing.T) {
	frame := buildFailureFrame(t)
	want, err := os.ReadFile(shellErrorCardFrame(t))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(frame, want) {
		t.Fatal("shell error-card frame is not the core build-failure widget_tree")
	}
}
