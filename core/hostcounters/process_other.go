//go:build !darwin

package hostcounters

// process reports nothing off macOS, the platform the product ships on.
func process() (wakeups, rss uint64) { return 0, 0 }
