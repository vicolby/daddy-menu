package e2e_test

import (
	"context"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

const sdkRefreshView = `package main
import (
	"fmt"
	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
	"github.com/vicolby/daddy-menu/sdk/widget"
)
func main() {}
var text, icon int
var reply string
func init() {
	widget.Render(func() view.Node {
		return view.Card("SDK refresh buttons",
			view.Text(fmt.Sprintf("text=%d icon=%d reply=%s", text, icon, reply)),
			view.Button("Refresh", 1, []byte("text-payload")).Key("text"),
			view.IconButton(abi.IconRefresh, "Reload", 2, []byte("icon-payload")).Key("icon"),
		).Time("10:16")
	})
	widget.OnEvent(func(ctx *widget.Context, ev view.Event) {
		if ev.Kind != view.EventPress { return }
		if ev.Handler == 1 { text++ }
		if ev.Handler == 2 { icon++ }
		ctx.Invoke("echo", ev.Payload)
	})
	widget.OnMessage(func(m widget.Message) { reply = string(m.Output) })
}
`

// Issue 123's oracle is that the English label is ordinary text, while only the
// explicit IconButton occupies the corner. Both actions must retain their own
// handler and payload through the SDK's exported render/event/message functions.
func TestSDKRenderKeepsRefreshTextAndIconActionsSeparate(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installServerProbe(t, home, "sdkbuttons", sdkRefreshView, serverProbeServer)
	cmd, l, d := startDriverIn(t, home)
	l.waitFor(`shell: connected to core`)
	d.do("open-popover")
	waitWidget(t, d, "sdkbuttons", "text=", "text=0 icon=0 reply=")
	raw, err := hex.DecodeString(d.query("tree-bytes sdkbuttons")[0])
	if err != nil {
		t.Fatal(err)
	}
	tree, err := abi.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	var textKey, iconKey uint64
	for _, n := range tree.Nodes {
		for _, p := range n.Props {
			if p.ID != abi.PropText {
				continue
			}
			if p.Str == "Refresh" {
				if n.Kind != abi.KindButton {
					t.Fatalf("Refresh kind=%v, want text button", n.Kind)
				}
				textKey = n.Key
			}
			if p.Str == "Reload" {
				if n.Kind != abi.KindIconButton {
					t.Fatalf("Reload kind=%v, want icon button", n.Kind)
				}
				iconKey = n.Key
			}
		}
	}
	if textKey == 0 || iconKey == 0 || textKey == iconKey {
		t.Fatalf("missing or aliased button keys: text=%d icon=%d", textKey, iconKey)
	}
	lines := drawLines(t, d)
	if _, ok := glyphRun(t, lines, "Refresh"); !ok {
		t.Fatal("the text Refresh button is not drawn")
	}
	if _, ok := glyphRun(t, lines, refreshGlyph); !ok {
		t.Fatal("the explicit refresh icon is not drawn")
	}
	if _, ok := glyphRun(t, lines, "Reload"); ok {
		t.Fatal("the icon's accessible label is painted as button text")
	}
	t.Logf("initial product draw-list:\n%s", strings.Join(lines, "\n"))
	for _, step := range []struct {
		key  uint64
		want string
	}{
		{textKey, "text=1 icon=0 reply=echo:text-payload"},
		{iconKey, "text=1 icon=1 reply=echo:icon-payload"},
		{textKey, "text=2 icon=1 reply=echo:text-payload"},
	} {
		if got := d.do("click sdkbuttons " + strconv.FormatUint(step.key, 10)); got != "ok" {
			t.Fatal(got)
		}
		waitWidget(t, d, "sdkbuttons", "text=", step.want)
		waitDrawn(t, d, step.want)
		t.Logf("product rendered after click: %s", step.want)
	}
	t.Logf("final product draw-list:\n%s", strings.Join(drawLines(t, d), "\n"))
	d.stdin.Close()
	l.waitEnd(hangGuard())
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	t.Logf("product log:\n%s", strings.Join(l.seen, "\n"))

	if os.Getenv("DM_NATIVE_UI_TEST") == "1" {
		requireLiveDesktop(t)
		cmd, l := startShell(t, binaries(t), "HOME="+home)
		l.waitFor(`^core: popover visible=false$`)
		popover := func(args ...string) {
			t.Helper()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, "swift", append([]string{"./testdata/live-popover.swift", strconv.Itoa(cmd.Process.Pid)}, args...)...).CombinedOutput()
			if err != nil {
				t.Fatalf("native popover %v: %v\n%s", args, err, out)
			}
		}
		popover("open")
		l.waitFor(`^core: popover visible=true$`)
		popover("capture", filepath.Join(os.Getenv("DM_LIVE_EVIDENCE"), "sdk-refresh-buttons.png"))
		cmd.Process.Kill()
		l.waitEnd(hangGuard())
		if err := cmd.Wait(); err == nil {
			t.Fatal("killed native shell unexpectedly exited successfully")
		}
	}
}

// A forgotten callback and a callback returning an invalid tree must stop that
// widget visibly, without preventing a healthy sibling from rendering.
func TestSDKRenderGuardsFailVisiblyWithoutBreakingOtherWidgets(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installServerProbe(t, home, "healthy", `package main
import (
	"github.com/vicolby/daddy-menu/sdk/view"
	"github.com/vicolby/daddy-menu/sdk/widget"
)
func main() {}
func init() { widget.Render(func() view.Node { return view.Card("Healthy sibling", view.Text("render remains available")) }) }
`, "")
	for id, init := range map[string]string{
		"unsetrender":   "widget.Render(nil)",
		"invalidrender": "widget.Render(func() view.Node { return view.Card(\"Invalid\", view.Button(\"Refresh\", 1, nil)).Time(\"10:16\") })",
	} {
		source := `package main
import (
	"github.com/vicolby/daddy-menu/sdk/view"
	"github.com/vicolby/daddy-menu/sdk/widget"
)
var _ = view.Text
func main() {}
func init() { ` + init + ` }
`
		installServerProbe(t, home, id, source, "")
	}
	cmd, l, d := startDriverIn(t, home)
	l.waitFor(`shell: connected to core`)
	d.do("open-popover")
	for _, id := range []string{"unsetrender", "invalidrender"} {
		deadline := time.Now().Add(hangGuard())
		pattern := "widget=" + id + " .*host=Stopped_Responding"
		for !containsLine(d.query("tree-summary"), pattern) && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		summaries := d.query("tree-summary")
		if !containsLine(summaries, pattern) {
			summary := strings.Join(summaries, "\n")
			t.Fatalf("%s was not shown as stopped: %s", id, summary)
		}
		t.Logf("product state: %s", strings.Join(summaries, "\n"))
	}
	waitWidget(t, d, "healthy", "render remains", "render remains available")
	frame := strings.Join(drawLines(t, d), "\n")
	for _, want := range []string{"Stopped responding", "Healthy sibling", "render remains available"} {
		if !drawListContains(frame, want) {
			t.Fatalf("%q is absent from the full product frame:\n%s", want, frame)
		}
	}
	t.Logf("product draw-list with failed widgets and healthy sibling:\n%s", frame)
	d.stdin.Close()
	l.waitEnd(hangGuard())
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	t.Logf("product log:\n%s", strings.Join(l.seen, "\n"))
}
