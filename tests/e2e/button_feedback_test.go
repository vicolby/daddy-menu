package e2e_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Issue 89: feedback follows the pointer, activation happens only on release inside.
func TestWidgetButtonPressFeedbackAndReleaseOutside(t *testing.T) {
	home := shortTemp(t)
	installFixture(t, home, "counter")
	_, _, d := startDriverIn(t, home)
	waitCounter(t, d, "count=0 shown=1 last=")
	d.do("open-popover")
	waitCounter(t, d, "count=0 shown=2 last=")
	target := "counter " + strconv.FormatUint(buttonKey(t, d, "Add"), 10)
	before := counterOf(t, d, "wire_sent")
	for _, cancel := range []string{"pointer-leave", "pointer-up-outside"} {
		if got := d.do("pointer-down " + target); got != "ok" {
			t.Fatalf("down: %s", got)
		}
		assertPaintedButtonFill(t, d, "Button_Pressed")
		if got := counterText(t, d); got != "count=0 shown=2 last=" {
			t.Fatalf("activated on down: %s", got)
		}
		frames := counterOf(t, d, "painted_frames")
		if got := d.do(cancel); got != "ok" {
			t.Fatal(got)
		}
		if got := counterOf(t, d, "painted_frames"); got <= frames {
			t.Fatal("clearing press did not paint")
		}
		assertButtonFill(t, d, "Button")
		if cancel == "pointer-leave" {
			d.do("pointer-up-outside")
		}
		if got := counterText(t, d); got != "count=0 shown=2 last=" {
			t.Fatalf("activated outside: %s", got)
		}
	}
	if got := counterOf(t, d, "wire_sent"); got != before {
		t.Fatalf("cancelled presses sent %d messages", got-before)
	}
	// A release on a different button and a close during capture also cancel.
	d.do("pointer-down counter " + strconv.FormatUint(buttonKey(t, d, "Hang"), 10))
	d.do("pointer-up " + target)
	d.do("pointer-down " + target)
	d.do("close-popover")
	d.do("open-popover")
	waitCounter(t, d, "count=0 shown=3 last=")
	d.do("pointer-up " + target)
	assertButtonFill(t, d, "Button")
	d.do("pointer-down " + target)
	if got := d.do("pointer-up " + target); got != "ok" {
		t.Fatal(got)
	}
	waitCounter(t, d, "count=1 shown=3 last=x")
	assertButtonFill(t, d, "Button")
}

func assertButtonFill(t *testing.T, d *driver, role string) {
	t.Helper()
	d.do("redraw")
	assertPaintedButtonFill(t, d, role)
}

func assertPaintedButtonFill(t *testing.T, d *driver, role string) {
	t.Helper()
	list := strings.Join(d.query("draw-list"), "\n") + "\n"
	if !strings.Contains(list, " "+role+"\n") {
		t.Fatalf("missing %s in draw list:\n%s", role, list)
	}
	if role == "Button" && (strings.Contains(list, " Button_Pressed\n") || strings.Contains(list, " Button_Busy\n")) {
		t.Fatalf("button still active:\n%s", list)
	}
}

func TestWidgetButtonBusyUntilAllActionResults(t *testing.T) {
	started, release := make(chan struct{}, 4), make(chan struct{}, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		select {
		case <-release:
			fmt.Fprint(w, "slow")
		case <-r.Context().Done():
		}
	}))
	defer func() { close(release); srv.Close() }()
	home := shortTemp(t)
	press := fmt.Sprintf(`ctx.Invoke("fetch", []byte(%q)); ctx.Invoke("fetch", []byte(%q))`, srv.URL, srv.URL)
	installServerProbe(t, home, "probe", probeView("", press, "", ""), httpProbeServer)
	_, _, d := startDriverIn(t, home)
	waitProbe(t, d, "msgs=")
	d.do("open-popover")
	pressProbe(t, d, "Run")
	await := func() {
		t.Helper()
		select {
		case <-started:
		case <-time.After(hangGuard):
			t.Fatal("action never reached HTTP")
		}
	}
	await()
	assertButtonFill(t, d, "Button_Busy")
	before := counterOf(t, d, "wire_sent")
	pressProbe(t, d, "Run")
	if got := counterOf(t, d, "wire_sent"); got != before {
		t.Fatal("busy button sent another input")
	}
	release <- struct{}{}
	await()
	waitProbe(t, d, "1:ok::slow")
	assertButtonFill(t, d, "Button_Busy")
	release <- struct{}{}
	waitProbe(t, d, "2:ok::slow")
	waitNormalButtons(t, d)
	// The button is enabled again after the final result.
	pressProbe(t, d, "Run")
	await()
	assertButtonFill(t, d, "Button_Busy")
	release <- struct{}{}
	await()
	release <- struct{}{}
	waitProbe(t, d, "4:ok::slow")
	waitNormalButtons(t, d)
}

func waitNormalButtons(t *testing.T, d *driver) {
	t.Helper()
	deadline := time.Now().Add(hangGuard)
	for time.Now().Before(deadline) {
		d.do("redraw")
		list := strings.Join(d.query("draw-list"), "\n") + "\n"
		if !strings.Contains(list, " Button_Busy\n") {
			assertButtonFill(t, d, "Button")
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("button stayed busy after the result")
}

func TestWidgetButtonBusyClearsOnActionFailureAndTimeout(t *testing.T) {
	for _, action := range []string{"fail", "hang"} {
		t.Run(action, func(t *testing.T) {
			home := shortTemp(t)
			installServerProbe(t, home, "probe", probeView("", fmt.Sprintf(`ctx.Invoke(%q, nil)`, action), "", ""), serverProbeServer)
			_, l, d := startDriverIn(t, home)
			waitProbe(t, d, "msgs=")
			d.do("open-popover")
			pressProbe(t, d, "Run")
			if action == "hang" {
				l.waitFor("hang started")
				assertButtonFill(t, d, "Button_Busy")
			}
			waitProbe(t, d, "1:err:")
			waitNormalButtons(t, d)
		})
	}
}
