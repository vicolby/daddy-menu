package main

import "core:fmt"
import "core:os"
import "core:strconv"
import "core:strings"
import "core:thread"
import "core:time"
import "popover"
import "supervisor"
import "testdriver"

// TEST_DRIVER compiles the test driver into a dev build, where `--test-driver` runs it in place of the platform layer.
// Without it, nothing calls run_test_driver and none of the test driver is in the binary.
TEST_DRIVER :: #config(DM_TEST_DRIVER, false)

// run_test_driver drives the popover and the retained store from stdin and ends the process when stdin closes.
run_test_driver :: proc(core: ^Core, link: popover.Link) -> ! {
	driver: testdriver.Driver
	testdriver.init(&driver, &core.popover, &core.inbox)
	popover.init(&core.popover, testdriver.window(&driver), link)
	start_test_poll()
	thread.create_and_start_with_poly_data(core, supervise)
	err := testdriver.run(&driver)
	testdriver.destroy(&driver)
	_ = os.remove(core.socket)
	_ = os.remove(core.dir)
	if err != nil {
		fmt.eprintfln("shell: test driver input: %v", err)
		os.exit(1)
	}
	os.exit(0)
}

// set_test_backoff reads DM_TEST_BACKOFF_MS, "<first delay>,<cap>" in milliseconds, so a test reaches the backoff cap
// in the time it takes to run. It is only in a dev build.
set_test_backoff :: proc(s: ^supervisor.Supervisor) {
	spec := os.get_env("DM_TEST_BACKOFF_MS", context.temp_allocator)
	first, separator, cap := strings.partition(spec, ",")
	initial_ms, initial_ok := strconv.parse_int(first)
	cap_ms, cap_ok := strconv.parse_int(cap)
	if separator != "" && initial_ok && cap_ok && initial_ms > 0 && cap_ms >= initial_ms {
		supervisor.set_backoff(s, time.Duration(initial_ms) * time.Millisecond, time.Duration(cap_ms) * time.Millisecond)
	}
}

// start_test_poll reads DM_SHELL_TEST_POLL_MS, a period in milliseconds, and runs a polling timer of that period. It
// exists only so the idle end-to-end test can be shown to catch one, and is only in a dev build.
start_test_poll :: proc() {
	period_ms, ok := strconv.parse_int(os.get_env("DM_SHELL_TEST_POLL_MS", context.temp_allocator))
	if !ok || period_ms <= 0 {
		return
	}
	thread.create_and_start_with_data(rawptr(uintptr(period_ms)), proc(data: rawptr) {
		for {
			time.sleep(time.Duration(uintptr(data)) * time.Millisecond)
		}
	})
}
