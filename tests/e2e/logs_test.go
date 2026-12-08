package e2e_test

import (
	"fmt"
	"testing"
)

func TestLogsWaitForAllAcceptsEitherStartupOrder(t *testing.T) {
	t.Parallel()
	const failure = "core: launch render: unavailable"
	const visibility = "core: popover visible=false"
	patterns := []string{`^core: popover visible=false$`, `^core: launch render: `}
	for order, lines := range [][]string{{failure, visibility}, {visibility, failure}} {
		for consumed := 0; consumed <= len(lines); consumed++ {
			t.Run(fmt.Sprintf("order%d/consumed%d", order, consumed), func(t *testing.T) {
				incoming := make(chan string, len(lines))
				for _, line := range lines {
					incoming <- line
				}
				close(incoming)
				l := &logs{t: t, lines: incoming}
				for _, line := range lines[:consumed] {
					l.waitFor(line)
				}
				l.waitForAll()
				if len(l.seen) != consumed {
					t.Fatal("waiting for no signals consumed log output")
				}
				l.waitForAll(patterns...)
				l.waitForAll(patterns...)
				for _, pattern := range patterns {
					if !containsLine(l.seen, pattern) {
						t.Fatalf("returned before observing %q", pattern)
					}
				}
			})
		}
	}
}
