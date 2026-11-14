// Package registry owns the set of running extensions.
// Start discovers every extension in the workspace, builds and instantiates each view module, renders it once,
// and sends the widget list and each widget's tree through the Sender, so the shell holds a tree for every
// widget before the first click. It hides discovery, the builder, the host, error card generation, and
// root-hash deduplication: callers see Start, Sync, Close, and generic wire messages that never name what a widget is for.
package registry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"unicode/utf8"

	"github.com/vicolby/daddy-menu/core/builder"
	"github.com/vicolby/daddy-menu/core/exthost"
	"github.com/vicolby/daddy-menu/core/seed"
	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// maxParallelBuilds bounds the TinyGo builds one sync runs at once.
const maxParallelBuilds = 4

// Sender carries the registry's output to the shell.
type Sender interface {
	Send(msg any) error
}

// Config configures a Registry.
type Config struct {
	// Workspace is the extension workspace.
	Workspace string
	// StateDir is the runtime state directory, which holds the module and compilation caches.
	StateDir string
	// Out receives wire.WidgetList, wire.WidgetTree, and wire.WidgetRemoved messages.
	Out Sender
	// Log receives each extension's log output and the reasons the registry could not serve a widget.
	// Nil discards them.
	Log io.Writer
}

// Registry is the set of running extensions. It is safe for concurrent use.
type Registry struct {
	cfg       Config
	builder   *builder.Builder
	host      *exthost.Host
	sanitizer sanitizer

	mu      sync.Mutex
	closed  bool
	widgets map[string]*widget
	// ids is the widget list last sent, in built-in column order. It is nil before the first list.
	ids []string
}

// widget is one extension the registry runs.
type widget struct {
	// inst serves the widget; it is nil while the widget shows an error card.
	inst *exthost.Instance
	// module is the build hash of the view module inst runs.
	module string
	// root is the root hash of the tree last sent, valid once sent is set.
	root uint64
	sent bool
}

// outcome is what one widget's render attempt produced.
type outcome struct {
	// inst is the instance that rendered tree, nil for an error card.
	inst   *exthost.Instance
	module string
	tree   []byte
	root   uint64
	// keep is set when the new module failed to build or instantiate and the old instance keeps serving.
	keep bool
}

// Start returns a registry after its launch render: the widget list and every widget's first tree have been sent.
// A widget whose view fails to build, instantiate, or render is sent as an error card, so only a failure of the
// registry itself, a failed send, or a canceled ctx returns an error.
func Start(ctx context.Context, cfg Config) (*Registry, error) {
	host, err := exthost.New(ctx, cfg.StateDir, exthost.Config{})
	if err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	r := &Registry{
		cfg:       cfg,
		builder:   builder.New(cfg.StateDir),
		host:      host,
		sanitizer: newSanitizer(home, cfg.Workspace, resolved(cfg.Workspace), cfg.StateDir, resolved(cfg.StateDir)),
		widgets:   map[string]*widget{},
	}
	if err := r.Sync(ctx); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

func resolved(path string) string {
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	return p
}

// Sync makes the registry match the workspace and sends what differs from the last send.
// A removed extension is reported with wire.WidgetRemoved, a changed widget list with wire.WidgetList,
// and a widget whose tree has the same root hash as the last one sent for it sends nothing.
// A changed view module is built and instantiated beside the old instance, which keeps serving if that fails.
func (r *Registry) Sync(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errors.New("registry: closed")
	}
	ids, err := discover(r.cfg.Workspace)
	if err != nil {
		return err
	}
	for _, id := range slices.Sorted(mapKeys(r.widgets)) {
		if slices.Contains(ids, id) {
			continue
		}
		if w := r.widgets[id]; w.inst != nil {
			w.inst.Close(ctx)
		}
		delete(r.widgets, id)
		if err := r.cfg.Out.Send(wire.WidgetRemoved{ExtensionID: id}); err != nil {
			return err
		}
	}
	if r.ids == nil || !slices.Equal(r.ids, ids) {
		list := make([]wire.WidgetEntry, len(ids))
		for i, id := range ids {
			list[i] = wire.WidgetEntry{ExtensionID: id}
		}
		if err := r.cfg.Out.Send(wire.WidgetList{Widgets: list}); err != nil {
			return err
		}
		r.ids = ids
	}

	// Builds run in parallel, and each tree is sent as soon as it and every tree before it are ready.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make([]chan outcome, len(ids))
	slots := make(chan struct{}, maxParallelBuilds)
	var wg sync.WaitGroup
	defer wg.Wait()
	for i, id := range ids {
		results[i] = make(chan outcome, 1)
		wg.Add(1)
		go func(old *widget) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			results[i] <- r.prepare(ctx, id, old)
		}(r.widgets[id])
	}
	for i, id := range ids {
		o := <-results[i]
		if err := ctx.Err(); err != nil {
			if o.inst != nil {
				o.inst.Close(ctx)
			}
			return err
		}
		w := r.widgets[id]
		if w == nil {
			w = &widget{}
			r.widgets[id] = w
		}
		if o.keep {
			continue
		}
		if w.inst != nil && w.inst != o.inst {
			w.inst.Close(ctx)
		}
		w.inst, w.module = o.inst, o.module
		if w.sent && w.root == o.root {
			continue
		}
		if err := r.cfg.Out.Send(wire.WidgetTree{ExtensionID: id, Tree: o.tree}); err != nil {
			return err
		}
		w.root, w.sent = o.root, true
	}
	return nil
}

func mapKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// prepare builds, instantiates, and renders the widget's view module.
// Whatever goes wrong becomes an error card, except that a failed build or instantiation leaves a serving old instance in place.
func (r *Registry) prepare(ctx context.Context, id string, old *widget) outcome {
	dir := filepath.Join(r.cfg.Workspace, id, "view")
	mod, err := r.builder.Build(ctx, dir)
	if err != nil {
		return r.fail(ctx, id, old, "Build failed", err, true)
	}
	inst := (*exthost.Instance)(nil)
	if old != nil && old.inst != nil && old.module == mod.Hash {
		inst = old.inst
	} else {
		inst, err = r.host.Load(ctx, mod.Wasm, exthost.KindView, exthost.WithLog(r.logExtension(id)))
		if err != nil {
			return r.fail(ctx, id, old, "Could not start", err, true)
		}
	}
	res, err := inst.Call(ctx, exthost.Render, nil)
	if err == nil {
		var tree abi.Tree
		if tree, err = abi.Decode(res.Output); err == nil {
			return outcome{inst: inst, module: mod.Hash, tree: res.Output, root: tree.Nodes[0].Hash}
		}
		err = fmt.Errorf("render returned an invalid view tree: %w", err)
	}
	if inst != old.instance() {
		inst.Close(ctx)
	}
	return r.fail(ctx, id, old, "Render failed", err, false)
}

func (w *widget) instance() *exthost.Instance {
	if w == nil {
		return nil
	}
	return w.inst
}

// fail is the outcome of a widget that cannot be served: the error card carrying the sanitized reason,
// or, when keepOld is set and an instance is serving, nothing to change.
func (r *Registry) fail(ctx context.Context, id string, old *widget, what string, err error, keepOld bool) outcome {
	if ctx.Err() != nil {
		return outcome{}
	}
	reason := r.sanitizer.clean(fmt.Sprintf("%s: %v", what, err))
	if r.cfg.Log != nil {
		fmt.Fprintf(r.cfg.Log, "registry: %s: %s\n", id, reason)
	}
	if keepOld && old.instance() != nil {
		return outcome{keep: true}
	}
	tree, root := errorCard(id, reason)
	return outcome{tree: tree, root: root}
}

func (r *Registry) logExtension(id string) func(exthost.Stream, []byte) {
	if r.cfg.Log == nil {
		return nil
	}
	return func(_ exthost.Stream, p []byte) {
		fmt.Fprintf(r.cfg.Log, "extension %s: %s\n", id, r.sanitizer.clean(string(p)))
	}
}

// Close closes every instance and the host. It is safe to call more than once.
func (r *Registry) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	ctx := context.Background()
	for _, w := range r.widgets {
		if w.inst != nil {
			w.inst.Close(ctx)
		}
	}
	r.host.Close(ctx)
}

// discover returns the ids of the workspace's extensions in built-in column order.
// An extension is a directory with a view/ directory inside; the host-owned SDK is not one.
func discover(workspace string) ([]string, error) {
	entries, err := os.ReadDir(workspace)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read workspace: %w", err)
	}
	ids := []string{}
	for _, e := range entries {
		name := e.Name()
		if name == seed.SDKDir || name[0] == '.' || !utf8.ValidString(name) {
			continue
		}
		if info, err := os.Stat(filepath.Join(workspace, name, "view")); err == nil && info.IsDir() {
			ids = append(ids, name)
		}
	}
	sort.Strings(ids)
	return ids, nil
}
