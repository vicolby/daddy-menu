package e2e_test

import (
	"strings"
	"testing"
)

// Both SDK callbacks may retain their input after the host frees the export's input buffer.
// Drive subsequent user events and actions through the shell before asking for the saved values.
func TestSDKPayloadsSurviveLaterCallsThroughShell(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	source := probeView("", `
		if step == 1 { kept = ev.Payload; ctx.Invoke("save", ev.Payload) }
		if step == 2 { ctx.Invoke("churn", []byte("BBBBBBBB")) }
		if step == 3 { ctx.Invoke("read", nil) }
	`, "", "")
	source = strings.Replace(source, "var messages []string", "var messages []string\nvar kept []byte", 1)
	source = strings.Replace(source, "probe clicks=%d msgs=%s", "probe clicks=%d msgs=%s kept=%s", 1)
	source = strings.Replace(source, `strings.Join(messages, "|")))`, `strings.Join(messages, "|"), kept))`, 1)
	source = strings.Replace(source, `view.Button("Run", 1, nil)`, `view.Button("Run", 1, []byte("AAAAAAAA"))`, 1)
	source = strings.Replace(source, `view.Button("Ping", 2, nil)`, `view.Button("Ping", 2, []byte("BBBBBBBB"))`, 1)
	server := serverProbeServer + `
var kept []byte
func init() {
	server.Action("save", func(in []byte) ([]byte, error) { kept = in; return []byte("saved"), nil })
	server.Action("churn", func(in []byte) ([]byte, error) { return in, nil })
	server.Action("read", func([]byte) ([]byte, error) { return kept, nil })
}
`
	installServerProbe(t, home, "probe", source, server)
	_, d := startProbe(t, home)
	pressProbe(t, d, "Run")
	assertKept := func(got string) {
		t.Helper()
		if !strings.HasSuffix(got, "kept=AAAAAAAA") {
			t.Fatalf("saved event payload changed: %s", got)
		}
	}
	assertKept(waitProbe(t, d, "1:ok:saved"))
	pressProbe(t, d, "Ping")
	assertKept(waitProbe(t, d, "probe clicks=1"))
	pressProbe(t, d, "Run")
	assertKept(waitProbe(t, d, "2:ok:BBBBBBBB"))
	pressProbe(t, d, "Run")
	got := waitProbe(t, d, "3:ok:")
	assertKept(got)
	if !strings.Contains(got, "3:ok:AAAAAAAA") {
		t.Fatalf("saved server input changed: %s", got)
	}
	probeDrawing(t, d, "3:ok:AAAAAAAA")
	probeDrawing(t, d, "kept=AAAAAAAA")
}
