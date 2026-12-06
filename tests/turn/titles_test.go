package turn_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vicolby/daddy-menu/core/wire"
)

type waitingTitles struct {
	entered chan context.Context
	release chan struct{}
}

func (b *waitingTitles) Known() map[string]string { return nil }

func (b *waitingTitles) Titles(ctx context.Context, _ []string) map[string]string {
	b.entered <- ctx
	select {
	case <-b.release:
		return map[string]string{"weather": "Weather now"}
	case <-ctx.Done():
		return nil
	}
}

// Stop ends the agent, while the core must still name its partial changes by
// their display titles (issue 75). Core shutdown must cancel that work instead.
func TestTitleLookupSurvivesStopButEndsOnCoreShutdown(t *testing.T) {
	for _, shutdown := range []bool{false, true} {
		name := "stop"
		if shutdown {
			name = "shutdown"
		}
		t.Run(name, func(t *testing.T) {
			book := &waitingTitles{entered: make(chan context.Context, 1), release: make(chan struct{})}
			r := newRigTitled(t, book)
			defer close(book.release)
			r.submit("write weather/view/main.go package main")
			var lookup context.Context
			select {
			case lookup = <-book.entered:
			case <-time.After(hangGuard):
				t.Fatal("the turn never requested its widget titles")
			}
			if shutdown {
				r.cancel()
				select {
				case <-lookup.Done():
				case <-time.After(hangGuard):
					t.Fatal("core shutdown left the title lookup running")
				}
				return
			}
			if err := r.client.Send(wire.TurnStop{}); err != nil {
				t.Fatal(err)
			}
			// The wire is ordered: a rejected submit proves Stop was handled.
			r.submit("text another request")
			for r.nextStatus().State != wire.TurnRejected {
			}
			if err := lookup.Err(); err != nil {
				t.Fatalf("Stop discarded the pending display title: %v", err)
			}
			book.release <- struct{}{}
			got := r.result()
			if got.Outcome != wire.OutcomeStopped || got.Changes[0].Title != "Weather now" {
				t.Fatalf("stopped turn lost its display title: %+v", got)
			}
		})
	}
}

func TestATurnResultCarriesTheDisplayTitleTheCoreKnowsForEachExtension(t *testing.T) {
	book := &titleBook{titles: map[string]string{"weather": "Weather now", "clock": "Clock"}}
	r := newRigTitled(t, book)
	got := r.turn("write weather/view/main.go package main", "write clock/view/main.go package main")

	want := []wire.ChangeEntry{
		{Surface: wire.SurfaceExtension, Name: "clock", Title: "Clock", Kind: wire.ChangeUpdated},
		{Surface: wire.SurfaceExtension, Name: "weather", Title: "Weather now", Kind: wire.ChangeCreated},
	}
	if !reflect.DeepEqual(got.Changes, want) {
		t.Fatalf("changes %+v want %+v", got.Changes, want)
	}
	if len(book.asked) != 1 || !reflect.DeepEqual(book.asked[0], []string{"clock", "weather"}) {
		t.Fatalf("the core asked for titles %v", book.asked)
	}
}

func TestAnExtensionWithoutATitleIsReportedByItsNameAlone(t *testing.T) {
	r := newRigTitled(t, &titleBook{titles: map[string]string{"other": "Other"}})
	got := r.turn("write weather/view/main.go package main")
	if want := []wire.ChangeEntry{extension("weather", wire.ChangeCreated)}; !reflect.DeepEqual(got.Changes, want) {
		t.Fatalf("changes %+v want %+v", got.Changes, want)
	}

	// A core with no title source reports the same.
	got = newRig(t).turn("write weather/view/main.go package main")
	if want := []wire.ChangeEntry{extension("weather", wire.ChangeCreated)}; !reflect.DeepEqual(got.Changes, want) {
		t.Fatalf("changes %+v want %+v", got.Changes, want)
	}
}

func TestOnlyExtensionChangesAreTitledAndATurnThatChangedNothingAsksForNone(t *testing.T) {
	book := &titleBook{titles: map[string]string{"AGENTS.md": "Never", "weather": "Weather"}}
	r := newRigTitled(t, book)
	got := r.turn("write AGENTS.md changed", "write weather/view/main.go package main")
	for _, c := range got.Changes {
		if c.Surface != wire.SurfaceExtension && c.Title != "" {
			t.Fatalf("a %d surface change was titled %q", c.Surface, c.Title)
		}
	}
	if len(book.asked) != 1 || !reflect.DeepEqual(book.asked[0], []string{"weather"}) {
		t.Fatalf("the core asked for titles %v", book.asked)
	}

	nothing := &titleBook{}
	newRigTitled(t, nothing).turn("text just looking")
	if len(nothing.asked) != 0 {
		t.Fatalf("a turn that changed nothing asked for titles %v", nothing.asked)
	}
}

func TestATitleIsOneCleanLineOfBoundedLength(t *testing.T) {
	book := &titleBook{titles: map[string]string{"weather": "  Two\nlines\x00 and\ttabs\xff  "}}
	got := newRigTitled(t, book).turn("write weather/view/main.go package main")
	if title := got.Changes[0].Title; title != "Two lines and tabs�" {
		t.Fatalf("title %q", title)
	}

	book = &titleBook{titles: map[string]string{"weather": strings.Repeat("é", 500)}}
	got = newRigTitled(t, book).turn("write weather/view/main.go package main")
	if n := len([]rune(got.Changes[0].Title)); n != wire.MaxTitleRunes {
		t.Fatalf("title has %d runes, want the cap of %d", n, wire.MaxTitleRunes)
	}

	book = &titleBook{titles: map[string]string{"weather": " \n\t "}}
	got = newRigTitled(t, book).turn("write weather/view/main.go package main")
	if title := got.Changes[0].Title; title != "" {
		t.Fatalf("a blank title became %q", title)
	}
}

func TestAChangedExtensionCarriesTheTitleItHadWhenTheTurnBegan(t *testing.T) {
	book := &titleBook{
		known: map[string]string{"clock": "Clock", "uptime": "Uptime", "weather": "Weather from a removed widget"},
		// The turn renamed the clock, and a removed extension is still known by the title it showed.
		titles: map[string]string{"clock": "Big clock", "uptime": "Uptime", "weather": "Weather"},
	}
	r := newRigTitled(t, book)
	writeFile(t, r.path("uptime/view/main.go"), "package main\n")
	got := r.turn("write clock/view/main.go package main // big", "remove uptime", "write weather/view/main.go package main")

	want := []wire.ChangeEntry{
		{Surface: wire.SurfaceExtension, Name: "clock", Title: "Big clock", Before: "Clock", Kind: wire.ChangeUpdated},
		{Surface: wire.SurfaceExtension, Name: "uptime", Title: "Uptime", Before: "Uptime", Kind: wire.ChangeRemoved},
		// A created extension had no widget when the turn began, whatever an earlier one of that name showed.
		{Surface: wire.SurfaceExtension, Name: "weather", Title: "Weather", Kind: wire.ChangeCreated},
	}
	if !reflect.DeepEqual(got.Changes, want) {
		t.Fatalf("changes %+v want %+v", got.Changes, want)
	}
}
