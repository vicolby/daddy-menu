// Package e2e is the non-test anchor for the tests that run the real binaries.
//
// # Module cache seeding
//
// A fresh HOME leaves the core's module cache empty for any active widgets.
// The launch helpers instead build each distinct module once per run with the core's builder and hard-link the results into
// the HOME's .daddy-menu/cache/modules, copying a module when a link cannot be made (modulecache_test.go). They also share
// the compiler cache across HOMEs. A HOME outside the process temp directory is left unchanged. The builder names each
// module by the hash of its inputs, so a seeded module is used
// exactly when the core would have built the same one. A test about a real first build (build failure, a held or counted
// first build, vendored dependencies, seeding itself) calls coldModuleCache(home) before it launches, and the core builds
// from scratch.
//
// # Parallel tests
//
// Every test runs with t.Parallel, each against its own HOME and app processes, because most of a test is waiting on
// the app. A test therefore never changes the test process's environment or working directory: what one launch needs,
// such as holdFirstWatchedServerBuild's TinyGo wrapper, goes to that launch as env. Shared setup (the bundle, the
// prebuilt modules, the guards) is built once and guarded for concurrent use.
//
// # Scheduling on loaded runners
//
// Functional tests use devtrigger builds with DM_TEST_WASM_DEADLINE to give
// Wasm calls scheduling headroom. A positive Go duration replaces non-action
// hard deadlines and disables their soft deadlines; named server actions keep
// ARCHITECTURE.md's limits. An unset, invalid, or nonpositive value keeps defaults.
// The allowance and hang guards scale with the bundle and module builds measured
// during setup. Release builds ignore the setting, as deadlines_test.go checks;
// tests/exthost checks the host's default deadline policy.
// Startup teardown closes the wire and waits for the core to cancel its builds.
// The held launch build signals its barrier through a FIFO, rather than a sleep.
//
// # Live runs
//
// Most tests here run the dev app bundle (`make bundle`) without a display. The native UI live runs need a real, unlocked
// desktop, Accessibility and event-posting access for the terminal that runs them, and `DM_NATIVE_UI_TEST=1`:
//
//	DM_NATIVE_UI_TEST=1 go test ./e2e -run TestNativeTrayClickClosesPopover
//	DM_NATIVE_UI_TEST=1 DM_LIVE_EVIDENCE=$PWD/evidence go test ./e2e -run TestLiveHostStates -v
//	DM_NATIVE_UI_TEST=1 DM_LIVE_EVIDENCE=$PWD/evidence go test ./e2e -run TestLiveClickPressesAKitButton -v
//
// Run them from the tests module with the pinned toolchain first on PATH.
// Screenshot runs also require Screen Recording permission for the terminal or app running them, enabled in
// System Settings > Privacy & Security > Screen Recording.
// TestARealAgentBuildsAServerBackedWidgetAndUndoRemovesIt is the live agent run and does not need a display.
// Its command is in docs/development.md under Embedded agent setup.
//
// # Loading and stopped-responding host states
//
// The core never shows either state on its own in a healthy workspace, so the dev bundle's core is built with the
// devtrigger tag (`DEV_TAGS` in the Makefile), which a release build does not set. A core built with it and started
// with DM_DEV_TRIGGER=1 in its environment:
//
//   - withholds every widget tree after announcing the widget list, so the popover shows each widget as loading;
//   - releases the withheld trees on SIGUSR1, which clears loading. A widget reported stopped or removed while its
//     tree is still held is left out of that release, so the first tree does not replace that state;
//   - syncs every widget on SIGUSR2. If any widget was already stopped before that sync, it then delivers shown,
//     as a popover open would. The hostdemo fixture (testdata/hostdemo) renders once and then spins, so its
//     second render runs past the hard deadline, the core cuts the instance off and sends widget_stopped, and the
//     popover shows it as stopped responding. The next SIGUSR2 recovers it through shown and its tree returns.
//
// TestLiveHostStates shows the loading, released, and stopped popover of that scenario in light and dark, with a real
// tray click and window screenshots, and leaves the screenshots and the shell and core logs in DM_LIVE_EVIDENCE. It
// stops at the stopped popover. To repeat the trigger by hand, copy testdata/hostdemo into a fresh HOME's
// ~/.daddy-menu/extensions as a view-only extension (see installHostDemo), start the dev bundle's shell with HOME and
// DM_DEV_TRIGGER=1 set, click the tray button, and send the signals to the pid in the core's "listening" log line.
// The signal names and their effect are logged by the core as "dev trigger".
//
// TestDevTriggerHoldsTreesAndCutsOffAWidgetOnSignals runs the signal sequence on the wire without a display, including
// the next SIGUSR2 that brings the fixture's tree back.
// TestDevTriggerDropsHeldTreeBeforeRelease checks that a stopped or removed widget's held tree is not released, and
// that a later recovery tree is released. TestReleaseCoreIgnoresTheDevTrigger starts an untagged core with
// the variable set and checks that the widget list is followed by the fixture's tree.
//
// # Composer turns
//
// The composer tests run a turn through the real shell, core, and change session without a model. The dev bundle's
// core, built with the devtrigger tag, runs turns with the scripted fake agent that DM_FAKE_AGENT names, the helper in
// tests/turn/testdata/fakeagent, whose script is the submitted text (script lines are separated by " ; "). They type
// into the composer through the test driver, whose `type`, `compose`, `key`, `submit` and `composer` commands drive the
// same editing model the platform's text input does, and read the running state, status text, and outcome back from the
// composer and from the draw list. Multiline tests use quoted `paste`, AppKit `selector`, and `scroll-composer` commands;
// the fake agent's `prompt` verb records the exact request received. `press stop` clicks the painted Stop control and
// verifies the agent exits while partial widget changes remain available to Keep or Undo.
// TestNativeComposerReturnKeys sends native Return and keypad Enter events through the AppKit text view, checking
// Shift inserts a line break, Enter submits unchanged text, and marked compositions keep receiving their key events.
// TestReleaseCoreIgnoresTheFakeAgent checks that a core built without the tag never
// starts the helper.
//
// # Keep and Undo
//
// The Keep/Undo tests (keep_undo_test.go) ask for a widget through the composer: the fake agent's `copy` verb copies a
// staged extension (a go.mod and a view module) into the workspace, the watcher builds it, and the widget appears in the
// shell's retained trees. They read the bar through the driver's `changebar` command, press its buttons with `press keep`
// and `press undo`, and check the disk and a full repaint (`redraw`) for what the bar and the popover draw. They cover
// Undo (files and widget go), Keep (both stay), the widget's title in the bar and its not-kept-yet mark before and after
// the decision, that no status is left behind in the composer, a turn that changed nothing, a failed turn with a partial change that Undo
// takes back, and the two git guards. The guards need the tracked-source change session, which a core built with the
// devtrigger tag runs when DM_DEV_CHANGE_SESSION is "git", over a workspace that is a clean git work tree: a dirty tree
// refuses the turn before the agent runs, and Undo is refused once HEAD has moved and goes through when HEAD is back.
// TestReleaseCoreHasNoTrackedSourceSwitch checks that a core built without the tag stays on the snapshot session when
// DM_DEV_CHANGE_SESSION is set: it logs no tracked-source session, and a dirty git work tree does not refuse the turn.
//
// # Idle
//
// TestTheAppIsIdleAfterLaunchAfterATurnAndAfterThePopoverCloses launches the dev app with a
// fixture widget that fetches from its server module, opens and closes the popover, runs one turn with the fake agent and
// keeps it (the driver's `keep` command), and holds the idle rows under Budgets in ARCHITECTURE.md: after launch, after
// the popover closes, and after the kept turn.
//
// TestTheIdleCheckCatchesAPollingTimerInEitherProcess starts the same app with a polling timer injected into the dev
// shell (DM_SHELL_TEST_POLL_MS) and then into the dev core (DM_CORE_TEST_POLL_MS), and requires the idle check to report
// the wakeups. To see the idle test fail, run it with either variable set to a period in milliseconds:
//
//	DM_CORE_TEST_POLL_MS=10 go test ./e2e -run TestTheAppIsIdle -v
//
// TestReleaseCoreIgnoresTheCountersAndPollHooks checks that a core built without the devtrigger tag serves no counters.
//
// # Core restarts
//
// TestKillingTheCoreKeepsEveryTreeUnderACoreRestartingState, TestTheRestartedCoresLaunchRenderReplacesTreesInPlaceAndClearsTheState
// and TestACoreThatKeepsDyingEndsDownWithHowToRecover drive the dev bundle's test driver, whose DM_TEST_BACKOFF_MS
// shortens the supervisor's backoff. They kill the core and assert the retained trees and the "Core restarting"
// banner, the replacement of those trees by the new core's launch render with the banner gone, and, after enough
// crashes, the "Core is down" banner with the recovery text on a shell that is still running.
//
// TestLiveCoreRestart shows the same three on the real display in light and dark, by killing the core under an
// open popover and capturing it connected, restarting, restarted, and down. Run with DM_NATIVE_UI_TEST=1.
package e2e
