package exthost_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/exthost"
)

// epochIn formats the Unix epoch the way the zone fixtures do, in loc.
func epochIn(loc *time.Location) string { return time.Unix(0, 0).In(loc).Format("15:04 MST") }

func renderEpoch(t *testing.T, h *exthost.Host) string {
	t.Helper()
	res, err := load(t, h, "zoneview").Call(context.Background(), exthost.Render, nil)
	if err != nil {
		t.Fatal(err)
	}
	return string(res.Output)
}

func TestAViewModuleFormatsTimesInTheTimeZoneTZNames(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	t.Setenv("TZ", "America/New_York")
	if got := renderEpoch(t, h); got != "19:00 EST" {
		t.Fatalf("the epoch renders as %q, want 19:00 EST", got)
	}
	t.Setenv("TZ", "Asia/Tokyo")
	if got := renderEpoch(t, h); got != "09:00 JST" {
		t.Fatalf("a module loaded after TZ changed renders the epoch as %q, want 09:00 JST", got)
	}
}

func TestAServerModuleFormatsTimesInTheTimeZoneTZNames(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	t.Setenv("TZ", "America/New_York")
	in := loadServer(t, h, "zoneserver")
	if _, got, err := action(t, in, "epoch", ""); err != nil || got != "19:00 EST" {
		t.Fatalf("the epoch action answered %q, %v, want 19:00 EST", got, err)
	}
}

func TestAModuleKeepsUTCWhenTZIsEmptyOrUnknown(t *testing.T) {
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	for _, tz := range []string{"", "UTC", "Nowhere/Atlantis", "../../etc/passwd"} {
		t.Setenv("TZ", tz)
		if got := renderEpoch(t, h); got != "00:00 UTC" {
			t.Errorf("TZ=%q renders the epoch as %q, want 00:00 UTC", tz, got)
		}
	}
}

func TestAModuleFormatsTimesInTheSystemTimeZoneWithoutTZ(t *testing.T) {
	data, err := os.ReadFile("/etc/localtime")
	if err != nil {
		t.Skipf("no system time zone: %v", err)
	}
	system, err := time.LoadLocationFromTZData("Local", data)
	if err != nil {
		t.Fatal(err)
	}
	h, _ := newHost(t, exthost.Config{Deadlines: deadlines(2 * time.Second)})
	t.Setenv("TZ", "")
	os.Unsetenv("TZ")
	if got, want := renderEpoch(t, h), epochIn(system); got != want {
		t.Fatalf("the epoch renders as %q, want the system zone's %q", got, want)
	}
}
