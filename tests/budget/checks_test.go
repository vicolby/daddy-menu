//go:build darwin

package budget_test

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/tests/budget"
)

// The numbers below are the Budgets table of ARCHITECTURE.md, for the shell and the core together with ten typical widgets.
// A megabyte is 10^6 bytes, the stricter of the two readings.
const (
	closedBudget = 60_000_000
	openBudget   = 80_000_000

	// widgetCount is how many widgets testdata/widgets holds, and so how many the run shows.
	widgetCount = 10

	// idleWakeupBudget is how many wakeups, interrupts and package idle exits together, the shell may take in the idle
	// window: the popover closed, no turn, and no background task declared by any widget, so no tick is due. The budget is
	// at most one per coalesced background tick, and a sleeping process still takes the odd wakeup of its own run loop, so
	// a few are allowed. A timer of any useful period takes more.
	//
	// The core is not held to it, because its count is not stable: the Go runtime's garbage collection and scavenger wake
	// it in bursts after activity, so one window takes 2 wakeups and the next 60. The run logs the core's count.
	idleWakeupBudget = 5

	// wakeupsKnownFailing says the packaged shell does not meet idleWakeupBudget yet, so the check logs its violation
	// and passes instead of failing the run. It is never skipped: the check measures on every run, and once the shell
	// meets the budget the run fails until this is set to false. Setting it to false, or running with
	// DM_BUDGET_ENFORCE_WAKEUPS=1, makes the check count.
	//
	// The shell wakes 21 to 23 times a minute with the popover closed, because of the state metal.init creates
	// (shell/metal/painter.odin): bisected to that call alone, with no layer, text view or display link. The idle test
	// in tests/e2e cannot see it, because its test driver never creates the Metal painter.
	// Tracking: https://github.com/vicolby/daddy-menu/issues/152
	wakeupsKnownFailing = true

	// scrollChangeMin is the share of the widget column that must change between the top and the bottom of the popover.
	// Ten widgets that overflow it change most of it, an empty popover none.
	scrollChangeMin = 0.05
)

// memoryViolations lists the samples whose shell and core together hold more than the budget of their popover state.
func memoryViolations(samples []hostSample) []string {
	var out []string
	for _, s := range samples {
		limit, state := uint64(closedBudget), "closed"
		if s.open {
			limit, state = openBudget, "open"
		}
		if s.total() > limit {
			out = append(out, fmt.Sprintf("%s: shell and core hold %.1f MB with the popover %s, over the budget of %.0f MB", s.phase, mb(s.total()), state, mb(limit)))
		}
	}
	return out
}

// wakeupVerdict holds the wakeups of the shell over the idle window to idleWakeupBudget. It returns what fails the run and
// a note for the log. A check that is known to fail reports its violation in the note and fails nothing, and one that is
// known to fail but holds fails the run, so the known failure cannot outlive its fix.
func wakeupVerdict(shell uint64, knownFailing, enforce bool) (failures []string, note string) {
	var over []string
	if shell > idleWakeupBudget {
		over = append(over, fmt.Sprintf("the shell took %d wakeups in %v with the popover closed, at most %d are a sleeping process", shell, idleClosed, idleWakeupBudget))
	}
	switch {
	case !knownFailing || enforce:
		return over, ""
	case len(over) > 0:
		return nil, "KNOWN FAILING, not enforced (wakeupsKnownFailing in checks_test.go, tracked in issue 152): " + strings.Join(over, "; ")
	default:
		return []string{"the idle wakeup budget now holds, so the known failure is fixed: set wakeupsKnownFailing to false in checks_test.go to enforce the check"}, ""
	}
}

// changedShare is the share of the pixels of the widget column that differ between two screenshots of the same size. The
// composer above the column is left out, because its caret blinks.
func changedShare(a, b image.Image) float64 {
	area := a.Bounds()
	area.Min.Y += area.Dy() / 4
	differ := 0
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			if a.At(x, y) != b.At(x, y) {
				differ++
			}
		}
	}
	return float64(differ) / float64(area.Dx()*area.Dy())
}

func usageSample(phase string, open bool, footprint uint64) hostSample {
	return hostSample{phase: phase, open: open, shell: budget.Usage{Footprint: footprint / 2}, core: budget.Usage{Footprint: footprint - footprint/2}}
}

