package exthost_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

func loadServer(t *testing.T, h *exthost.Host, name string, opts ...exthost.LoadOption) *exthost.Instance {
	t.Helper()
	in, err := h.Load(context.Background(), fixture(t, name), exthost.KindServer, opts...)
	if err != nil {
		t.Fatalf("Load(%s) as a server: %v", name, err)
	}
	t.Cleanup(func() { in.Close(context.Background()) })
	return in
}

// action runs a named action and returns its decoded result.
func action(t *testing.T, in *exthost.Instance, name, input string) (abi.MessageStatus, string, error) {
	t.Helper()
	res, err := in.Call(context.Background(), exthost.Action, abi.EncodeAction(name, []byte(input)))
	if err != nil {
		return 0, "", err
	}
	status, payload, ok := abi.DecodeResult(res.Output)
	if !ok {
		t.Fatalf("action %s returned %v, which is not a result", name, res.Output)
	}
	return status, string(payload), nil
}

func TestImportTablesAreExactlyTheABIOnes(t *testing.T) {
	h, _ := newHost(t, exthost.Config{})
	for kind, want := range map[exthost.Kind][]string{exthost.KindView: abi.ViewImports, exthost.KindServer: abi.ServerImports} {
		if got := h.Imports(kind); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Errorf("kind %d imports %v, want %v", kind, got, want)
		}
	}
	// A view's table is the unprivileged one: log, clock, the local time zone, and the one crossing, invoke.
	if got := h.Imports(exthost.KindView); !slices.Equal(got, []string{"clock", "invoke", "log", "zone"}) {
		t.Fatalf("the view import table is %v, want only log, clock, zone, and invoke", got)
	}
}

func TestViewModuleImportingAServerFunctionDoesNotInstantiate(t *testing.T) {
	h, _ := newHost(t, exthost.Config{})
	_, err := h.Load(context.Background(), fixture(t, "serverimport"), exthost.KindView)
	if err == nil || !strings.Contains(err.Error(), "dm_server.http") {
		t.Fatalf("Load error = %v, want a refusal naming dm_server.http", err)
	}
}

func TestServerModuleCannotImportTheViewInvoke(t *testing.T) {
	h, _ := newHost(t, exthost.Config{})
	_, err := h.Load(context.Background(), fixture(t, "invoker"), exthost.KindServer)
	if err == nil || !strings.Contains(err.Error(), "dm_view.invoke") {
		t.Fatalf("Load error = %v, want a refusal naming dm_view.invoke", err)
	}
}

func TestServerModuleRunsNamedActionsWithLogAndClock(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	sink := &logSink{}
	in := loadServer(t, h, "serveractions", exthost.WithLog(sink.write))

	status, out, err := action(t, in, "echo", "hi")
	if err != nil || status != abi.MessageOK || out != "echo:hi" {
		t.Fatalf("echo = %v %q, %v", status, out, err)
	}
	status, out, err = action(t, in, "fail", "")
	if err != nil || status != abi.MessageError || out != "no luck" {
		t.Fatalf("fail = %v %q, %v; an action's error is an answer, not a cut-off", status, out, err)
	}
	status, out, err = action(t, in, "missing", "")
	if err != nil || status != abi.MessageError || !strings.Contains(out, `unknown action "missing"`) {
		t.Fatalf("unknown action = %v %q, %v", status, out, err)
	}
	before := time.Now()
	status, out, err = action(t, in, "now", "")
	nanos, perr := strconv.ParseInt(out, 10, 64)
	if err != nil || status != abi.MessageOK || perr != nil || nanos < before.Add(-time.Second).UnixNano() || nanos > time.Now().Add(time.Second).UnixNano() {
		t.Fatalf("now = %v %q, %v", status, out, err)
	}
	if !strings.Contains(sink.text(), "log: now asked") {
		t.Fatalf("the server's log call did not reach the extension log: %q", sink.text())
	}
}

func TestServerActionPastItsDeadlineIsCutOffAndNextCallsAreDropped(t *testing.T) {
	table := deadlines(2 * time.Second)
	table[exthost.Action] = exthost.Deadline{Hard: 100 * time.Millisecond}
	h, _ := newHost(t, exthost.Config{Deadlines: table})
	in := loadServer(t, h, "serveractions")

	_, _, err := action(t, in, "hang", "")
	if cut := asCutOff(t, err); cut.Reason != exthost.ReasonDeadline || cut.Limit != 100*time.Millisecond || cut.Dropped {
		t.Fatalf("cut-off = %+v, want a 100ms deadline cut-off", cut)
	}
	_, _, err = action(t, in, "echo", "")
	if cut := asCutOff(t, err); !cut.Dropped {
		t.Fatalf("call after the cut-off = %+v, want dropped", cut)
	}
}

func TestDefaultActionDeadlineIsTwentySeconds(t *testing.T) {
	if got := exthost.DefaultDeadlines()[exthost.Action]; got.Hard != 20*time.Second || got.Soft != 0 {
		t.Fatalf("action deadline = %+v, want a 20s hard deadline and no soft one", got)
	}
}

func TestServerActionPanicIsACutOff(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	in := loadServer(t, h, "serveractions")
	_, _, err := action(t, in, "panic", "")
	if cut := asCutOff(t, err); cut.Reason != exthost.ReasonTrap {
		t.Fatalf("cut-off = %+v, want a trap", cut)
	}
}

func TestInvokeFromOnEventIsRecordedInOrderWithItsIDs(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	in := load(t, h, "invoker")

	res, err := in.Call(context.Background(), exthost.OnEvent, abi.EncodeEvent(abi.Event{Kind: abi.EventShown}))
	if err != nil {
		t.Fatal(err)
	}
	want := []exthost.Invoke{
		{ID: 1, Extension: "", Action: "echo", Input: []byte("one")},
		{ID: 2, Extension: "other", Action: "slow", Input: []byte("two")},
	}
	if len(res.Invokes) != 2 || res.Invokes[0].ID != 1 || res.Invokes[1].ID != 2 ||
		res.Invokes[0].Action != want[0].Action || string(res.Invokes[0].Input) != "one" ||
		res.Invokes[1].Extension != "other" || res.Invokes[1].Action != "slow" || string(res.Invokes[1].Input) != "two" {
		t.Fatalf("invokes = %+v, want %+v", res.Invokes, want)
	}
	if string(res.Output) != "\x01\x02" {
		t.Fatalf("the guest was told ids %v, want 1 and 2", res.Output)
	}
	// Ids keep counting across calls, and a call's invokes are its own.
	res, err = in.Call(context.Background(), exthost.OnEvent, abi.EncodeEvent(abi.Event{Kind: abi.EventShown}))
	if err != nil || len(res.Invokes) != 2 || res.Invokes[0].ID != 3 {
		t.Fatalf("second call invokes = %+v, %v", res.Invokes, err)
	}
}

func TestInvokeFromAnyOtherExportTrapsAndCutsOff(t *testing.T) {
	for _, export := range []string{exthost.Render, exthost.OnMessage, exthost.Snapshot} {
		t.Run(export, func(t *testing.T) {
			h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
			in := load(t, h, "invoker")

			_, err := in.Call(context.Background(), export, nil)
			cut := asCutOff(t, err)
			if cut.Reason != exthost.ReasonTrap || cut.Dropped || !errors.Is(cut, exthost.ErrIllegalInvoke) {
				t.Fatalf("cut-off = %+v, want a trap caused by an illegal invoke", cut)
			}
			assertClosed(t, in)
		})
	}
}
