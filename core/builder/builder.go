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
	"github.com/vicolby/daddy-menu/core/sanitize"
	"os"
	"path/filepath"
	"sync"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

// hashFormat changes whenever the hash inputs or their encoding change, so old cache entries stop matching.
const hashFormat = "daddy-menu module inputs v4"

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
	// ToolchainUnavailable is a missing or unsupported TinyGo, Go, or wasm-opt; the message names the missing tool and how to install it, or the required versions.
	ToolchainUnavailable
	// Failed is any other failure, such as an unreadable source directory or an unwritable cache.
	Failed
)

// Error is a build failure whose message is sanitized: it carries no absolute home path and no toolchain noise.
type Error struct {
	Kind    Kind
	Message string
}

// Error reports the build failure message.
func (e *Error) Error() string { return e.Message }

// Builder builds modules into a cache under the runtime state directory.
// It is safe for concurrent use.
type Builder struct {
	cacheDir  string
	initErr   error
	toolDirs  []string
	bundleDir string
	sdkDir    string

	mu        sync.Mutex
	toolchain *toolchain
}

// New returns a builder whose cache lives in stateDir/cache/modules.
// stateDir is the runtime state directory: ~/.daddy-menu packaged, a dev-local equivalent in source mode.
func New(stateDir string, opts ...Option) *Builder {
	stateDir, err := filepath.Abs(stateDir)
	b := &Builder{cacheDir: filepath.Join(stateDir, "cache", "modules"), initErr: err, toolDirs: defaultToolDirs, bundleDir: bundledToolchainDir()}
	for _, opt := range opts {
		opt(b)
	}
	return b
}

// Option configures a Builder.
type Option func(*Builder)

// WithBundledToolchain sets the directory of the toolchain shipped in the app bundle, in place of the one beside the running
// executable. An empty dir means no bundled toolchain.
func WithBundledToolchain(dir string) Option {
	return func(b *Builder) { b.bundleDir = dir }
}

// WithSDK sets the directory of the SDK source every module is built against. A module's go.mod names the SDK with a
// replace, as its author or an earlier build wrote it, and the builder ignores where that replace points: the compiler
// is handed a snapshot of dir under the replace's place. So a stale or wrong path in a go.mod never decides which SDK a
// module is built with, and the SDK's content is part of the module's hash. Without WithSDK the replace is honored as
// written, like any other local replacement.
func WithSDK(dir string) Option {
	return func(b *Builder) { b.sdkDir = dir }
}

// WithToolDirs sets the directories searched for TinyGo, Go, and wasm-opt after PATH, in place of the standard
// Homebrew and Go install locations.
func WithToolDirs(dirs ...string) Option {
	return func(b *Builder) { b.toolDirs = dirs }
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
		return Module{}, &Error{Kind: be.Kind, Message: sanitize.NewRelative(dir).Paths(be.Message)}
	}
	return m, nil
}

func (b *Builder) build(ctx context.Context, dir string) (Module, error) {
	if b.initErr != nil {
		return Module{}, b.initErr
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return Module{}, err
	}
	tc, err := b.resolveToolchain(ctx)
	if err != nil {
		return Module{}, err
	}
	if err := os.MkdirAll(b.cacheDir, 0o755); err != nil {
		return Module{}, fmt.Errorf("create module cache: %w", err)
	}
	work, err := os.MkdirTemp(b.cacheDir, ".build-")
	if err != nil {
		return Module{}, fmt.Errorf("create build directory: %w", err)
	}
	defer os.RemoveAll(work)
	inputs, err := snapshotInputs(ctx, dir, filepath.Join(work, "inputs"), b.cacheDir, b.sdkDir)
	if err != nil {
		return Module{}, err
	}
	hash, err := inputHash(inputs, tc)
	if err != nil {
		return Module{}, err
	}
	path := filepath.Join(b.cacheDir, hash+".wasm")
	if wasm, err := os.ReadFile(path); err == nil && bytes.HasPrefix(wasm, wasmMagic) {
		return Module{Wasm: wasm, Hash: hash}, nil
	}
	out := filepath.Join(work, "module.wasm")
	if err := tc.compile(ctx, inputs.dir, out); err != nil {
		var be *Error
		if errors.As(err, &be) {
			return Module{}, &Error{Kind: be.Kind, Message: inputs.originalPaths(be.Message)}
		}
		return Module{}, errors.New(inputs.originalPaths(err.Error()))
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
	paths, err := locateToolchain(b.bundleDir, b.toolDirs)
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

func inputHash(inputs *inputSnapshot, tc *toolchain) (string, error) {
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
	target, err := filepath.Rel(inputs.root, inputs.dir)
	if err != nil {
		return "", err
	}
	field([]byte(filepath.ToSlash(target)))
	err = filepath.WalkDir(inputs.root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(inputs.root, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			field([]byte("directory"))
			field([]byte(filepath.ToSlash(rel)))
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		field([]byte("file"))
		field([]byte(filepath.ToSlash(rel)))
		field(content)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("hash module inputs: %w", err)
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
