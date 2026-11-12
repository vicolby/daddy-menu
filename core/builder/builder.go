// Package builder turns one module's source in the extension workspace into a Wasm module.
// It owns the toolchain, the hash of a module's inputs, and the content-addressed module cache,
// so callers see only source in and module bytes, or an error safe to show the user, out.
package builder

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

// hashFormat changes whenever the hash inputs or their encoding change, so old cache entries stop matching.
const hashFormat = "daddy-menu module inputs v1"

var wasmMagic = []byte{0x00, 'a', 's', 'm'}

// Module is a built Wasm module and the hash of the inputs it was built from.
type Module struct {
	Wasm []byte
	Hash string
}

// Kind says what a build failure needs from the user.
type Kind int

const (
	// CompileFailed is a module whose source does not compile; the message carries the compiler's file:line diagnostics.
	CompileFailed Kind = iota + 1
	// ToolchainUnavailable is a missing or unsupported TinyGo, Go, or wasm-opt; the message names the required versions.
	ToolchainUnavailable
	// Failed is any other failure, such as an unreadable source directory or an unwritable cache.
	Failed
)

// Error is a build failure whose message is sanitized: it carries no absolute home path and no toolchain noise.
type Error struct {
	Kind    Kind
	Message string
}

func (e *Error) Error() string { return e.Message }

// Builder builds modules into a cache under the runtime state directory.
// It is safe for concurrent use.
type Builder struct {
	cacheDir string

	mu        sync.Mutex
	toolchain *toolchain
}

// New returns a builder whose cache lives in stateDir/cache/modules.
// stateDir is the runtime state directory: ~/.daddy-menu packaged, a dev-local equivalent in source mode.
func New(stateDir string) *Builder {
	return &Builder{cacheDir: filepath.Join(stateDir, "cache", "modules")}
}

// Build returns the Wasm module for the module source in dir, building it only when no module
// with the same inputs is cached.
// A failure is an *Error, except a canceled or expired ctx, which is returned as ctx.Err().
func (b *Builder) Build(ctx context.Context, dir string) (Module, error) {
	m, err := b.build(ctx, dir)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Module{}, ctxErr
		}
		var be *Error
		if !errors.As(err, &be) {
			be = &Error{Kind: Failed, Message: err.Error()}
		}
		return Module{}, &Error{Kind: be.Kind, Message: sanitize(be.Message, dir)}
	}
	return m, nil
}

func (b *Builder) build(ctx context.Context, dir string) (Module, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return Module{}, err
	}
	tc, err := b.resolveToolchain(ctx)
	if err != nil {
		return Module{}, err
	}
	hash, err := inputHash(dir, tc)
	if err != nil {
		return Module{}, err
	}
	path := filepath.Join(b.cacheDir, hash+".wasm")
	if wasm, err := os.ReadFile(path); err == nil && bytes.HasPrefix(wasm, wasmMagic) {
		return Module{Wasm: wasm, Hash: hash}, nil
	}

	if err := os.MkdirAll(b.cacheDir, 0o755); err != nil {
		return Module{}, fmt.Errorf("create module cache: %w", err)
	}
	work, err := os.MkdirTemp(b.cacheDir, ".build-")
	if err != nil {
		return Module{}, fmt.Errorf("create build directory: %w", err)
	}
	defer os.RemoveAll(work)
	out := filepath.Join(work, "module.wasm")
	if err := tc.compile(ctx, dir, out); err != nil {
		return Module{}, err
	}
	wasm, err := os.ReadFile(out)
	if err != nil {
		return Module{}, fmt.Errorf("read built module: %w", err)
	}
	if !bytes.HasPrefix(wasm, wasmMagic) {
		return Module{}, &Error{Kind: CompileFailed, Message: "tinygo build produced output that is not a Wasm module"}
	}
	if err := writeAtomic(path, wasm); err != nil {
		return Module{}, fmt.Errorf("write module cache: %w", err)
	}
	return Module{Wasm: wasm, Hash: hash}, nil
}

// resolveToolchain reuses the last verified toolchain until one of its binaries changes on disk.
func (b *Builder) resolveToolchain(ctx context.Context) (*toolchain, error) {
	paths, err := locateToolchain()
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.toolchain != nil && b.toolchain.paths == paths {
		return b.toolchain, nil
	}
	tc, err := verifyToolchain(ctx, paths)
	if err != nil {
		return nil, err
	}
	b.toolchain = tc
	return tc, nil
}

// inputHash hashes every file under dir, the SDK version, and the toolchain identity.
func inputHash(dir string, tc *toolchain) (string, error) {
	type file struct {
		rel  string
		path string
	}
	var files []file
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if info.IsDir() {
			return fmt.Errorf("module source %s: symlinked directories are not supported", path)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("module source %s: not a regular file", path)
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files = append(files, file{filepath.ToSlash(rel), path})
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("read module source: %w", err)
	}
	if len(files) == 0 {
		return "", fmt.Errorf("module source %s has no files", dir)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })

	h := sha256.New()
	field := func(b []byte) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write(b)
	}
	field([]byte(hashFormat))
	field(fmt.Appendf(nil, "sdk abi %d.%d", abi.ABIMajor, abi.ABIMinor))
	field([]byte(tc.identity))
	for _, f := range files {
		content, err := os.ReadFile(f.path)
		if err != nil {
			return "", fmt.Errorf("read module source: %w", err)
		}
		field([]byte(f.rel))
		field(content)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// writeAtomic makes data appear at path whole or not at all, even across a crash.
func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
