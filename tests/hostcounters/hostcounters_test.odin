package hostcounters_test

import "core:testing"
import "core:time"
import "../../shell/hostcounters"

@(test)
counters_grow_with_the_work_they_count :: proc(t: ^testing.T) {
	before := hostcounters.read()
	hostcounters.frame_requested()
	hostcounters.wire_sent()
	hostcounters.wire_sent()
	hostcounters.wire_received()
	after := hostcounters.read()
	testing.expect_value(t, after.frames_requested - before.frames_requested, 1)
	testing.expect_value(t, after.wire_sent - before.wire_sent, 2)
	testing.expect_value(t, after.wire_received - before.wire_received, 1)
}

@(test)
snapshot_reports_the_process_itself :: proc(t: ^testing.T) {
	first := hostcounters.read()
	testing.expect(t, first.rss > 0, "a running process has a resident size")
	time.sleep(5 * time.Millisecond)
	second := hostcounters.read()
	testing.expect(t, second.wakeups >= first.wakeups, "wakeups only grow")
}

@(test)
a_process_that_does_not_exist_reports_nothing :: proc(t: ^testing.T) {
	wakeups, rss := hostcounters.process(0x7fffffff)
	testing.expect_value(t, wakeups, 0)
	testing.expect_value(t, rss, 0)
}
