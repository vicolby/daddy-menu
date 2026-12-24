package guidance_test

import (
	"io/fs"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/core/guidance"
	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/sdk"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

const instructionsPath = "AGENTS.md"

// sdkDir is where the seeded instructions say the SDK source is. It is outside the workspace, and a test fixes it so the
// instructions' text is the same on every run.
var sdkDir = filepath.Join(string(filepath.Separator), "state", "sdk")

func seeded(t *testing.T) seed.Set {
	t.Helper()
	set, err := seed.Defaults(sdkDir)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// instructions is the workspace agent instructions as the seeder places them in a workspace.
func instructions(t *testing.T) string {
	t.Helper()
	data, ok := seeded(t).Files[instructionsPath]
	if !ok {
		t.Fatalf("the managed defaults do not seed %s", instructionsPath)
	}
	return string(data)
}

// texts are the two shipped halves of the guidance, by name.
func texts(t *testing.T) map[string]string {
	t.Helper()
	return map[string]string{"workspace instructions": instructions(t), "agent prompt": guidance.Prompt()}
}

var (
	codeSpan   = regexp.MustCompile("`([^`\n]+)`")
	pathLike   = regexp.MustCompile(`^[A-Za-z0-9_.<>/-]+$`)
	importBase = "github.com/vicolby/daddy-menu/sdk"
)

// workspacePaths returns every slash path the text names in code spans: a span that contains a slash or ends in a file extension.
func workspacePaths(text string) []string {
	var paths []string
	for _, m := range codeSpan.FindAllStringSubmatch(text, -1) {
		span := m[1]
		if !pathLike.MatchString(span) || !(strings.Contains(span, "/") || regexp.MustCompile(`\.(go|md|mod|wasm)$`).MatchString(span)) {
			continue
		}
		paths = append(paths, span)
	}
	return paths
}

func TestGuidanceReferencesOnlyWorkspacePathsAndTheSDKSource(t *testing.T) {
	set := seeded(t)
	for name, text := range texts(t) {
		t.Run(name, func(t *testing.T) {
			// The SDK source directory is the one place outside the workspace the guidance names.
			text = strings.ReplaceAll(text, sdkDir, "<sdk>")
			for _, bad := range []string{"://", "www.", ".com", "ARCHITECTURE", "VISION", "GLOSSARY", "docs/", "core/", "shell/", "tests/", "~/", ".daddy-menu", "wazero", "Odin", "TinyGo", "tinygo", "baby-menu"} {
				// The SDK's import path is the one external-looking name an extension must write.
				if strings.Contains(strings.ReplaceAll(text, importBase, ""), bad) {
					t.Errorf("guidance mentions %q, which is not inside the workspace", bad)
				}
			}
			paths := workspacePaths(text)
			if len(paths) == 0 && name == "workspace instructions" {
				t.Fatal("the instructions name no workspace file")
			}
			for _, p := range paths {
				// An import path is the SDK's, whose source is in the SDK directory, or the standard library's.
				if rest, ok := strings.CutPrefix(p, importBase); ok {
					p = "<sdk>" + rest
				} else if slices.Contains([]string{"encoding/json"}, p) {
					continue
				}
				if rest, ok := strings.CutPrefix(p, "<sdk>"); ok {
					if rest != "" && !hasSDKPath(strings.TrimPrefix(rest, "/")) {
						t.Errorf("%q does not exist in the SDK source", p)
					}
					continue
				}
				if strings.HasPrefix(p, "/") || strings.Contains(p, "..") {
					t.Errorf("%q is not a path inside the workspace", p)
					continue
				}
				if rest, ok := strings.CutPrefix(p, "<id>/"); ok {
					// A path under the placeholder id is the layout of an extension: its manifest, view, or server.
					part, _, _ := strings.Cut(rest, "/")
					if !slices.Contains([]string{"", "go.mod", "view", "server"}, part) {
						t.Errorf("%q is not part of an extension's layout", p)
					}
					continue
				}
				if !hasPath(set, p) {
					t.Errorf("%q does not exist in the seeded workspace", p)
				}
			}
		})
	}
}

// hasSDKPath reports whether the SDK source holds the file or directory p.
func hasSDKPath(p string) bool {
	_, err := fs.Stat(sdk.Source, strings.TrimSuffix(p, "/"))
	return err == nil
}

// hasPath reports whether the seeded workspace holds the file or directory p.
func hasPath(set seed.Set, p string) bool {
	p = strings.TrimSuffix(p, "/")
	if _, ok := set.Files[p]; ok {
		return true
	}
	for f := range set.Files {
		if strings.HasPrefix(f, p+"/") {
			return true
		}
	}
	return false
}

func TestInstructionsCoverEverySDKEntryPoint(t *testing.T) {
	missing, err := guidance.Uncovered(sdk.Source, instructions(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) > 0 {
		t.Fatalf("the workspace instructions do not mention these SDK entry points in a code span: %v", missing)
	}
}

func TestEntryPointsAreTheExportedNamesOfTheSDKPackages(t *testing.T) {
	got, err := guidance.EntryPoints(sdk.Source)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"view.Card", "view.Button", "view.IconButton", "view.Image", "view.Table", "view.TableRow", "view.TableHeader", "view.Flex", "view.Fixed", "view.TableColumn.AlignEnd", "view.TableColumn.Truncate", "view.Status", "view.Field", "view.Select", "view.EventInput", "view.EventChange", "view.Finish", "view.Node.Key", "view.EventShown", "view.DecodeEvent",
		"render.Set", "widget.OnEvent", "widget.OnMessage", "widget.Context.Invoke", "widget.Context.InvokeExtension", "widget.Message",
		"server.Action", "server.Do", "server.Get", "server.Post", "server.Exec", "server.ReadFile", "server.WriteFile", "server.Log",
		"server.ErrLimit", "server.Header.Set",
		"abi.StateOK", "abi.StateUnavailable", "abi.StateSignInRequired", "abi.StateStale", "abi.IconRefresh",
		"abi.FitContain", "abi.FitCover", "abi.FitFill", "abi.MaskNone", "abi.MaskRounded", "abi.MaskCircle", "abi.ImageFit", "abi.ImageMask", "abi.ImageMaxBytes", "abi.ImageMaxSide",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("entry points lack %s", want)
		}
	}
	for _, internal := range []string{"abi.EncodeEvent", "abi.DecodeMessage", "abi.KindCard"} {
		if slices.Contains(got, internal) {
			t.Errorf("entry points include the wire internal %s", internal)
		}
	}
}

func TestCoverageFailsWhenAnEntryPointIsAddedWithoutGuidance(t *testing.T) {
	src := fstest.MapFS{
		"view/view.go":     {Data: []byte("package view\nfunc Card() {}\n")},
		"widget/widget.go": {Data: []byte("package widget\ntype Context struct{}\nfunc (Context) Invoke() {}\n")},
	}
	text := "Use `Card`, and `Context.Invoke` for server data."
	if missing, err := guidance.Uncovered(src, text); err != nil || len(missing) != 0 {
		t.Fatalf("a fully described SDK reports %v, %v", missing, err)
	}

	src["server/server.go"] = &fstest.MapFile{Data: []byte("package server\nfunc Brand() {}\nfunc (Header) Add() {}\ntype Header map[string]string\nfunc hidden() {}\n")}
	missing, err := guidance.Uncovered(src, text)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"server.Brand", "server.Header", "server.Header.Add"}
	if !slices.Equal(missing, want) {
		t.Fatalf("missing %v, want %v", missing, want)
	}

	// A bare word in prose is not coverage: the entry point must be named in a code span.
	if missing, _ := guidance.Uncovered(src, text+" Brand and Header and Add"); len(missing) != 3 {
		t.Fatalf("prose counted as coverage: %v", missing)
	}
	if missing, _ := guidance.Uncovered(src, text+" `Brand` `Header` `Header.Add`"); len(missing) != 0 {
		t.Fatalf("a described SDK still reports %v", missing)
	}

	// Header.Get names that method. It does not name a function Get in this package or another.
	src["view/view.go"] = &fstest.MapFile{Data: []byte("package view\nfunc Card() {}\nfunc Get() {}\n")}
	src["server/server.go"] = &fstest.MapFile{Data: []byte("package server\nfunc Get() {}\ntype Header map[string]string\nfunc (Header) Get() {}\n")}
	missing, err = guidance.Uncovered(src, text+" `Header.Get`")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(missing, []string{"server.Get", "view.Get"}) {
		t.Fatalf("Header.Get counted as Get: %v", missing)
	}
	if missing, _ := guidance.Uncovered(src, text+" `Get`"); !slices.Equal(missing, []string{"server.Header", "server.Header.Get"}) {
		t.Fatalf("bare Get counted as Header.Get: %v", missing)
	}
}

