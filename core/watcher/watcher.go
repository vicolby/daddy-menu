// Package watcher reports which extension modules changed in the workspace.
// It owns the file event source, the debounce, and the mapping from a changed path to the modules it affects, so a
// consumer sees only batches of modules, one per burst of writes.
package watcher

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/vicolby/daddy-menu/core/builder"
	"github.com/vicolby/daddy-menu/core/seed"
	"golang.org/x/mod/modfile"
)

// Kind is which of an extension's two modules changed.
type Kind uint8

const (
	// View is the extension's view module, built from its view/ directory.
	View Kind = iota + 1
	// Server is the extension's server module, built from its server/ directory.
	Server
)

// String returns the module kind's lowercase name.
func (k Kind) String() string {
	switch k {
	case View:
		return "view"
	case Server:
		return "server"
	}
	return "unknown"
}

// Module names one module of one extension.
type Module struct {
	Extension string
	Kind      Kind
}

const (
	// DefaultDebounce is how long the workspace stays quiet before a batch is reported.
	DefaultDebounce = 150 * time.Millisecond
	// DefaultMaxDelay bounds how long an unbroken stream of writes can postpone a batch.
	DefaultMaxDelay = 2 * time.Second
)

// Config configures Watch. A zero field takes its default.
type Config struct {
	// Debounce is the quiet time after the last event before a batch is reported.
	Debounce time.Duration
	// MaxDelay is the longest a pending batch waits when events keep arriving.
	MaxDelay time.Duration
}

// rawEvent is one file event from the source, with its path absolute.
type rawEvent struct {
	path string
	// isFile is set when the event is known to be about a file rather than a directory.
	isFile bool
	// rescan is set when the source lost events, so any module may have changed.
	rescan bool
}

// source delivers batches of raw file events for one tree.
type source interface {
	events() <-chan []rawEvent
	close()
}

// Watcher reports the modules that change in a workspace.
type Watcher struct {
	root    string
	src     source
	out     chan []Module
	done    chan struct{}
	stopped chan struct{}
	once    sync.Once
	cfg     Config
	seen    map[string]os.FileInfo
}

// Watch starts watching workspace. Writes to a module's files, and the creation or removal of an extension directory,
// are reported through Changes as one batch once the workspace has been quiet for the debounce. The SDK, the
// workspace's own files such as the agent instructions, and anything under a dot-named entry are ignored.
// Events that arrive while the consumer is busy join the next batch, so none is lost and a slow consumer sees fewer,
// larger batches. The watcher stops when ctx ends or Close is called.
func Watch(ctx context.Context, workspace string, cfg Config) (*Watcher, error) {
	if cfg.Debounce <= 0 {
		cfg.Debounce = DefaultDebounce
	}
	if cfg.MaxDelay <= 0 {
		cfg.MaxDelay = DefaultMaxDelay
	}
	// FSEvents reports real paths, so the workspace is resolved before paths are made relative to it.
	root, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return nil, err
	}
	if root, err = filepath.Abs(root); err != nil {
		return nil, err
	}
	src, err := newSource(root)
	if err != nil {
		return nil, err
	}
	w := &Watcher{root: root, src: src, out: make(chan []Module), done: make(chan struct{}), stopped: make(chan struct{}), cfg: cfg}
	// FSEvents can report writes buffered before the stream started. Record the starting filesystem state so those
	// notifications cannot reset widgets loaded from that same state. Start the stream first to cover later writes.
	w.seen = make(map[string]os.FileInfo)
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			// Entries can disappear during the scan; leave those without a baseline.
			return nil
		}
		if path != root && (strings.HasPrefix(entry.Name(), ".") || path == filepath.Join(root, seed.SDKDir)) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if err == nil {
			w.seen[path] = info
		}
		return nil
	})
	go w.run(ctx)
	return w, nil
}

// Changes delivers one sorted batch of changed modules at a time. It is closed when the watcher stops.
// An empty batch requests workspace reconciliation after lost events or a root change.
func (w *Watcher) Changes() <-chan []Module { return w.out }

// Close stops the watcher and returns once it has. It is safe to call more than once.
func (w *Watcher) Close() {
	w.once.Do(func() { close(w.done) })
	<-w.stopped
}

func (w *Watcher) run(ctx context.Context) {
	defer close(w.stopped)
	defer close(w.out)
	defer w.src.close()
	// pending is what arrived since the last quiet period, and batch what that period closed, waiting for the consumer.
	pending := map[Module]struct{}{}
	var batch []Module
	var out chan<- []Module
	var first time.Time
	rescan := false
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.done:
			return
		case events := <-w.src.events():
			for _, e := range events {
				modules := w.modules(e)
				if !e.rescan && (len(modules) == 0 || !w.changed(e.path)) {
					continue
				}
				rescan = rescan || e.rescan
				for _, m := range modules {
					pending[m] = struct{}{}
				}
			}
			if len(pending) == 0 && !rescan {
				continue
			}
			now := time.Now()
			if first.IsZero() {
				first = now
			}
			// Each event pushes the report back by the debounce, but never past MaxDelay after the first one.
			timer.Reset(max(0, min(w.cfg.Debounce, first.Add(w.cfg.MaxDelay).Sub(now))))
		case <-timer.C:
			batch = sorted(merge(batch, pending))
			clear(pending)
			rescan = false
			first = time.Time{}
			out = w.out
		case out <- batch:
			batch, out = nil, nil
		}
	}
}

