// Package guidance is the embedded agent's prompt and the checks that keep the workspace instructions whole.
// The agent prompt rides every turn and points at the workspace agent instructions, which the seeder places in the
// workspace as a managed default. Both describe only the host ABI that extensions are written against, and both name only
// files inside the extension workspace, except the SDK source directory, which the instructions name by its absolute path
// because the agent reads it and the workspace does not hold it.
package guidance

import (
	_ "embed"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"regexp"
	"slices"
	"strings"
)

//go:embed prompt.md
var prompt string

//go:embed undone.md
var undone string

// requestFollows closes the agent prompt, since the user's request reaches the agent after it.
const requestFollows = "The request follows."

// Prompt is the agent prompt the core sends with each turn, ahead of the user's request.
// It is short on purpose: the contract lives in the workspace instructions, and the prompt carries the rules that must
// hold even when the agent does not read them.
func Prompt() string { return strings.TrimSpace(prompt) + "\n\n" + requestFollows }

// AfterUndo adds an earlier-Undo reminder to Prompt, asking the agent to inspect current files instead of relying on
// its session memory. The turn runner owns when the reminder is sent and retried.
func AfterUndo() string {
	return strings.TrimSpace(prompt) + "\n\n" + strings.TrimSpace(undone) + "\n\n" + requestFollows
}

// abiPrefixes select the exported names of the abi package that a widget author writes by hand.
// The rest of abi is the wire encoding, which no extension touches.
var abiPrefixes = []string{"State", "Icon", "Fit", "Mask", "Image"}

// EntryPoints returns every name an extension author can write against the SDK, as "package.Name" or
// "package.Type.Method", sorted. sdkSource is the SDK module's source, as the sdk package embeds it.
// It covers the exported functions, methods, types, constants, and variables of the view, render, widget, and server packages,
// except the Error and Is methods that make an error type match the standard library. It also includes the status
// states, icons, image fits, image masks, and image limits of the abi package. Other abi names are the wire encoding and are not entry points.
func EntryPoints(sdkSource fs.FS) ([]string, error) {
	seen := map[string]bool{}
	for _, pkg := range []string{"view", "render", "widget", "server", "abi"} {
		files, err := fs.Glob(sdkSource, pkg+"/*.go")
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			data, err := fs.ReadFile(sdkSource, file)
			if err != nil {
				return nil, err
			}
			parsed, err := parser.ParseFile(token.NewFileSet(), file, data, 0)
			if err != nil {
				return nil, fmt.Errorf("guidance: %w", err)
			}
			collect(pkg, parsed, seen)
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
}

func collect(pkg string, file *ast.File, seen map[string]bool) {
	// keep says whether an exported name of pkg is an entry point.
	keep := func(name string) bool {
		if !ast.IsExported(name) {
			return false
		}
		if pkg != "abi" {
			return true
		}
		for _, p := range abiPrefixes {
			if strings.HasPrefix(name, p) {
				return true
			}
		}
		return false
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil {
				if keep(d.Name.Name) {
					seen[pkg+"."+d.Name.Name] = true
				}
				continue
			}
			// Error and Is only satisfy the standard error interfaces, so no author calls them.
			if recv := receiverName(d.Recv.List[0].Type); pkg != "abi" && keep(recv) && keep(d.Name.Name) && d.Name.Name != "Error" && d.Name.Name != "Is" {
				seen[pkg+"."+recv+"."+d.Name.Name] = true
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if keep(s.Name.Name) {
						seen[pkg+"."+s.Name.Name] = true
					}
				case *ast.ValueSpec:
					for _, n := range s.Names {
						if keep(n.Name) {
							seen[pkg+"."+n.Name] = true
						}
					}
				}
			}
		}
	}
}

func receiverName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return receiverName(t.X)
	case *ast.Ident:
		return t.Name
	}
	return ""
}

// Uncovered returns the entry points of sdkSource that instructions does not name, sorted.
// An entry point is named when a code span of the instructions holds it, as "Name", "pkg.Name", "Type.Method", or
// "pkg.Type.Method": prose alone does not count, so the guidance has to show the name the author will write.
func Uncovered(sdkSource fs.FS, instructions string) ([]string, error) {
	entries, err := EntryPoints(sdkSource)
	if err != nil {
		return nil, err
	}
	var spans []string
	for _, m := range codeSpans.FindAllStringSubmatch(instructions, -1) {
		spans = append(spans, m[1])
	}
	var missing []string
	for _, entry := range entries {
		if !named(spans, entry) {
			missing = append(missing, entry)
		}
	}
	return missing, nil
}

var codeSpans = regexp.MustCompile("`([^`\n]+)`")

// named reports whether some span holds entry, or entry without its package, as whole identifiers.
func named(spans []string, entry string) bool {
	_, short, _ := strings.Cut(entry, ".")
	for _, span := range spans {
		if hasIdentifier(span, entry) || hasIdentifier(span, short) {
			return true
		}
	}
	return false
}

// hasIdentifier reports whether span holds name, which may contain dots, as a whole identifier.
// A match preceded by '.' counts only when that qualifier is a component of name.
func hasIdentifier(span, name string) bool {
	for from := 0; ; {
		i := strings.Index(span[from:], name)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(name)
		if (start == 0 || !isIdent(span[start-1])) && (end == len(span) || !isIdent(span[end])) && !foreignQualifier(span, start, name) {
			return true
		}
		from = start + 1
	}
}

// foreignQualifier reports whether the match is the selector of a dotted name whose qualifier is not part of name.
func foreignQualifier(span string, start int, name string) bool {
	if start == 0 || span[start-1] != '.' {
		return false
	}
	end := start - 1
	begin := end
	for begin > 0 && isIdent(span[begin-1]) {
		begin--
	}
	return !component(name, span[begin:end])
}

func component(name, part string) bool {
	if part == "" {
		return false
	}
	for _, c := range strings.Split(name, ".") {
		if c == part {
			return true
		}
	}
	return false
}

func isIdent(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}