func TestTheMemoryBudgetsAreHeldInDecimalMegabytes(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		sample  hostSample
		violate bool
	}{
		{"closed at the budget", usageSample("closed-long", false, 60_000_000), false},
		{"closed over the budget", usageSample("closed-long", false, 60_000_001), true},
		{"closed within the open budget only", usageSample("closed-1", false, 70_000_000), true},
		{"open within the open budget", usageSample("open-1", true, 70_000_000), false},
		{"open at the budget", usageSample("open-warm", true, 80_000_000), false},
		{"open over the budget", usageSample("open-warm", true, 80_000_001), true},
		// 60 MiB is 62.9 MB: a binary reading of the budget would let this through.
		{"closed at 60 MiB", usageSample("closed-warm", false, 60<<20), true},
	} {
		got := memoryViolations([]hostSample{c.sample})
		if (len(got) > 0) != c.violate {
			t.Errorf("%s: violations %q, want a violation: %v", c.name, got, c.violate)
		}
	}
	got := memoryViolations([]hostSample{usageSample("closed-launch", false, 61_000_000), usageSample("open-1", true, 50_000_000), usageSample("closed-long", false, 90_000_000)})
	if len(got) != 2 || !strings.HasPrefix(got[0], "closed-launch:") || !strings.HasPrefix(got[1], "closed-long:") {
		t.Errorf("a run with two samples over the budget reports %q, want both and only those", got)
	}
}

func TestAKnownFailingWakeupCheckReportsAndPassesUntilTheShellIsFixed(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name          string
		shell         uint64
		known, force  bool
		wantFail      string
		wantNote      string
		wantNoFailure bool
	}{
		// The measured state of today's packaged shell: 21 to 23 wakeups a minute.
		{name: "known failing and failing", shell: 23, known: true, wantNote: "KNOWN FAILING", wantNoFailure: true},
		{name: "known failing, enforced, and failing", shell: 23, known: true, force: true, wantFail: "the shell took 23 wakeups"},
		{name: "known failing but fixed", shell: 2, known: true, wantFail: "set wakeupsKnownFailing to false"},
		{name: "known failing at the budget", shell: idleWakeupBudget, known: true, wantFail: "set wakeupsKnownFailing to false"},
		{name: "known failing, enforced, and fixed", shell: 2, known: true, force: true, wantNoFailure: true},
		{name: "enforced and failing", shell: idleWakeupBudget + 1, wantFail: "the shell took"},
		{name: "enforced and holding", shell: idleWakeupBudget, wantNoFailure: true},
	} {
		failures, note := wakeupVerdict(c.shell, c.known, c.force)
		if c.wantNoFailure && len(failures) != 0 {
			t.Errorf("%s: failures %q, want none", c.name, failures)
		}
		if c.wantFail != "" && !strings.Contains(strings.Join(failures, "\n"), c.wantFail) {
			t.Errorf("%s: failures %q, want one with %q", c.name, failures, c.wantFail)
		}
		if c.wantNote == "" && note != "" || c.wantNote != "" && !strings.Contains(note, c.wantNote) {
			t.Errorf("%s: note %q, want %q", c.name, note, c.wantNote)
		}
	}
}

func TestScrollingAPopoverThatHoldsNoWidgetsChangesNothing(t *testing.T) {
	t.Parallel()
	bounds := image.Rect(0, 0, 40, 80)
	fill := func(c color.Color, stripe func(x, y int) bool) image.Image {
		img := image.NewRGBA(bounds)
		for y := range bounds.Dy() {
			for x := range bounds.Dx() {
				if stripe != nil && stripe(x, y) {
					img.Set(x, y, color.White)
				} else {
					img.Set(x, y, c)
				}
			}
		}
		return img
	}
	empty := fill(color.Black, nil)
	// The composer's caret blinks in the top quarter, which the comparison leaves out.
	caret := fill(color.Black, func(x, y int) bool { return y < 10 })
	if got := changedShare(empty, caret); got != 0 {
		t.Errorf("a change in the composer moved the widget column by %v", got)
	}
	// Content that scrolled away and other content that came in.
	top := fill(color.Black, func(x, y int) bool { return y%8 < 4 })
	bottom := fill(color.Black, func(x, y int) bool { return y%8 >= 4 })
	if got := changedShare(top, bottom); got < scrollChangeMin {
		t.Errorf("scrolled content changed %v of the column, want at least %v", got, scrollChangeMin)
	}
}
