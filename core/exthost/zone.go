package exthost

import (
	"context"
	"io"
	"os"
	"strings"
	"time"

	"github.com/tetratelabs/wazero/api"
)

// maxZone bounds the TZif data a module is given. A real zone file is a few KiB.
const maxZone = 64 << 10

// zoneDirs are where a zone name in TZ is looked up, as Go's time package looks for time.Local on Unix.
var zoneDirs = []string{"/usr/share/zoneinfo/", "/usr/share/lib/zoneinfo/", "/usr/lib/locale/TZ/", "/etc/zoneinfo/"}

// localZone is the host's local time zone as TZif data, read the way Go's time package sets time.Local on Unix: with
// TZ unset it is /etc/localtime, with TZ empty or UTC it is UTC, and otherwise TZ names a zone file, as a path when it
// starts with a slash. It is nil for UTC and for a zone that cannot be read or is not TZif data, which leaves a
// module in UTC.
func localZone() []byte {
	tz, set := os.LookupEnv("TZ")
	tz = strings.TrimPrefix(tz, ":")
	switch {
	case !set:
		return readZone("/etc/localtime")
	case tz == "" || tz == "UTC":
		return nil
	case strings.HasPrefix(tz, "/"):
		return readZone(tz)
	case strings.Contains(tz, ".."):
		return nil
	}
	for _, dir := range zoneDirs {
		if data := readZone(dir + tz); data != nil {
			return data
		}
	}
	return nil
}

// readZone reads a zone file, or returns nil when it cannot be read or is not TZif data.
func readZone(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxZone+1))
	if err != nil || len(data) == 0 || len(data) > maxZone {
		return nil
	}
	if _, err := time.LoadLocationFromTZData("Local", data); err != nil {
		return nil
	}
	return data
}

// hostZone writes the instance's time zone into the guest's buffer when it fits and returns the zone's length.
func hostZone(ctx context.Context, m api.Module, ptr, capacity uint32) uint32 {
	in, _ := ctx.Value(instanceKey{}).(*Instance)
	if in == nil || len(in.zone) == 0 {
		return 0
	}
	if capacity >= uint32(len(in.zone)) {
		m.Memory().Write(ptr, in.zone)
	}
	return uint32(len(in.zone))
}
