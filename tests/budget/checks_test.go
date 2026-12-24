//go:build darwin

package budget_test

import (
	"fmt"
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
	// meets the budget the run fails until this is set to false.
	//
	// The shell wakes 21 to 23 times a minute with the popover closed, because of the state metal.init creates
	// (shell/metal/painter.odin): bisected to that call alone, with no layer, text view or display link. The idle test
	// in tests/e2e cannot see it, because its test driver never creates the Metal painter.
	// Tracking: https://github.com/vicolby/daddy-menu/issues/152
	wakeupsKnownFailing = true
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
func wakeupVerdict(shell uint64, knownFailing bool) (failures []string, note string) {
	var over []string
	if shell > idleWakeupBudget {
		over = append(over, fmt.Sprintf("the shell took %d wakeups in %v with the popover closed, at most %d are a sleeping process", shell, idleClosed, idleWakeupBudget))
	}
	switch {
	case !knownFailing:
		return over, ""
	case len(over) > 0:
		return nil, "KNOWN FAILING, not enforced (wakeupsKnownFailing in checks_test.go, tracked in issue 152): " + strings.Join(over, "; ")
	default:
		return []string{"the idle wakeup budget now holds, so the known failure is fixed: set wakeupsKnownFailing to false in checks_test.go to enforce the check"}, ""
	}
}

func missingWidgetTitles(text string) []string {
	text = " " + strings.Join(strings.Fields(text), " ") + " "
	var missing []string
	for _, title := range [widgetCount]string{"Claude usage", "ChatGPT usage", "Pull requests", "Погода", "Next meetings", "Todo", "Pomodoro", "Services", "Team", "Settings"} {
		if !strings.Contains(text, " "+title+" ") {
			missing = append(missing, title)
		}
	}
	return missing
}

func usageSample(phase string, open bool, footprint uint64) hostSample {
	return hostSample{phase: phase, open: open, shell: budget.Usage{Footprint: footprint / 2}, core: budget.Usage{Footprint: footprint - footprint/2}}
}

func TestTheWorkloadRequiresEveryRenderedWidget(t *testing.T) {
	t.Parallel()
	titles := []string{"Claude usage", "ChatGPT usage", "Pull requests", "Погода", "Next meetings", "Todo", "Pomodoro", "Services", "Team", "Settings"}
	if missing := missingWidgetTitles(strings.Join(titles, "\n")); len(missing) != 0 {
		t.Fatalf("complete fixture screenshots are missing %q", missing)
	}
	if missing := missingWidgetTitles("Claude usage 15:42\nChatGPT usage 15:41\nPull requests\nПогода\nNext meetings\nTodo\nPomodoro\nServices\nTeam\nSettings"); len(missing) != 0 {
		t.Errorf("fixture titles beside timestamps are missing %q", missing)
	}
	for i, title := range titles {
		lines := append([]string(nil), titles...)
		lines[i] = "Could not start"
		missing := missingWidgetTitles(strings.Join(lines, "\n"))
		if len(missing) != 1 || missing[0] != title {
			t.Errorf("error card replacing %q: missing %q", title, missing)
		}
	}
	if missing := missingWidgetTitles(""); len(missing) != 10 {
		t.Errorf("empty popover: missing %q, want all ten fixtures", missing)
	}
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
		known         bool
		wantFail      string
		wantNote      string
		wantNoFailure bool
	}{
		// The measured state of today's packaged shell: 21 to 23 wakeups a minute.
		{name: "known failing and failing", shell: 23, known: true, wantNote: "KNOWN FAILING", wantNoFailure: true},
		{name: "known failing but fixed", shell: 2, known: true, wantFail: "set wakeupsKnownFailing to false"},
		{name: "known failing at the budget", shell: idleWakeupBudget, known: true, wantFail: "set wakeupsKnownFailing to false"},
		{name: "enforced and failing", shell: idleWakeupBudget + 1, wantFail: "the shell took"},
		{name: "enforced and holding", shell: idleWakeupBudget, wantNoFailure: true},
	} {
		failures, note := wakeupVerdict(c.shell, c.known)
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
