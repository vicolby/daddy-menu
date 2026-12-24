package budget

/*
#include <libproc.h>
#include <stdint.h>
#include <sys/resource.h>

// dm_usage reads what the kernel has accounted to process pid: its physical footprint and its wakeups.
static int dm_usage(int pid, uint64_t *footprint, uint64_t *wakeups) {
	struct rusage_info_v4 info;
	if (proc_pid_rusage(pid, RUSAGE_INFO_V4, (rusage_info_t *)&info) != 0) {
		return -1;
	}
	*footprint = info.ri_phys_footprint;
	*wakeups = info.ri_interrupt_wkups + info.ri_pkg_idle_wkups;
	return 0;
}
*/
import "C"

import "fmt"

// Usage is what the kernel has accounted to one process at one moment.
type Usage struct {
	// Footprint is the process's physical footprint in bytes: the charge Activity Monitor's Memory column and
	// footprint(1) report. It is never the resident size, which also counts the clean pages of the shared system
	// libraries every graphical process maps.
	Footprint uint64
	// Wakeups is how many times the operating system has woken the process from idle, interrupts and package idle
	// exits together, since it started. Two readings make a count over the time between them.
	Wakeups uint64
}

// ReadUsage returns the footprint and wakeups of the process with the given pid.
func ReadUsage(pid int) (Usage, error) {
	var footprint, wakeups C.uint64_t
	if C.dm_usage(C.int(pid), &footprint, &wakeups) != 0 {
		return Usage{}, fmt.Errorf("proc_pid_rusage(%d): the kernel will not say", pid)
	}
	return Usage{Footprint: uint64(footprint), Wakeups: uint64(wakeups)}, nil
}
