package main

import "core:fmt"
import "core:os"
import "core:thread"
import "popover"
import "testdriver"

// TEST_DRIVER compiles the test driver into a dev build, where `--test-driver` runs it in place of the platform layer.
// Without it, nothing calls run_test_driver and none of the test driver is in the binary.
TEST_DRIVER :: #config(DM_TEST_DRIVER, false)

// run_test_driver drives the popover and the retained store from stdin and ends the process when stdin closes.
run_test_driver :: proc(core: ^Core, link: popover.Link) -> ! {
	driver: testdriver.Driver
	testdriver.init(&driver, &core.popover, &core.inbox)
	popover.init(&core.popover, testdriver.window(&driver), link)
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
