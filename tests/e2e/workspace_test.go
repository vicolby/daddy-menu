package e2e_test

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/core/statedir"
	"github.com/vicolby/daddy-menu/sdk"
)

// The host ships no widget, so a test that needs one at launch has a fixture of its own. prepareHome places helloID in a
// disposable HOME whose workspace has no extension yet, so the tests that watch a widget at launch, or hold one still, have
// one without each writing it. A test about the empty workspace itself calls emptyWorkspace(home) first.

// helloID is the fixture extension prepareHome places in an empty workspace.
const helloID = "hello"

// helloTitle is the title of its card.
const helloTitle = "Hello"

// helloSource is its view module: one card, as the instructions teach a view to be written.
const helloSource = `package main

import (
	"github.com/vicolby/daddy-menu/sdk/render"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

func init() { render.Set(Render) }

// Render describes the card.
func Render() view.Node {
	return view.Card("Hello",
		view.Text("A fixture widget the tests place in an empty workspace."),
	)
}
`

var noHello sync.Map

// emptyWorkspace keeps prepareHome from placing the hello fixture in home, so its first launch has no widget.
func emptyWorkspace(home string) { noHello.Store(home, true) }

// stateOf is the runtime state directory of a dev app run with the given HOME.
func stateOf(home string) string { return filepath.Join(home, ".daddy-menu") }

// sdkOf is where the core keeps the SDK source for a dev app run with the given HOME.
func sdkOf(home string) string { return statedir.SDK(stateOf(home)) }

// repoSDK is the SDK source of this checkout, which stands in for a home's SDK where a go.mod is written before there is a home.
func repoSDK(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "sdk"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// goModFor is the go.mod the workspace instructions teach for extension id, with the SDK in sdkDir.
func goModFor(id, sdkDir string) string {
	return "module " + id + "\n\ngo 1.26\n\nrequire " + sdk.Module + " v0.0.0\n\nreplace " + sdk.Module + " => " + sdkDir + "\n"
}

// seedSDK places the SDK in home's state directory, as the core does at launch.
func seedSDK(t *testing.T, home string) {
	t.Helper()
	set, err := seed.SDK()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Seed(sdkOf(home), set); err != nil {
		t.Fatal(err)
	}
}

// seedWorkspace places the SDK and the workspace instructions in home, as the core does at launch, and returns the workspace.
func seedWorkspace(t *testing.T, home string) string {
	t.Helper()
	seedSDK(t, home)
	set, err := seed.Defaults(sdkOf(home))
	if err != nil {
		t.Fatal(err)
	}
	workspace := workspaceOf(home)
	if _, err := seed.Seed(workspace, set); err != nil {
		t.Fatal(err)
	}
	return workspace
}

// writeExtension writes files, given by path inside the extension, as extension id of home's workspace, with the go.mod
// the instructions teach unless files has one. It returns the extension's directory.
func writeExtension(t *testing.T, home, id string, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(workspaceOf(home), id)
	if _, ok := files["go.mod"]; !ok {
		files["go.mod"] = goModFor(id, sdkOf(home))
	}
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// placeHello writes the hello fixture into home when its workspace holds no extension and the state is writable.
// A home whose state or workspace a test blocked on purpose is left as it is.
func placeHello(home string) {
	if _, none := noHello.Load(home); none {
		return
	}
	entries, err := os.ReadDir(workspaceOf(home))
	if err != nil && !os.IsNotExist(err) {
		return
	}
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(workspaceOf(home), e.Name(), "view")); err == nil {
			return
		}
	}
	dir := filepath.Join(workspaceOf(home), helloID)
	for name, content := range map[string]string{
		"go.mod":       goModFor(helloID, sdkOf(home)),
		"view/main.go": helloSource,
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if os.MkdirAll(filepath.Dir(path), 0o755) != nil || os.WriteFile(path, []byte(content), 0o644) != nil {
			return
		}
	}
}
