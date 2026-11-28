package hostcounters

/*
#include <libproc.h>
#include <stdint.h>
#include <unistd.h>

// dm_process_usage reads this process's wakeups and resident size from the kernel's accounting.
static int dm_process_usage(uint64_t *wakeups, uint64_t *rss) {
	struct rusage_info_v4 info;
	if (proc_pid_rusage(getpid(), RUSAGE_INFO_V4, (rusage_info_t *)&info) != 0) {
		return -1;
	}
	*wakeups = info.ri_interrupt_wkups;
	*rss = info.ri_resident_size;
	return 0;
}
*/
import "C"

// process returns the wakeups and resident size the kernel has accounted to this process, or zeros if it will not say.
func process() (wakeups, rss uint64) {
	var w, r C.uint64_t
	if C.dm_process_usage(&w, &r) != 0 {
		return 0, 0
	}
	return uint64(w), uint64(r)
}
