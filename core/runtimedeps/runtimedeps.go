// Package runtimedeps lists the external programs the app runs and where each comes from.
// A program is either shipped inside the app bundle (Bundled) or installed by a Homebrew dependency the release cask declares.
// The release bundle must contain every bundled tool and the cask must declare every other one, so a program the app starts
// is added here and nowhere else.
// Programs the operating system always provides (ps, the login shell, git through the Command Line Tools) are not listed.
package runtimedeps

// Kind is how a Tool reaches the user's machine.
type Kind string

const (
	// Bundled tools are copied into the app bundle under Contents/Resources/toolchain.
	Bundled Kind = "bundled"
	// Formula tools are Homebrew formulae the cask declares as dependencies.
	Formula Kind = "formula"
	// Cask tools are Homebrew casks the cask declares as dependencies.
	Cask Kind = "cask"
)

// Tool is an external program the app needs at runtime.
type Tool struct {
	// Command is the executable name looked up on PATH.
	Command string
	// Name is how the tool is named to the user.
	Name string
	Kind Kind
	// Package is the Homebrew package that installs the tool: a cask dependency, or for a bundled tool what a source checkout installs.
	Package string
	// Bundle is a bundled tool's executable, relative to Contents/Resources/toolchain.
	Bundle string
}

// InstallHint is the Homebrew command that installs the tool.
func (t Tool) InstallHint() string {
	if t.Kind == Cask {
		return "brew install --cask " + t.Package
	}
	return "brew install " + t.Package
}

// The programs the app runs. The builder starts TinyGo, Go, and wasm-opt from the bundle; the agent adapter starts the Claude Code CLI.
var (
	TinyGo  = Tool{Command: "tinygo", Name: "TinyGo", Kind: Bundled, Package: "tinygo-org/tools/tinygo", Bundle: "tinygo/bin/tinygo"}
	Go      = Tool{Command: "go", Name: "Go", Kind: Bundled, Package: "go", Bundle: "go/bin/go"}
	WasmOpt = Tool{Command: "wasm-opt", Name: "wasm-opt", Kind: Bundled, Package: "binaryen", Bundle: "binaryen/bin/wasm-opt"}
	Claude  = Tool{Command: "claude", Name: "Claude Code", Kind: Cask, Package: "claude-code"}
)

// Required is every program the app needs.
var Required = []Tool{TinyGo, Go, WasmOpt, Claude}

// CaskDependencies are the tools the release cask must declare as Homebrew dependencies.
func CaskDependencies() []Tool { return ofKind(false) }

// BundledTools are the tools the release app bundle must contain.
func BundledTools() []Tool { return ofKind(true) }

func ofKind(bundled bool) []Tool {
	var out []Tool
	for _, t := range Required {
		if (t.Kind == Bundled) == bundled {
			out = append(out, t)
		}
	}
	return out
}
