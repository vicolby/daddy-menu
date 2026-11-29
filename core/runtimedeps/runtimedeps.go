// Package runtimedeps lists the external programs the packaged app runs and the Homebrew package that installs each.
// The release cask must declare every entry as a dependency, so a program the app starts is added here and nowhere else.
// Programs the operating system always provides (ps, the login shell, git through the Command Line Tools) are not listed.
package runtimedeps

// Kind is the kind of Homebrew package a Tool comes from.
type Kind string

const (
	Formula Kind = "formula"
	Cask    Kind = "cask"
)

// Tool is an external program the app needs at runtime.
type Tool struct {
	// Command is the executable name looked up on PATH.
	Command string
	// Name is how the tool is named to the user.
	Name string
	// Kind and Package are the Homebrew package that installs it.
	Kind    Kind
	Package string
}

// InstallHint is the command that installs the tool.
func (t Tool) InstallHint() string {
	if t.Kind == Cask {
		return "brew install --cask " + t.Package
	}
	return "brew install " + t.Package
}

// The programs the app runs. The builder starts TinyGo, Go, and wasm-opt; the agent adapter starts the Claude Code CLI.
var (
	TinyGo  = Tool{Command: "tinygo", Name: "TinyGo", Kind: Formula, Package: "tinygo"}
	Go      = Tool{Command: "go", Name: "Go", Kind: Formula, Package: "go"}
	WasmOpt = Tool{Command: "wasm-opt", Name: "wasm-opt", Kind: Formula, Package: "binaryen"}
	Claude  = Tool{Command: "claude", Name: "Claude Code", Kind: Cask, Package: "claude-code"}
)

// Required is every program the app needs.
var Required = []Tool{TinyGo, Go, WasmOpt, Claude}
