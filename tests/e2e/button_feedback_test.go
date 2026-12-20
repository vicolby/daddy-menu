package e2e_test

import (
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

// Issue 89: feedback follows the pointer, activation happens only on release inside.
func TestWidgetButtonPressFeedbackAndReleaseOutside(t *testing.T) {
	t.Parallel()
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
	if role == "Button" && strings.Contains(list, " Button_Pressed\n") {
		t.Fatalf("button still active:\n%s", list)
	}
}

func TestWidgetButtonCaptureSurvivesShownResult(t *testing.T) {
	t.Parallel()
	for _, reflow := range []bool{false, true} {
		t.Run(strconv.FormatBool(reflow), func(t *testing.T) {
			answer := "shown"
			if reflow {
				answer = strings.Repeat("shown", 40)
			}
			started, release := make(chan struct{}, 1), make(chan struct{}, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				started <- struct{}{}
				select {
				case <-release:
					fmt.Fprint(w, answer)
				case <-r.Context().Done():
				}
			}))
			defer func() { close(release); srv.Close() }()
			home := shortTemp(t)
			shown := fmt.Sprintf(`step++; if step == 1 { ctx.Invoke("fetch", []byte(%q)) }`, srv.URL)
			installServerProbe(t, home, "probe", probeView(shown, "clicks++", "", ""), httpProbeServer)
			_, _, d := startDriverIn(t, home)
			select {
			case <-started:
			case <-time.After(hangGuard()):
				t.Fatal("shown action never reached HTTP")
			}
			d.do("open-popover")
			raw, err := hex.DecodeString(d.query("tree-bytes probe")[0])
			if err != nil {
				t.Fatal(err)
			}
			tree, err := abi.Decode(raw)
			if err != nil {
				t.Fatal(err)
			}
			target := ""
			for _, node := range tree.Nodes {
				for _, prop := range node.Props {
					if node.Kind == abi.KindButton && prop.ID == abi.PropText && prop.Str == "Run" {
						target = "probe " + strconv.FormatUint(node.Key, 10)
					}
				}
			}
			if target == "" {
				t.Fatal("Run button missing")
			}
			if got := d.do("pointer-down " + target); got != "ok" {
				t.Fatal(got)
			}
			assertPaintedButtonFill(t, d, "Button_Pressed")
			release <- struct{}{}
			waitProbe(t, d, "1:ok::"+answer)
			if reflow {
				assertPaintedButtonFill(t, d, "Button")
			} else {
				assertButtonFill(t, d, "Button_Pressed")
			}
			if got := d.do("pointer-up " + target); got != "ok" {
				t.Fatal(got)
			}
			waitProbe(t, d, "probe clicks=1 msgs=1:ok::"+answer)
			assertButtonFill(t, d, "Button")
		})
	}
}
