// Package e2e is the non-test anchor for the tests that run the real binaries.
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
// the variable set and checks that the widget list is followed by both trees.
//
// # Composer turns
//
// The composer tests run a turn through the real shell, core, and change session without a model. The dev bundle's
// core, built with the devtrigger tag, runs turns with the scripted fake agent that DM_FAKE_AGENT names, the helper in
// tests/turn/testdata/fakeagent, whose script is the submitted text (script lines are separated by " ; "). They type
// into the composer through the test driver, whose `type`, `compose`, `key`, `submit` and `composer` commands drive the
// same editing model the platform's text input does, and read the running state, status text, and outcome back from the
// composer and from the draw list. TestReleaseCoreIgnoresTheFakeAgent checks that a core built without the tag never
// starts the helper.
//
// # Idle
//
// TestTheAppIsIdleAfterLaunchAfterATurnAndAfterThePopoverCloses launches the dev app with the starter widget and a
// fixture widget that fetches from its server module, opens and closes the popover, runs one turn with the fake agent and
// keeps it (the driver's `keep` command), and after launch, after the popover closes, and after the kept turn asserts that
// over a fixed window nothing paints, no frame is requested, no Wasm call runs, no wire message is sent, and neither
// process takes more than a sleeping process's wakeups. Both processes' counters come from the driver's `counters`
// query. The dev core's snapshot is on that query as core_wire_messages, core_wasm_calls, core_wakeups, and
// core_rss_bytes. The driver reads it from the socket DM_CORE_COUNTERS names, which is not the wire, so the read is
// not a wire message. A release core serves none.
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
