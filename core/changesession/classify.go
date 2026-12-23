package changesession

import (
	"cmp"
	"slices"
	"strings"
)

// Surface is the part of the extension workspace a change landed in.
type Surface uint8

const (
	// SurfaceExtension is one extension directory, named by its extension id.
	SurfaceExtension Surface = iota + 1
	// SurfaceLayout is the root layout directory.
	SurfaceLayout
	// SurfaceSDK is the SDK the host ships into the workspace.
	SurfaceSDK
	// SurfaceInstructions is the workspace agent instructions file.
	SurfaceInstructions
	// SurfaceRecipes is the recipes directory.
	SurfaceRecipes
	// SurfaceOther is any other top-level entry, such as a dotfile or a file at the workspace root.
	SurfaceOther
)

// String returns the surface's lowercase name.
func (s Surface) String() string {
	switch s {
	case SurfaceExtension:
		return "extension"
	case SurfaceLayout:
		return "layout"
	case SurfaceSDK:
		return "sdk"
	case SurfaceInstructions:
		return "instructions"
	case SurfaceRecipes:
		return "recipes"
	case SurfaceOther:
		return "other"
	}
	return "unknown"
}

// Kind is how a path or a surface changed.
type Kind uint8

const (
	// KindCreated is a path or surface that did not exist before the change.
	KindCreated Kind = iota + 1
	// KindUpdated is one that existed before and after, with different content.
	KindUpdated
	// KindRemoved is one that existed before and is gone.
	KindRemoved
)

// String returns the kind's lowercase name.
func (k Kind) String() string {
	switch k {
	case KindCreated:
		return "created"
	case KindUpdated:
		return "updated"
	case KindRemoved:
		return "removed"
	}
	return "unknown"
}

// Change is one workspace surface a turn changed.
// Name is the extension id for SurfaceExtension and the top-level entry name for every other surface.
type Change struct {
	Surface Surface
	Name    string
	Kind    Kind
}

// PathChange is one changed path, relative to the workspace root with slash separators.
// BeforeDir and AfterDir report whether the path is a directory on each side.
type PathChange struct {
	Path      string
	Kind      Kind
	BeforeDir bool
	AfterDir  bool
}

// Top-level names that are workspace surfaces rather than extensions.
const (
	layoutName       = "layout"
	sdkName          = "sdk"
	instructionsName = "AGENTS.md"
	recipesName      = "recipes"
)

// Classify groups path changes by the workspace surface they landed in, one Change per surface.
// A surface's kind follows its top-level entry, or KindUpdated when only nested entries changed.
// Extension creation and removal follow directory presence before and after the turn.
// An extension is a top-level directory whose name starts with no dot and is not a reserved surface name.
// The result is sorted by surface, then name.
func Classify(paths []PathChange) []Change {
	type group struct {
		kind Kind
		dir  bool
	}
	groups := map[string]*group{}
	for _, p := range paths {
		top, _, nested := strings.Cut(p.Path, "/")
		g := groups[top]
		if g == nil {
			g = &group{kind: KindUpdated}
			groups[top] = g
		}
		if nested {
			g.dir = true
			continue
		}
		g.kind = p.Kind
		g.dir = g.dir || p.BeforeDir || p.AfterDir
		if surfaceOf(top, p.BeforeDir || p.AfterDir) == SurfaceExtension && p.BeforeDir != p.AfterDir {
			g.kind = KindRemoved
			if p.AfterDir {
				g.kind = KindCreated
			}
		}
	}

	changes := make([]Change, 0, len(groups))
	for name, g := range groups {
		changes = append(changes, Change{Surface: surfaceOf(name, g.dir), Name: name, Kind: g.kind})
	}
	slices.SortFunc(changes, func(a, b Change) int {
		return cmp.Or(cmp.Compare(a.Surface, b.Surface), strings.Compare(a.Name, b.Name))
	})
	return changes
}

func surfaceOf(name string, dir bool) Surface {
	switch {
	case name == layoutName:
		return SurfaceLayout
	case name == sdkName:
		return SurfaceSDK
	case name == instructionsName:
		return SurfaceInstructions
	case name == recipesName:
		return SurfaceRecipes
	case dir && !strings.HasPrefix(name, "."):
		return SurfaceExtension
	}
	return SurfaceOther
}
