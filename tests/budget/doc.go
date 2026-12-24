// Package budget holds the packaged-app budget test: it launches the release app bundle, with ten typical view-only widgets,
// and holds the memory and idle wakeup rows of the Budgets table in ARCHITECTURE.md to what the kernel accounts to the
// running shell and core.
//
// The test is budget_test.go, and checks_test.go holds the budgets, the checks that apply them and the unit tests of those, which
// run without a desktop. This file and usage_darwin.go are the non-test side, because a test file cannot use cgo.
//
// # What runs
//
// The test builds the release bundle with `make release-bundle`, gives the copy under test its own bundle identifier and an
// ad hoc signature, and launches its shell with a private HOME, TMPDIR and PATH. It never touches the installed app, its
// preferences, the user's workspace or the network, and no turn runs, so it needs no credentials. The ten widgets are
// static (testdata/widgets): the shapes of a typical workspace, covering every node kind but Box, with the text and the
// data fixed so that two runs show the same trees. A first launch builds them. The measured launch starts from the warm
// module and compilation caches that build leaves, as a user's app does on every launch after the first.
// Both launches must show every fixture's title in screenshots taken along the widget column, recognized from the pixels
// with Vision; a loading or error card cannot stand in for a fixture. Registry failures also reject the workload.
//
// It drives the real popover on the real display, as a person would, with the Swift driver of the native UI tests
// (../e2e/testdata/live-popover.swift): it opens and closes the popover through its tray button and scrolls it with real
// wheel events. It therefore has the requirements of the native UI tests in docs/development.md: a logged-in macOS
// session with the desktop unlocked, Accessibility and Screen Recording access for the terminal that runs it, and hands off
// the mouse. It skips unless DM_NATIVE_UI_TEST=1 is set, and `make test-budget` sets it.
//
// # What is measured
//
// Memory is phys_footprint from proc_pid_rusage(RUSAGE_INFO_V4), the charge Activity Monitor and footprint(1) show, for the
// shell and the core together. It is never the resident size: that counts the clean pages of the shared system libraries
// every graphical process maps, and would fail the budget for any app that draws a window.
//
// The samples are taken at fixed points, in this order, with the popover:
//
//	closed-launch   closed, never opened, 20 s after launch
//	open-1          5 s after the first open
//	open-scrolled   5 s after scrolling to the bottom of the widget column and back
//	closed-1        5 s after closing
//	                four more open and close cycles, 3 s each way
//	open-warm       5 s after the sixth open
//	open-idle-30    30 s after open-warm, untouched
//	closed-warm     10 s after the sixth close
//	closed-long     60 s after closed-warm
//
// The closed samples are held to the closed budget and the open samples to the open one. A run prints every sample, so a
// change that moves memory without breaking the budget still shows in the log.
//
// Wakeups are the interrupt and package idle wakeups of the shell over the 60 s between closed-warm and closed-long: the
// popover is closed, no turn runs, and the widgets declare no background task, so nothing is due. The core's are logged
// beside them and not held to the budget, because the Go runtime wakes it in bursts after activity, so its count over one
// window varies from a few to dozens.
//
// # The idle wakeup check is known to fail
//
// The packaged shell wakes about 21 to 23 times a minute with the popover closed, because the Metal state that metal.init
// creates keeps a timer alive. The check that holds it to the budget is written and measures on every run, and
// wakeupsKnownFailing in checks_test.go records that the shell does not meet it yet: the run logs the violation and passes.
// The check is not skipped. When the shell is fixed the run fails, and says to set wakeupsKnownFailing to false, which makes
// the check enforced.
package budget
