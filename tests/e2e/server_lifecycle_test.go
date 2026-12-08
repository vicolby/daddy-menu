package e2e_test

import (
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// These fixtures exercise the real shell input, wire, core, builder, Wasm host and retained drawing together.
const serverProbeView = `package main
import (
	"fmt"
	"strings"
	"unsafe"
	"github.com/vicolby/daddy-menu/sdk/view"
	"github.com/vicolby/daddy-menu/sdk/widget"
)
func main() {}
var out []byte
var messages []string
var step, clicks int
//go:wasmimport dm_view invoke
func rawInvoke(ep, en, ap, an, ip, n uint32) uint32
func illegal() {
	a := "echo"
	rawInvoke(0, 0, uint32(uintptr(unsafe.Pointer(unsafe.StringData(a)))), uint32(len(a)), 0, 0)
}
func init() {
	widget.OnEvent(func(ctx *widget.Context, ev view.Event) {
		if ev.Kind == view.EventShown { SHOWN; return }
		if ev.Handler == 1 { step++; PRESS }
		if ev.Handler == 2 { clicks++ }
		if ev.Handler == 3 { panic("view stopped") }
	})
	widget.OnMessage(func(m widget.Message) {
		MESSAGE
		if m.Err != "" { messages = append(messages, fmt.Sprintf("%d:err:%s", m.ID, m.Err)) } else {
			messages = append(messages, fmt.Sprintf("%d:ok:%s", m.ID, m.Output))
		}
	})
}
//go:wasmexport render
func render(ptr, n uint32) uint64 {
	RENDER
	tree, err := view.Finish(view.Card("Server probe",
		view.Text(fmt.Sprintf("probe clicks=%d msgs=%s", clicks, strings.Join(messages, "|"))),
		view.Row(view.Button("Run", 1, nil), view.Button("Ping", 2, nil), view.Button("Stop view", 3, nil))))
	if err != nil { panic(err) }
	out = tree
	return uint64(uintptr(unsafe.Pointer(&out[0])))<<32 | uint64(len(out))
}
`

const serverProbeServer = `package main
import (
	"errors"
	"strconv"
	"time"
	"github.com/vicolby/daddy-menu/sdk/server"
)
func main() {}
var count int
func init() {
	server.Action("echo", func(in []byte) ([]byte, error) { return append([]byte("echo:"), in...), nil })
	server.Action("count", func([]byte) ([]byte, error) { count++; return []byte(strconv.Itoa(count)), nil })
	server.Action("slow", func([]byte) ([]byte, error) { server.Log("slow started"); time.Sleep(time.Second); return []byte("slow"), nil })
	server.Action("hang", func([]byte) ([]byte, error) { server.Log("hang started"); for {} })
	server.Action("panic", func([]byte) ([]byte, error) { time.Sleep(300*time.Millisecond); panic("server panic") })
	server.Action("fail", func([]byte) ([]byte, error) { return nil, errors.New("not available") })
	server.Action("now", func([]byte) ([]byte, error) { server.Log("clock asked"); return []byte(strconv.FormatInt(server.Now().UnixNano(), 10)), nil })
}
`

func probeView(shown, press, message, render string) string {
	return strings.NewReplacer("SHOWN", shown, "PRESS", press, "MESSAGE", message, "RENDER", render).Replace(serverProbeView)
}

func installServerProbe(t *testing.T, home, id, view, server string) string {
	t.Helper()
	set, err := seed.Defaults()
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(home, ".daddy-menu", "extensions")
	if _, err := seed.Seed(workspace, set); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"go.mod":       strings.Replace(string(set.Files["starter/go.mod"]), "module starter", "module "+id, 1),
		"view/main.go": view,
	}
	if server != "" {
		files["server/main.go"] = server
	}
	dir := filepath.Join(workspace, id)
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func waitProbe(t *testing.T, d *driver, want string) string {
	t.Helper()
	deadline := time.Now().Add(hangGuard())
	got := ""
	for time.Now().Before(deadline) {
		got = textWithPrefix(t, d, "probe", "probe ")
		if strings.Contains(got, want) {
			t.Logf("shell retained text: %s", got)
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("shell shows %q, want %q", got, want)
	return ""
}

func pressProbe(t *testing.T, d *driver, label string) {
	t.Helper()
	pressServerWidget(t, d, "probe", label)
}

func pressServerWidget(t *testing.T, d *driver, id, label string) {
	t.Helper()
	raw, err := hex.DecodeString(d.query("tree-bytes " + id)[0])
	if err != nil {
		t.Fatal(err)
	}
	tree, err := abi.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range tree.Nodes {
		if n.Kind == abi.KindButton {
			for _, p := range n.Props {
				if p.ID == abi.PropText && p.Str == label {
					if reply := d.do("click " + id + " " + strconv.FormatUint(n.Key, 10)); reply != "ok" {
						t.Fatal(reply)
					}
					t.Logf("shell click: %s", label)
					return
				}
			}
		}
	}
	t.Fatalf("no button %q", label)
}

func startProbe(t *testing.T, home string) (*logs, *driver) {
	t.Helper()
	cmd, l, d := startDriverIn(t, home)
	t.Cleanup(func() {
		cmd.Process.Kill()
		l.waitEnd(hangGuard())
		t.Logf("product log:\n%s", strings.Join(l.seen, "\n"))
	})
	l.waitFor(`shell: connected to core`)
	waitProbe(t, d, "probe clicks=0 msgs=")
	d.do("open-popover")
	return l, d
}

func probeDrawing(t *testing.T, d *driver, want string) {
	t.Helper()
	waitDrawn(t, d, want)
	t.Logf("shell draw-list:\n%s", strings.Join(d.query("draw-list"), "\n"))
}

func TestServerRoutingOrderingAndResponsiveViewThroughShell(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installServerProbe(t, home, "backend", probeView("", "", "", ""), serverProbeServer)
	installServerProbe(t, home, "probe", probeView("", `
		ctx.Invoke("echo", []byte("own"))
		ctx.InvokeExtension("backend", "slow", nil)
		ctx.InvokeExtension("backend", "echo", []byte("queued"))
		ctx.InvokeExtension("backend", "count", nil)
	`, "", ""), serverProbeServer)
	l, d := startProbe(t, home)
	pressProbe(t, d, "Run")
	l.waitFor(`extension backend: slow started`)
	pressProbe(t, d, "Ping")
	got := waitProbe(t, d, "probe clicks=1")
	if strings.Contains(got, "2:ok:slow") {
		t.Fatal("server held up the view")
	}
	waitProbe(t, d, "2:ok:slow|3:ok:echo:queued|4:ok:1")
	probeDrawing(t, d, "1:ok:echo:own")
}

func TestServerDeadlineFailsQueueAndNextInvokeRecoversThroughShell(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installServerProbe(t, home, "probe", probeView("", `
		if step == 1 { ctx.Invoke("count", nil) }
		if step == 2 { ctx.Invoke("hang", nil); ctx.Invoke("echo", nil); ctx.Invoke("echo", nil) }
		if step == 3 { ctx.Invoke("count", nil) }
	`, "", ""), serverProbeServer)
	l, d := startProbe(t, home)
	pressProbe(t, d, "Run")
	waitProbe(t, d, "1:ok:1")
	pressProbe(t, d, "Run")
	l.waitFor(`extension probe: hang started`)
	start := time.Now()
	waitProbe(t, d, `4:err:The server for "probe" stopped responding`)
	if elapsed := time.Since(start); elapsed < 19*time.Second || elapsed > 25*time.Second {
		t.Fatalf("default deadline elapsed %v, want 20s", elapsed)
	}
	got := waitProbe(t, d, `2:err:The server for "probe" stopped responding|3:err:The server for "probe" stopped responding|4:err:The server for "probe" stopped responding`)
	if strings.Contains(got, "ok:echo") {
		t.Fatal("queued action replayed after cut-off")
	}
	pressProbe(t, d, "Run")
	waitProbe(t, d, "5:ok:1")
	probeDrawing(t, d, "5:ok:1")
}

func TestServerTrapFailsQueueAndNextInvokeRecoversThroughShell(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installServerProbe(t, home, "probe", probeView("", `
		if step == 1 { ctx.Invoke("panic", nil); ctx.Invoke("echo", nil); ctx.Invoke("echo", nil) } else { ctx.Invoke("count", nil) }
	`, "", ""), serverProbeServer)
	_, d := startProbe(t, home)
	pressProbe(t, d, "Run")
	waitProbe(t, d, `1:err:The server for "probe" stopped responding|2:err:The server for "probe" stopped responding|3:err:The server for "probe" stopped responding`)
	pressProbe(t, d, "Run")
	waitProbe(t, d, "4:ok:1")
	probeDrawing(t, d, "4:ok:1")
}

func TestIllegalViewInvokesAreStoppedThroughShell(t *testing.T) {
	t.Parallel()
	for _, export := range []string{"render", "on_message"} {
		t.Run(export, func(t *testing.T) {
			home := shortTemp(t)
			press, message, render := "", "", ""
			if export == "render" {
				render = "if step > 0 { illegal() }"
			} else {
				press, message = `ctx.Invoke("echo", nil)`, "illegal()"
			}
			installServerProbe(t, home, "probe", probeView("", press, message, render), serverProbeServer)
			l, d := startProbe(t, home)
			pressProbe(t, d, "Run")
			l.waitFor(fmt.Sprintf(`registry: probe: %s stopped responding`, export))
			probeDrawing(t, d, "Stopped responding")
			t.Logf("shell host state: %s", d.query("tree-summary probe"))
		})
	}
}

func TestClosedViewDiscardsServerResultThroughShell(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installServerProbe(t, home, "probe", probeView(`ctx.Invoke("echo", []byte("shown"))`, `ctx.Invoke("slow", nil)`, "", ""), serverProbeServer)
	l, d := startProbe(t, home)
	waitProbe(t, d, "2:ok:echo:shown")
	pressProbe(t, d, "Run")
	l.waitFor(`extension probe: slow started`)
	pressProbe(t, d, "Stop view")
	l.waitFor(`registry: probe: on_event stopped responding`)
	probeDrawing(t, d, "Stopped responding")
	d.do("close-popover")
	d.do("open-popover")
	got := waitProbe(t, d, "1:ok:echo:shown")
	if got != "probe clicks=0 msgs=1:ok:echo:shown" {
		t.Fatalf("replacement received stale data: %s", got)
	}
	probeDrawing(t, d, "1:ok:echo:shown")
}

func TestRemovedExtensionStopsServerQueueThroughShell(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	backend := installServerProbe(t, home, "backend", probeView("", "", "", ""), serverProbeServer)
	installServerProbe(t, home, "probe", probeView("", `ctx.InvokeExtension("backend", "hang", nil); ctx.InvokeExtension("backend", "echo", nil); ctx.InvokeExtension("backend", "count", nil)`, "", ""), "")
	cmd, l, d := startDriverIn(t, home, devTriggerEnv+"=1")
	pid, err := strconv.Atoi(l.waitFor(`^core: listening pid=(\d+)$`)[1])
	if err != nil {
		t.Fatal(err)
	}
	l.waitForAll(`shell: connected to core`, `^core: dev trigger armed`)
	if err := syscall.Kill(pid, syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	waitProbe(t, d, "probe clicks=0 msgs=")
	d.do("open-popover")
	t.Cleanup(func() {
		cmd.Process.Kill()
		l.waitEnd(hangGuard())
		t.Logf("product log:\n%s", strings.Join(l.seen, "\n"))
	})
	pressProbe(t, d, "Run")
	l.waitFor(`extension backend: hang started`)
	if err := os.RemoveAll(backend); err != nil {
		t.Fatal(err)
	}
	// The development trigger calls the production registry's Sync on the real workspace.
	if err := syscall.Kill(pid, syscall.SIGUSR2); err != nil {
		t.Fatal(err)
	}
	waitProbe(t, d, `1:err:extension "backend" was removed|2:err:extension "backend" was removed|3:err:extension "backend" was removed`)
	probeDrawing(t, d, `removed`)
	for _, line := range d.query("tree-summary") {
		if strings.HasPrefix(line, "widget=backend ") {
			t.Fatal("removed extension remains in the shell")
		}
	}
}

func TestServerFailuresAreVisibleAndSanitizedThroughShell(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, press, server, want, drawn string
	}{
		{"build", `ctx.Invoke("echo", nil); ctx.Invoke("echo", nil)`, "package main\nfunc main() { undefinedName() }\n", "2:err:Build failed", "undefinedName"},
		{"missing-server", `ctx.Invoke("echo", nil)`, "", `1:err:extension "probe" has no server module`, "module"},
		{"not-installed", `ctx.InvokeExtension("absent", "echo", nil)`, "", `1:err:extension "absent" is not installed`, "installed"},
		{"action-error", `ctx.Invoke("fail", nil)`, serverProbeServer, "1:err:not available", "available"},
		{"unknown-action", `ctx.Invoke("unknown", nil)`, serverProbeServer, `1:err:unknown action "unknown"`, "unknown"},
		{"empty-input", `ctx.Invoke("echo", nil)`, serverProbeServer, "1:ok:echo:", "1:ok:echo:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := shortTemp(t)
			installServerProbe(t, home, "probe", probeView("", tc.press, "", ""), tc.server)
			_, d := startProbe(t, home)
			pressProbe(t, d, "Run")
			got := waitProbe(t, d, tc.want)
			if strings.Contains(got, home) || strings.ContainsRune(got, '\x1b') {
				t.Fatalf("unsanitized error: %s", got)
			}
			if tc.name == "build" && !strings.Contains(got, "undefinedName") {
				t.Fatal("build error lost compiler reason")
			}
			probeDrawing(t, d, tc.drawn)
		})
	}
}

func TestServerLogAndClockThroughShell(t *testing.T) {
	t.Parallel()
	home := shortTemp(t)
	installServerProbe(t, home, "probe", probeView("", `ctx.Invoke("now", nil)`, "", ""), serverProbeServer)
	l, d := startProbe(t, home)
	before := time.Now()
	pressProbe(t, d, "Run")
	l.waitFor(`extension probe: clock asked`)
	got := waitProbe(t, d, "1:ok:")
	nanos, err := strconv.ParseInt(strings.Split(got, "1:ok:")[1], 10, 64)
	if err != nil || nanos < before.UnixNano() || nanos > time.Now().UnixNano() {
		t.Fatalf("server clock answer %q is outside the live request interval", got)
	}
	probeDrawing(t, d, strconv.FormatInt(nanos, 10))
}

func TestModuleImportTablesStaySeparateThroughShell(t *testing.T) {
	t.Parallel()
	t.Run("view-cannot-import-server-clock", func(t *testing.T) {
		home := shortTemp(t)
		source := strings.Replace(serverProbeView, `"fmt"`, `"fmt"; "github.com/vicolby/daddy-menu/sdk/server"`, 1)
		source = strings.NewReplacer("SHOWN", "", "PRESS", "", "MESSAGE", "", "RENDER", "_ = server.Now()").Replace(source)
		installServerProbe(t, home, "probe", source, "")
		_, l, d := startDriverIn(t, home)
		l.waitFor(`shell: connected to core`)
		d.do("open-popover")
		deadline := time.Now().Add(hangGuard())
		reason := ""
		for time.Now().Before(deadline) {
			reason = textWithPrefix(t, d, "probe", "Could not start")
			if strings.Contains(reason, "dm_server.clock") {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if !strings.Contains(reason, "dm_server.clock") {
			t.Fatalf("view import refusal = %q", reason)
		}
		t.Logf("shell error card reason: %s", reason)
		probeDrawing(t, d, "Could not start")
	})
	t.Run("server-cannot-import-view-invoke", func(t *testing.T) {
		home := shortTemp(t)
		source := serverProbeServer + `
//go:wasmimport dm_view invoke
func forbidden(ep, en, ap, an, ip, n uint32) uint32
`
		source = strings.Replace(source, `return append([]byte("echo:"), in...), nil`, `forbidden(0, 0, 0, 0, 0, 0); return in, nil`, 1)
		installServerProbe(t, home, "probe", probeView("", `ctx.Invoke("echo", nil)`, "", ""), source)
		_, d := startProbe(t, home)
		pressProbe(t, d, "Run")
		waitProbe(t, d, "1:err:Could not start")
		probeDrawing(t, d, "dm_view.invoke")
	})
}

func TestLiveServerResultAfterPopoverOpens(t *testing.T) {
	t.Parallel()
	if os.Getenv("DM_NATIVE_UI_TEST") != "1" {
		t.Skip("set DM_NATIVE_UI_TEST=1 to drive the real menu bar and display")
	}
	evidence := os.Getenv("DM_LIVE_EVIDENCE")
	if evidence == "" {
		evidence = t.TempDir()
	}
	if err := os.MkdirAll(evidence, 0o755); err != nil {
		t.Fatal(err)
	}
	home := shortTemp(t)
	installFixture(t, home, "serverdata")
	cmd, l := startShell(t, binaries(t), "HOME="+home)
	l.waitFor(`extension serverdata: greet reply #1`)
	popover := func(args ...string) {
		t.Helper()
		out, err := exec.Command("swift", append([]string{"./testdata/live-popover.swift", strconv.Itoa(cmd.Process.Pid)}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("live-popover %v: %v\n%s", args, err, out)
		}
	}
	popover("open")
	l.waitFor(`extension serverdata: greet reply #2`)
	popover("capture", filepath.Join(evidence, "server-result-open.png"))
	popover("close")
	popover("open")
	l.waitFor(`extension serverdata: greet reply #3`)
	popover("capture", filepath.Join(evidence, "server-result-reopen.png"))
	popover("close")
	cmd.Process.Kill()
	l.waitEnd(hangGuard())
	if err := os.WriteFile(filepath.Join(evidence, "server-native.log"), []byte(strings.Join(l.seen, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
