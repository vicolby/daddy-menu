package e2e_test

import (
	"strings"
	"testing"
	"time"
)

func TestBusySharedServerCutOffThroughShell(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installServerProbe(t, home, "backend", probeView("", "", "", ""),
		strings.Replace(serverProbeServer, "time.Sleep(300*time.Millisecond); ", "", 1))
	installServerProbe(t, home, "first", probeView("", `ctx.InvokeExtension("backend", "slow", nil)`, "", ""), "")
	installServerProbe(t, home, "probe", probeView("", `
		if step == 1 {
			ctx.InvokeExtension("backend", "panic", nil)
			ctx.InvokeExtension("backend", "echo", []byte("queued1"))
			ctx.InvokeExtension("backend", "echo", []byte("queued2"))
		} else { ctx.InvokeExtension("backend", "count", nil) }
	`, "", ""), "")
	l, d := startProbe(t, home)
	// Widgets finish their initial builds independently; probe being ready says nothing about first.
	deadline := time.Now().Add(hangGuard())
	for textWithPrefix(t, d, "first", "probe ") == "" {
		if time.Now().After(deadline) {
			t.Fatal("the first caller never rendered")
		}
		time.Sleep(20 * time.Millisecond)
	}
	pressServerWidget(t, d, "first", "Run")
	l.waitFor(`extension backend: slow started`)
	pressProbe(t, d, "Run")
	want := `1:err:The server for "backend" stopped responding|2:err:The server for "backend" stopped responding|3:err:The server for "backend" stopped responding`
	waitProbe(t, d, want)
	pressProbe(t, d, "Run")
	waitProbe(t, d, want+"|4:ok:1")
	probeDrawing(t, d, "4:ok:1")
}
