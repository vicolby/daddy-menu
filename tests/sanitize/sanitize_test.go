package sanitize_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vicolby/daddy-menu/core/sanitize"
)

func TestADirectoryBecomesRelativeAndHomeBecomesTilde(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}
	ws := filepath.Join(t.TempDir(), "ws")
	s := sanitize.New(ws)
	got := s.Clean("open " + ws + "/a/b.go: bad; in " + ws + " and " + home + "/.ssh\x07")
	want := "open a/b.go: bad; in . and ~/.ssh"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestASiblingThatSharesAPrefixIsLeftAlone(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "ws")
	s := sanitize.New(ws)
	in := "open " + ws + "2/x and " + ws + "-old/y"
	if got := s.Clean(in); got != in {
		t.Fatalf("got %q want %q", got, in)
	}
}

func TestPunctuationInsideASiblingNameDoesNotEndAPath(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	ws := filepath.Join(root, "workspace")
	state := filepath.Join(root, "state")
	t.Setenv("HOME", home)
	for name, s := range map[string]*sanitize.Sanitizer{
		"New":         sanitize.New(ws, state),
		"NewRelative": sanitize.NewRelative(ws, state),
	} {
		t.Run(name, func(t *testing.T) {
			for method, rewrite := range map[string]func(string) string{"Clean": s.Clean, "Paths": s.Paths} {
				t.Run(method, func(t *testing.T) {
					for _, dir := range []string{home, ws, state} {
						for _, suffix := range []string{
							"[backup]/pkg", "[backup]", "(backup)/pkg", "{backup}/pkg", "<backup>/pkg",
							",backup/pkg", ";backup/pkg", ":backup/pkg", "'backup/pkg", "\"backup/pkg", "`backup/pkg",
							"!backup/pkg", "?backup/pkg", "|backup/pkg", "]backup/pkg", "}backup/pkg", ">backup/pkg",
							")backup/pkg", ".backup/pkg", "[!]/pkg", "!?/pkg", ".[backup]/pkg",
						} {
							in := "open " + dir + suffix + ": denied"
							if got := rewrite(in); got != in {
								t.Errorf("%s(%q) = %q, want unchanged sibling path", method, in, got)
							}
						}
					}
					in := "open " + ws + "/a.go and " + state + "/b.go and " + home + "/c.go"
					want := "open a.go and b.go and ~/c.go"
					if got := rewrite(in); got != want {
						t.Errorf("%s(%q) = %q, want %q", method, in, got, want)
					}
				})
			}
		})
	}
}

func TestADirectoryInsideAnotherIsNotHalfRewritten(t *testing.T) {
	outer := filepath.Join(t.TempDir(), "state")
	inner := filepath.Join(outer, "ws")
	got := sanitize.New(outer, inner).Clean("at " + inner + "/f")
	if got != "at f" {
		t.Fatalf("got %q", got)
	}
}

func TestTheCutComesAfterTheRewrite(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "workspace")
	s := sanitize.New(ws)
	pad := strings.Repeat("a", sanitize.MaxLen-10)
	got := s.Clean(pad + " " + ws + "/file.go")
	if got != pad+" file.go" {
		t.Fatalf("path was cut before it was rewritten: %q", got[len(got)-20:])
	}
}

func TestLengthIsBoundedOnARuneBoundary(t *testing.T) {
	got := sanitize.New().Clean(strings.Repeat("é", sanitize.MaxLen))
	if !strings.HasSuffix(got, "...") || !strings.HasPrefix(got, "é") {
		t.Fatalf("got %q", got[len(got)-10:])
	}
	if body := strings.TrimSuffix(got, "..."); len(body) > sanitize.MaxLen || strings.ContainsRune(body, '\uFFFD') {
		t.Fatalf("cut inside a rune: len %d", len(body))
	}
}

func TestPathsChangesOnlyPaths(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "ws")
	got := sanitize.New(ws).Paths("\x07 " + ws + "/a.go:1:2: x\n")
	if got != "\x07 a.go:1:2: x\n" {
		t.Fatalf("got %q", got)
	}
}

func TestSentenceAndBracketPunctuationEndsAPath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "/" {
		t.Skip("no home directory")
	}
	ws := filepath.Join(t.TempDir(), "ws")
	s := sanitize.New(ws)
	for in, want := range map[string]string{
		"wrote " + ws + ".":                      "wrote ..",
		"wrote " + ws + ". Next":                 "wrote .. Next",
		"is it " + home + "?":                    "is it ~?",
		"done " + home + "!":                     "done ~!",
		"[" + home + "] {" + ws + "}":            "[~] {.}",
		"see " + ws + "/a.go.":                   "see a.go.",
		"keep " + ws + ".bak and " + ws + ".txt": "keep " + ws + ".bak and " + ws + ".txt",
	} {
		if got := s.Clean(in); got != want {
			t.Errorf("Clean(%q) = %q want %q", in, got, want)
		}
	}
}

func TestAControlCharacterAfterAPathDoesNotHideIt(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "/" {
		t.Skip("no home directory")
	}
	ws := filepath.Join(t.TempDir(), "ws")
	got := sanitize.New(ws).Clean("at " + ws + "\x1b: denied and " + home + "\x07")
	if want := "at .: denied and ~"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