// changed treats notifications as hints: an unchanged path, including one already absent when Watch started, has
// nothing new to build. Lost-event and root-change notifications bypass this comparison and still reconcile.
func (w *Watcher) changed(path string) bool {
	old := w.seen[path]
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		delete(w.seen, path)
		if old != nil && old.IsDir() {
			for child := range w.seen {
				if strings.HasPrefix(child, path+string(filepath.Separator)) {
					delete(w.seen, child)
				}
			}
		}
		return old != nil
	}
	if err != nil {
		return true
	}
	w.seen[path] = info
	return old == nil || !os.SameFile(old, info) || old.Size() != info.Size() ||
		old.Mode() != info.Mode() || !old.ModTime().Equal(info.ModTime())
}

func merge(batch []Module, pending map[Module]struct{}) map[Module]struct{} {
	all := make(map[Module]struct{}, len(batch)+len(pending))
	for _, m := range batch {
		all[m] = struct{}{}
	}
	for m := range pending {
		all[m] = struct{}{}
	}
	return all
}

func sorted(set map[Module]struct{}) []Module {
	mods := make([]Module, 0, len(set))
	for m := range set {
		mods = append(mods, m)
	}
	slices.SortFunc(mods, func(a, b Module) int {
		if c := strings.Compare(a.Extension, b.Extension); c != 0 {
			return c
		}
		return int(a.Kind) - int(b.Kind)
	})
	return mods
}

// Affected returns the modules a change to entry, a path relative to workspace, affects, as the Watcher would for a write to it.
// It names the modules without waiting for an event.
func Affected(workspace, entry string) []Module {
	w := &Watcher{root: workspace}
	return w.modules(rawEvent{path: filepath.Join(workspace, entry)})
}

// modules maps one file event to the modules it affects.
//
// Anything under <extension>/view is the view module and anything under <extension>/server the server module; any other
// path inside an extension, such as its go.mod or a shared package, feeds both, because a module is built from its
// whole enclosing Go module. A path directly under the workspace names an extension only when it is not known to be a
// file, so the agent instructions beside the extensions never count.
func (w *Watcher) modules(e rawEvent) []Module {
	if e.rescan {
		return w.all()
	}
	rel, err := filepath.Rel(w.root, e.path)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return nil
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if slices.ContainsFunc(parts, func(p string) bool { return strings.HasPrefix(p, ".") }) {
		return nil
	}
	ext := parts[0]
	if ext == seed.SDKDir || (len(parts) == 1 && e.isFile) {
		return nil
	}
	mods := w.dependents(e)
	if len(parts) > 1 {
		switch parts[1] {
		case "view":
			return append(mods, Module{ext, View})
		case "server":
			return append(mods, Module{ext, Server})
		}
	}
	return append(mods, Module{ext, View}, Module{ext, Server})
}

func (w *Watcher) dependents(e rawEvent) []Module {
	var mods []Module
	for _, m := range w.all() {
		dir := filepath.Join(w.root, m.Extension, m.Kind.String())
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			continue
		}
		for {
			manifest := filepath.Join(dir, "go.mod")
			data, err := os.ReadFile(manifest)
			if os.IsNotExist(err) && dir != w.root {
				dir = filepath.Dir(dir)
				continue
			}
			if err != nil {
				break
			}
			mod, err := modfile.Parse(manifest, data, nil)
			if err != nil {
				break
			}
			if vendor, err := builder.VendorMode(dir, mod); err != nil || vendor {
				break
			}
			for _, replacement := range mod.Replace {
				if replacement.New.Version != "" || filepath.IsAbs(replacement.New.Path) {
					continue
				}
				source := filepath.Join(dir, replacement.New.Path)
				rel, err := filepath.Rel(source, e.path)
				affected := err == nil && filepath.IsLocal(rel)
				if !e.isFile {
					rel, err = filepath.Rel(e.path, source)
					affected = affected || err == nil && filepath.IsLocal(rel)
				}
				if affected {
					mods = append(mods, m)
					break
				}
			}
			break
		}
	}
	return mods
}

// all returns both modules of every extension directory now in the workspace.
func (w *Watcher) all() []Module {
	entries, err := os.ReadDir(w.root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var mods []Module
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || name == seed.SDKDir || strings.HasPrefix(name, ".") {
			continue
		}
		mods = append(mods, Module{name, View}, Module{name, Server})
	}
	return mods
}