func TestGuidanceShipsNoProviderSpecificDefaultWidget(t *testing.T) {
	set := seeded(t)
	if got := slices.Sorted(maps.Keys(set.Files)); !slices.Equal(got, []string{instructionsPath}) {
		t.Fatalf("shipped files %v, want only the instructions", got)
	}
	providers := []string{
		"openai", "anthropic", "claude", "codex", "gemini", "copilot", "cursor", "github", "gitlab", "linear", "jira", "slack", "stripe",
		"spotify", "google", "aws", "azure", "vercel", "cloudflare", "notion", "weather", "stock", "crypto", "quota",
	}
	for name, text := range texts(t) {
		lower := strings.ToLower(strings.ReplaceAll(text, importBase, ""))
		for _, p := range providers {
			if strings.Contains(lower, p) {
				t.Errorf("%s names the provider %q", name, p)
			}
		}
	}
}

func TestGuidanceDescribesOnlyTheHostABI(t *testing.T) {
	for name, text := range texts(t) {
		for _, internal := range []string{"wire", "socket", "retained", "shell", "registry", "change session", "snapshot", "FSEvents", "Metal"} {
			if strings.Contains(strings.ToLower(text), strings.ToLower(internal)) {
				t.Errorf("%s names the host internal %q", name, internal)
			}
		}
	}
}

