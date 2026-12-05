package turn_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/wire"
)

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
