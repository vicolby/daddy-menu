package main

import (
	"os"
	"testing"

	"github.com/vicolby/daddy-menu/sdk/view"
)

// TestRender is copied into a seeded starter widget; it writes the encoded tree for the outer test to decode.
func TestRender(t *testing.T) {
	tree, err := view.Finish(Render())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("DM_TREE_OUT"), tree, 0o644); err != nil {
		t.Fatal(err)
	}
}