func TestInstructionsTeachTheContract(t *testing.T) {
	text := strings.ToLower(instructions(t))
	for _, want := range []struct{ why, phrase string }{
		{"the view module", "`<id>/view/main.go`"},
		{"the optional server module", "`<id>/server/main.go`"},
		{"the extension manifest", "`<id>/go.mod`"},
		{"the go.mod to write", "replace " + importBase + " => " + sdkDir},
		{"a view to start from", "render.Set(Render)"},
		{"the unavailable state", "unavailable"},
		{"the sign-in state", "sign-in required"},
		{"the stale state", "stale"},
		{"no fabricated data", "never fabricate"},
		{"inspecting the real source first", "inspect the real source"},
		{"verifying against the source", "verify the finished widget"},
		{"fetching on shown", "shown"},
		{"a render that never invokes", "render"},
		{"the SDK source to read", "read the sdk source in `" + sdkDir + "`"},
		{"the SDK is not to be edited", "never edit it"},
		{"the host restores managed files", "restores"},
	} {
		if !strings.Contains(text, strings.ToLower(want.phrase)) {
			t.Errorf("the instructions do not cover %s (%q)", want.why, want.phrase)
		}
	}
}

func TestInstructionsStateTheHostLimits(t *testing.T) {
	text := instructions(t)
	deadlines := exthost.DefaultDeadlines()
	for _, want := range []string{
		"50 ms",     // render, on_event, on_message hard deadline
		"20 s",      // server action deadline
		"16 HTTP",   // requests per action
		"10 s",      // one HTTP request or process
		"4 MiB",     // HTTP response body
		"1 MiB",     // process output and file size
		"4 process", // processes per action
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the instructions do not state the limit %q", want)
		}
	}
	if got := deadlines[exthost.Render].Hard.Milliseconds(); got != 50 {
		t.Errorf("the host render deadline is %d ms; the instructions say 50 ms, so update them", got)
	}
	if got := deadlines[exthost.Action].Hard.Seconds(); got != 20 {
		t.Errorf("the host action deadline is %v s; the instructions say 20 s, so update them", got)
	}
	if abi.MaxExecProcesses != 4 || abi.MaxFileBytes != 1<<20 || abi.MaxExecOutput != 1<<20 {
		t.Errorf("the host exec and file limits changed; update the instructions")
	}
}

func TestPromptPointsAtTheInstructionsAndKeepsTheTruthfulRules(t *testing.T) {
	prompt := guidance.Prompt()
	for _, want := range []string{"`AGENTS.md`", "never fabricate", "unavailable", "sign-in required", "stale", "inspect the real source", "verify the finished widget"} {
		if !strings.Contains(strings.ToLower(prompt), strings.ToLower(want)) {
			t.Errorf("the agent prompt lacks %q", want)
		}
	}
	if len(prompt) > 2500 {
		t.Errorf("the agent prompt is %d bytes: it rides every turn, so keep the detail in the instructions", len(prompt))
	}
}

// The workspace ships no starter and holds no SDK copy, so neither is a place the agent is sent to.
func TestGuidanceNamesNoStarterAndNoSDKInTheWorkspace(t *testing.T) {
	for name, text := range texts(t) {
		lower := strings.ToLower(strings.ReplaceAll(text, sdkDir, "<sdk>"))
		for _, gone := range []string{"starter", "`sdk/", "sdk/go.mod", "../sdk"} {
			if strings.Contains(lower, gone) {
				t.Errorf("%s still names %q", name, gone)
			}
		}
	}
	if !strings.Contains(strings.ToLower(guidance.Prompt()), "sdk source is for reading only") {
		t.Error("the agent prompt does not keep the SDK source read-only")
	}
}
