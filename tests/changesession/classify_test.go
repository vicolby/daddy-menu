package changesession_test

import (
	"slices"
	"testing"

	cs "github.com/vicolby/daddy-menu/core/changesession"
)

func TestClassify(t *testing.T) {
	created, updated, removed := cs.KindCreated, cs.KindUpdated, cs.KindRemoved
	tests := []struct {
		name  string
		paths []cs.PathChange
		want  []cs.Change
	}{
		{name: "nothing", paths: nil, want: []cs.Change{}},
		{
			name: "created extension",
			paths: []cs.PathChange{
				{Path: "weather", Kind: created, AfterDir: true},
				{Path: "weather/view", Kind: created, AfterDir: true},
				{Path: "weather/view/main.go", Kind: created},
			},
			want: []cs.Change{{Surface: cs.SurfaceExtension, Name: "weather", Kind: created}},
		},
		{
			name:  "updated extension",
			paths: []cs.PathChange{{Path: "weather/view/main.go", Kind: updated}},
			want:  []cs.Change{{Surface: cs.SurfaceExtension, Name: "weather", Kind: updated}},
		},
		{
			name:  "file created inside an existing extension",
			paths: []cs.PathChange{{Path: "weather/server/main.go", Kind: created}},
			want:  []cs.Change{{Surface: cs.SurfaceExtension, Name: "weather", Kind: updated}},
		},
		{
			name: "removed extension",
			paths: []cs.PathChange{
				{Path: "weather/view/main.go", Kind: removed},
				{Path: "weather", Kind: removed, BeforeDir: true},
			},
			want: []cs.Change{{Surface: cs.SurfaceExtension, Name: "weather", Kind: removed}},
		},
		{
			name:  "empty extension directory",
			paths: []cs.PathChange{{Path: "weather", Kind: created, AfterDir: true}},
			want:  []cs.Change{{Surface: cs.SurfaceExtension, Name: "weather", Kind: created}},
		},
		{
			name: "layout",
			paths: []cs.PathChange{
				{Path: "layout", Kind: created, AfterDir: true},
				{Path: "layout/main.go", Kind: created},
			},
			want: []cs.Change{{Surface: cs.SurfaceLayout, Name: "layout", Kind: created}},
		},
		{
			name: "sdk, instructions, and recipes are not extensions",
			paths: []cs.PathChange{
				{Path: "sdk/view/view.go", Kind: updated},
				{Path: "AGENTS.md", Kind: updated},
				{Path: "recipes", Kind: removed, BeforeDir: true},
				{Path: "recipes/quota.md", Kind: removed},
			},
			want: []cs.Change{
				{Surface: cs.SurfaceSDK, Name: "sdk", Kind: updated},
				{Surface: cs.SurfaceInstructions, Name: "AGENTS.md", Kind: updated},
				{Surface: cs.SurfaceRecipes, Name: "recipes", Kind: removed},
			},
		},
		{
			name: "root files and dot entries are other",
			paths: []cs.PathChange{
				{Path: "notes.txt", Kind: created},
				{Path: ".cache/x", Kind: created},
				{Path: ".git", Kind: created, AfterDir: true},
			},
			want: []cs.Change{
				{Surface: cs.SurfaceOther, Name: ".cache", Kind: updated},
				{Surface: cs.SurfaceOther, Name: ".git", Kind: created},
				{Surface: cs.SurfaceOther, Name: "notes.txt", Kind: created},
			},
		},
		{
			name: "sorted by surface then name",
			paths: []cs.PathChange{
				{Path: "AGENTS.md", Kind: updated},
				{Path: "layout/main.go", Kind: updated},
				{Path: "zeta/view/main.go", Kind: updated},
				{Path: "alpha/view/main.go", Kind: updated},
			},
			want: []cs.Change{
				{Surface: cs.SurfaceExtension, Name: "alpha", Kind: updated},
				{Surface: cs.SurfaceExtension, Name: "zeta", Kind: updated},
				{Surface: cs.SurfaceLayout, Name: "layout", Kind: updated},
				{Surface: cs.SurfaceInstructions, Name: "AGENTS.md", Kind: updated},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cs.Classify(tt.paths); !slices.Equal(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestClassifyDirectoryTransitions(t *testing.T) {
	for _, name := range []string{"weather", "layout", "sdk", "recipes", "AGENTS.md", ".cache"} {
		for _, afterDir := range []bool{false, true} {
			for _, nestedFirst := range []bool{false, true} {
				paths := []cs.PathChange{
					{Path: name, Kind: cs.KindUpdated, BeforeDir: !afterDir, AfterDir: afterDir},
					{Path: name + "/view/main.go", Kind: cs.KindRemoved},
				}
				if afterDir {
					paths[1].Kind = cs.KindCreated
				}
				if nestedFirst {
					slices.Reverse(paths)
				}
				want := cs.Change{Name: name, Kind: cs.KindUpdated}
				switch name {
				case "weather":
					want.Surface = cs.SurfaceExtension
					want.Kind = cs.KindRemoved
					if afterDir {
						want.Kind = cs.KindCreated
					}
				case "layout":
					want.Surface = cs.SurfaceLayout
				case "sdk":
					want.Surface = cs.SurfaceSDK
				case "recipes":
					want.Surface = cs.SurfaceRecipes
				case "AGENTS.md":
					want.Surface = cs.SurfaceInstructions
				default:
					want.Surface = cs.SurfaceOther
				}
				if got := cs.Classify(paths); !slices.Equal(got, []cs.Change{want}) {
					t.Fatalf("%s afterDir=%t nestedFirst=%t: got %v, want %v", name, afterDir, nestedFirst, got, want)
				}
			}
		}
	}
}
