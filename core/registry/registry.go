// Package registry owns the set of running extensions.
// It hides discovery, the builder, the host, error card generation, and root-hash deduplication
// behind Start, Sync, Swap, Deliver, Shown, Close, and generic wire messages. Startup integration and shell support
// are described in ARCHITECTURE.md under Data flow and Rendering.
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
	"github.com/vicolby/daddy-menu/core/watcher"
	"github.com/vicolby/daddy-menu/core/wire"
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// maxParallelBuilds bounds the TinyGo builds one sync or swap runs at once.
const maxParallelBuilds = 4

// Sender carries the registry's output to the shell.
type Sender interface {
	Send(msg any) error
}

type UnavailableError struct {
	Err error
}

func (e *UnavailableError) Error() string { return e.Err.Error() }
func (e *UnavailableError) Unwrap() error { return e.Err }

// Config configures a Registry.
type Config struct {
	// BeforeRefresh publishes session membership before widget updates, even when root-hash deduplication sends no tree.
	// An error aborts reconciliation; the callback must not re-enter the registry.
	BeforeRefresh func() error
	// Workspace is the extension workspace.
	Workspace string
	// StateDir is the runtime state directory, which holds the module and compilation caches.
	StateDir string
	// Out receives wire.WidgetList, wire.WidgetTree, wire.WidgetStopped, and wire.WidgetRemoved messages.
	Out Sender
	// Log receives each extension's log output and the reasons the registry could not serve a widget.
	// Nil discards them.
	Log io.Writer
	// Deadlines overrides Wasm entry-point deadlines. Nil keeps the host defaults.
	Deadlines map[string]exthost.Deadline
}

// Registry is the set of running extensions. It is safe for concurrent use.
type Registry struct {
	cfg       Config
	builder   *builder.Builder
	host      *exthost.Host
	sanitizer sanitizer

	// mu guards closed and widgets. A widget's own state is guarded by its mu, which is never taken before this one is
	// released, so a slow call on one widget holds up nothing else.
	syncMu  sync.Mutex
	mu      sync.Mutex
	closed  bool
	widgets map[string]*widget
	// life ends when the registry closes, and ends the invokes still running on its servers; jobs counts their goroutines.
	life   context.Context
	cancel context.CancelFunc
	jobs   sync.WaitGroup
	// tails counts the shown deliveries that follow a widget's first tree, each on its own goroutine.
	tails sync.WaitGroup
	// ids is the widget list last sent, in built-in column order. It is nil before the first list.
	ids []string
	// titles is the card title each extension's own view last rendered, kept after the widget is removed so a change
	// that removed it can still be named. It is guarded by mu.
	titles map[string]string
	// building and touched are guarded by mu. See BeginTurn.
	building bool
	touched  map[string]changed
}

// widget is one extension the registry runs.
type widget struct {
	// mu serializes access to the widget's instance and the fields below.
	mu     sync.Mutex
	swapMu sync.Mutex
	// inst serves the widget; it is nil while the widget shows an error card or is stopped.
	inst *exthost.Instance
	// root is the root hash of the tree last sent, valid once sent is set.
	root uint64
	sent bool
	// first is closed once the widget's first tree or stopped message has been sent.
	// A later sync waits on it, not on mu, so a handler that still holds mu does not hold that sync,
	// and a sync cannot succeed while the widget still owes that first send.
	first chan struct{}
	// stopped is set while the widget's instance is cut off, until its next shown event gives it a fresh one.
	stopped bool
	retired bool
	// failed is the sanitized reason of the error card the widget shows, empty while it has an instance or is stopped.
	failed string
	// turnFailure is set while the widget's current build failure began in a turn, and expanded while its detail is open.
	// Both are cleared once the failure is gone.
	turnFailure, expanded bool
	buildingReply         bool
	// needShown is set until the widget's current instance has been sent the shown event.
	needShown bool
	// tree is the latest rendered tree or host error card, before notices. It is nil while stopped.
	tree []byte
	// viewNotice and serverNotice retain sanitized view-swap and server-build failures across renders, so rendering
	// the serving instance does not erase a failure notice.
	viewNotice, serverNotice string
	// srv is the widget's server module, which has its own lock: an action runs for up to 20 s and never holds mu.
	srv server
}

// outcome is what one widget's render attempt produced.
type outcome struct {
	// inst is the instance that rendered tree, nil for an error card.
	inst *exthost.Instance
	tree []byte
	root uint64
	// stopped is set when the render cut the instance off, so there is no tree.
	stopped bool
	// reason is the sanitized failure text when inst is nil, whether the outcome is an error card or stopped.
	reason string
}

// Start returns a registry after its launch render: the widget list has been sent, and each widget has been sent
// either its first tree or wire.WidgetStopped. The shown event that follows a first tree is delivered on the widget's
// own queue, not awaited, so a hung handler delays only its own widget; Settle waits for those deliveries.
// A widget whose view fails to build or instantiate, or whose render fails without being cut off, is sent as an error
// card; a render that is cut off is reported with wire.WidgetStopped, so only a failure of the registry itself, a
// failed send, or a canceled ctx returns an error.
func Start(ctx context.Context, cfg Config) (*Registry, error) {
	host, err := exthost.New(ctx, cfg.StateDir, exthost.Config{Deadlines: cfg.Deadlines})
	if err != nil {
		return nil, &UnavailableError{Err: err}
	}
	home, _ := os.UserHomeDir()
	life, cancel := context.WithCancel(context.Background())
	r := &Registry{
		life:      life,
		cancel:    cancel,
		cfg:       cfg,
		builder:   builder.New(cfg.StateDir),
		host:      host,
		sanitizer: newSanitizer(home, cfg.Workspace, resolved(cfg.Workspace), cfg.StateDir, resolved(cfg.StateDir)),
		widgets:   map[string]*widget{},
		titles:    map[string]string{},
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

// Sync makes the registry match the workspace and sends what differs from the last send. It returns once every
// widget's tree for this sync has been sent; the shown event a new widget receives after its first tree is delivered on
// the widget's own queue, so a slow or hung handler delays that widget alone. Settle waits for those deliveries.
// The registry-wide lock is held only to reconcile the widget set, never across a build or an extension call.
// A removed extension is reported with wire.WidgetRemoved, a changed widget list with wire.WidgetList,
// a widget whose instance was cut off with wire.WidgetStopped, and a widget whose tree has the same root hash as the
// last one sent for it sends nothing. A cut-off widget stays stopped through a sync, which does not render it: its next
// shown event runs it on a fresh instance and sends its tree even if it equals the last one.
func (r *Registry) Sync(ctx context.Context) error {
	ids, todo, err := r.begin(ctx)
	if err != nil {
		return err
	}
	return forEach(ctx, ids, todo, func(ctx context.Context, id string, w *widget, slots slots) error {
		if !slots.acquire(ctx) {
			return nil
		}
		held, err := w.lockForSync(ctx)
		if err != nil || !held {
			slots.release()
			return err
		}
		if w.stopped || w.retired {
			w.mu.Unlock()
			slots.release()
			return nil
		}
		o := r.prepare(ctx, id, w)
		slots.release()
		return r.settle(ctx, id, w, o)
	})
}

// lockForSync locks w for one widget of a sync.
// A busy widget whose first tree is already out is skipped: its handler may be hung, and waiting on mu would hold
// the sync. A widget that still owes its first tree is not skipped. This call either sends that tree itself or
// returns only after the call that holds the widget has sent it, without waiting out that call's handler.
func (w *widget) lockForSync(ctx context.Context) (held bool, err error) {
	if w.mu.TryLock() {
		return true, nil
	}
	select {
	case <-w.first:
		return false, nil
	default:
	}
	// hold is unbuffered, so the goroutine keeps mu only when this select receives it.
	hold := make(chan struct{})
	release := make(chan struct{})
	go func() {
		w.mu.Lock()
		select {
		case hold <- struct{}{}:
		case <-release:
			w.mu.Unlock()
		}
	}()
	select {
	case <-hold:
		return true, nil
	case <-w.first:
		close(release)
		return false, nil
	case <-ctx.Done():
		close(release)
		return false, ctx.Err()
	}
}

// noteFirst records that the widget's first tree or stopped message has been sent. w.mu must be held.
func (w *widget) noteFirst() {
	select {
	case <-w.first:
	default:
		close(w.first)
	}
}

// begin is beginSwap without the created set.
func (r *Registry) begin(ctx context.Context) ([]string, []*widget, error) {
	ids, todo, _, err := r.beginSwap(ctx)
	return ids, todo, err
}

// Settle waits until the shown events that Start and Sync handed to the widgets' own queues have been delivered.
func (r *Registry) Settle(ctx context.Context) error {
	r.tails.Wait()
	return nil
}

// slots bounds how many builds run at once.
type slots chan struct{}

// acquire waits for a free slot, and reports false if ctx ended first.
func (s slots) acquire(ctx context.Context) bool {
	select {
	case s <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s slots) release() { <-s }

// forEach runs job for every widget in parallel, sharing maxParallelBuilds slots, and returns the joined errors. The
// first error cancels the context the others run with.
func forEach(ctx context.Context, ids []string, ws []*widget, job func(ctx context.Context, id string, w *widget, slots slots) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan error, len(ws))
	pool := make(slots, maxParallelBuilds)
	var wg sync.WaitGroup
	for i, w := range ws {
		wg.Add(1)
		go func(id string, w *widget) {
			defer wg.Done()
			if err := job(ctx, id, w, pool); err != nil {
				results <- err
				cancel()
			}
		}(ids[i], w)
	}
	wg.Wait()
	close(results)
	var errs []error
	for err := range results {
		errs = append(errs, err)
	}
	return errors.Join(append(errs, ctx.Err())...)
}

// reconcile makes the widget set match the workspace: it closes the widgets whose extension is gone, creates the ones
// for new extensions, and sends the removals and the widget list when they changed. It returns the extension ids in
// built-in column order, their widgets, and the ids that are new. r.syncMu must be held.
func (r *Registry) reconcile(ctx context.Context) (ids []string, todo []*widget, created map[string]bool, err error) {
	ids, err = discover(r.cfg.Workspace)
	if err != nil {
		return nil, nil, nil, &UnavailableError{Err: err}
	}
	if r.cfg.BeforeRefresh != nil {
		if err := r.cfg.BeforeRefresh(); err != nil {
			return nil, nil, nil, err
		}
	}
	created = map[string]bool{}
	r.mu.Lock()
	removed := map[string]*widget{}
	for id, w := range r.widgets {
		if !slices.Contains(ids, id) {
			removed[id] = w
			delete(r.widgets, id)
		}
	}
	todo = make([]*widget, len(ids))
	for i, id := range ids {
		w := r.widgets[id]
		if w == nil {
			w = &widget{needShown: true, first: make(chan struct{})}
			r.widgets[id] = w
			created[id] = true
		}
		todo[i] = w
	}
	r.mu.Unlock()
	for _, w := range removed {
		w.close(ctx)
	}
	for _, id := range slices.Sorted(mapKeys(removed)) {
		if err := r.cfg.Out.Send(wire.WidgetRemoved{ExtensionID: id}); err != nil {
			return nil, nil, nil, err
		}
	}
	if r.ids == nil || !slices.Equal(r.ids, ids) {
		list := make([]wire.WidgetEntry, len(ids))
		for i, id := range ids {
			list[i] = wire.WidgetEntry{ExtensionID: id}
		}
		if err := r.cfg.Out.Send(wire.WidgetList{Widgets: list}); err != nil {
			return nil, nil, nil, err
		}
		r.ids = ids
	}
	return ids, todo, created, nil
}

// settle applies a prepared outcome, with w.mu held, and takes over that lock: it is released once the widget has seen
// shown. The first tree goes out before settle returns; shown runs on the widget's own goroutine with the lock still
// held, so nothing delivered later to this widget can overtake it, and no other widget waits for it.
func (r *Registry) settle(ctx context.Context, id string, w *widget, o outcome) error {
	if err := r.finish(ctx, id, w, o); err != nil {
		w.mu.Unlock()
		return err
	}
	if !w.needShown || w.inst == nil {
		w.mu.Unlock()
		return nil
	}
	r.mu.Lock()
	closed := r.closed
	if !closed {
		r.tails.Add(1)
	}
	r.mu.Unlock()
	if closed {
		w.mu.Unlock()
		return errors.New("registry: closed")
	}
	go func() {
		defer r.tails.Done()
		defer w.mu.Unlock()
		if err := r.deliver(r.life, id, w, abi.Event{Kind: abi.EventShown}); err != nil && r.life.Err() == nil {
			r.logf("registry: %s: shown: %v", id, err)
		}
	}()
	return nil
}

// apply records o as the widget's state and sends what changed.
// While a swap of the widget's view or server module has failed, the tree of the instance still serving carries the
// failure's notice, so a render of that instance does not clear it.
func (r *Registry) apply(id string, w *widget, o outcome) error {
	if w.inst != o.inst {
		w.buildingReply = false
	}
	w.inst, w.tree = o.inst, o.tree
	if o.inst != nil && !o.stopped {
		r.noteTitle(id, o.tree)
	}
	w.failed = ""
	if o.inst == nil {
		w.viewNotice = ""
		if !o.stopped {
			w.failed = o.reason
		}
	}
	if o.stopped {
		w.stopped, w.needShown, w.sent = true, true, false
		if err := r.cfg.Out.Send(wire.WidgetStopped{ExtensionID: id}); err != nil {
			return err
		}
		w.noteFirst()
		return nil
	}
	w.stopped = false
	tree, root := r.present(id, w, o.tree, o.root)
	if w.sent && w.root == root {
		w.noteFirst()
		return nil
	}
	if err := r.cfg.Out.Send(wire.WidgetTree{ExtensionID: id, Tree: tree}); err != nil {
		return err
	}
	w.root, w.sent = root, true
	w.noteFirst()
	return nil
}

// noteTitle remembers the card title of a tree an extension's own view rendered. An error card is the core's tree, not
// a title the widget chose, so callers pass only trees a view rendered.
func (r *Registry) noteTitle(id string, tree []byte) {
	title := cardTitle(tree)
	r.mu.Lock()
	r.titles[id] = title
	r.mu.Unlock()
}

// cardTitle is the title of the first card in an encoded view tree, or "" when it has none.
func cardTitle(tree []byte) string {
	decoded, err := abi.Decode(tree)
	if err != nil {
		return ""
	}
	for _, n := range decoded.Nodes {
		if n.Kind != abi.KindCard {
			continue
		}
		for _, p := range n.Props {
			if p.ID == abi.PropText && p.Type == abi.TypeString {
				return p.Str
			}
		}
		return ""
	}
	return ""
}

// Known snapshots the card titles last rendered by extension views, omitting empty titles and waiting for no build.
// Removed extensions retain cached titles, so the result is not a list of current widgets.
func (r *Registry) Known() map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]string, len(r.titles))
	for id, title := range r.titles {
		if title != "" {
			out[id] = title
		}
	}
	return out
}

// Titles returns the card title each of ids last rendered, leaving out an extension with none. It first makes the
// registry match the workspace, so an extension the agent wrote a moment ago, before the watcher's batch arrived, is
// built and titled, and one it removed is still known by the title it showed. A successful titleless render clears the
// cached title; a failed or canceled refresh retains any title already recorded.
func (r *Registry) Titles(ctx context.Context, ids []string) map[string]string {
	modules := make([]watcher.Module, 0, len(ids))
	for _, id := range ids {
		modules = append(modules, watcher.Module{Extension: id, Kind: watcher.View})
	}
	_ = r.Swap(ctx, modules)
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		if title := r.titles[id]; title != "" {
			out[id] = title
		}
	}
	return out
}

// Deliver sends event to the extension's on_event, renders, and sends the new tree unless it is unchanged.
// Host build-failure detail presses are handled directly. Other input for an unknown extension, an extension that
// shows an error card, or a view that exports no on_event is ignored.
// A view whose instance was cut off ignores input until its next shown event, which runs on a fresh instance.
// A call that cuts the instance off is reported with wire.WidgetStopped.
// Deliveries to one widget are serialized, and a slow widget does not hold up the others.
func (r *Registry) Deliver(ctx context.Context, extensionID string, event abi.Event) error {
	r.mu.Lock()
	closed, w := r.closed, r.widgets[extensionID]
	r.mu.Unlock()
	if closed {
		return errors.New("registry: closed")
	}
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return r.deliver(ctx, extensionID, w, event)
}

// Extensions returns the ids of the widgets the registry runs, sorted.
func (r *Registry) Extensions() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Sorted(mapKeys(r.widgets))
}

// Shown delivers the shown event to every widget as the popover opens, in parallel across widgets, and returns when
// every widget has finished.
func (r *Registry) Shown(ctx context.Context) error {
	ids := r.Extensions()
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = r.Deliver(ctx, id, abi.Event{Kind: abi.EventShown})
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// deliver is Deliver with w.mu held.
func (r *Registry) deliver(ctx context.Context, id string, w *widget, event abi.Event) error {
	if w.retired {
		return nil
	}
	if event.Kind == abi.EventPress && event.Handler == DetailsHandler && w.turnFailure && w.tree != nil {
		return r.toggleDetails(id, w)
	}
	fresh := false
	if w.inst == nil {
		if !w.stopped || event.Kind != abi.EventShown {
			return nil
		}
		inst, failed := r.load(ctx, id)
		if failed != nil {
			return r.finish(ctx, id, w, *failed)
		}
		w.inst, w.stopped, fresh = inst, false, true
	}
	var o outcome
	issuer := w.inst
	res, err := issuer.Call(ctx, exthost.OnEvent, abi.EncodeEvent(event))
	var missing *exthost.NoExportError
	switch {
	case errors.As(err, &missing):
		if !fresh {
			return nil
		}
		o = r.render(ctx, id, w.inst)
	case err != nil:
		o = r.recover(ctx, id, w.inst, "Event failed", err)
	default:
		o = r.render(ctx, id, w.inst)
	}
	if event.Kind == abi.EventShown {
		w.needShown = false
	}
	if err := r.finish(ctx, id, w, o); err != nil {
		return err
	}
	// The invokes are asked for only once the view is known to serve, so a cut-off render runs no server action.
	if w.inst == issuer && len(res.Invokes) > 0 {
		r.dispatch(id, w, issuer, res.Invokes)
	}
	return nil
}

func (r *Registry) finish(ctx context.Context, id string, w *widget, o outcome) error {
	if err := ctx.Err(); err != nil {
		if o.inst != nil {
			o.inst.Close(ctx)
		}
		if w.inst != nil {
			return errors.Join(err, r.apply(id, w, outcome{stopped: true}))
		}
		w.buildingReply = false
		return err
	}
	return r.apply(id, w, o)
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
// A cut-off render is reported as stopped; every other failure becomes an error card.
func (r *Registry) prepare(ctx context.Context, id string, w *widget) outcome {
	inst := w.inst
	if inst == nil {
		var failed *outcome
		if inst, failed = r.load(ctx, id); failed != nil {
			return *failed
		}
	}
	return r.render(ctx, id, inst)
}

// load builds and instantiates the widget's view module. A failure is returned as its error card outcome.
func (r *Registry) load(ctx context.Context, id string) (*exthost.Instance, *outcome) {
	dir := filepath.Join(r.cfg.Workspace, id, "view")
	r.trackBuilds([]watcher.Module{{Extension: id, Kind: watcher.View}})
	mod, err := r.builder.Build(ctx, dir)
	if err != nil {
		o := r.fail(ctx, id, "Build failed", err)
		return nil, &o
	}
	inst, err := r.host.Load(ctx, mod.Wasm, exthost.KindView, exthost.WithLog(r.logExtension(id)))
	if err != nil {
		o := r.fail(ctx, id, "Could not start", err)
		return nil, &o
	}
	return inst, nil
}

// render calls the instance's render.
func (r *Registry) render(ctx context.Context, id string, inst *exthost.Instance) outcome {
	res, err := inst.Call(ctx, exthost.Render, nil)
	if err == nil {
		var tree abi.Tree
		if tree, err = abi.Decode(res.Output); err == nil {
			return outcome{inst: inst, tree: res.Output, root: tree.Nodes[0].Hash}
		}
		err = fmt.Errorf("render returned an invalid view tree: %w", err)
	}
	return r.recover(ctx, id, inst, "Render failed", err)
}

// recover closes inst after a failed call. A cut-off is reported as stopped, and every other failure as an error card.
func (r *Registry) recover(ctx context.Context, id string, inst *exthost.Instance, what string, err error) outcome {
	inst.Close(ctx)
	var cut *exthost.CutOff
	if errors.As(err, &cut) && ctx.Err() == nil {
		reason := r.sanitizer.clean(err.Error())
		if r.cfg.Log != nil {
			fmt.Fprintf(r.cfg.Log, "registry: %s: %s\n", id, reason)
		}
		return outcome{stopped: true, reason: reason}
	}
	return r.fail(ctx, id, what, err)
}

// fail is the outcome of a widget that cannot be served: the error card carrying the sanitized reason.
func (r *Registry) fail(ctx context.Context, id string, what string, err error) outcome {
	if ctx.Err() != nil {
		return outcome{}
	}
	reason := r.sanitizer.clean(fmt.Sprintf("%s: %v", what, err))
	if r.cfg.Log != nil {
		fmt.Fprintf(r.cfg.Log, "registry: %s: %s\n", id, reason)
	}
	tree, root := errorCard(id, reason)
	return outcome{tree: tree, root: root, reason: reason}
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
	r.syncMu.Lock()
	defer r.syncMu.Unlock()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	r.cancel()
	widgets := make([]*widget, 0, len(r.widgets))
	for _, w := range r.widgets {
		widgets = append(widgets, w)
	}
	r.mu.Unlock()
	ctx := context.Background()
	for _, w := range widgets {
		w.close(ctx)
	}
	r.tails.Wait()
	r.host.Close(ctx)
	r.jobs.Wait()
}

func (w *widget) close(ctx context.Context) {
	w.srv.close(ctx)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.retired = true
	if w.inst != nil {
		w.inst.Close(ctx)
		w.inst = nil
	}
}

// discover returns the ids of the widgets to run in built-in column order.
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
	// The managed starter is onboarding for an empty workspace. Keep its source
	// on disk as a template, but run it only while there are no user widgets.
	if len(ids) > 1 {
		ids = slices.DeleteFunc(ids, func(id string) bool { return id == "starter" })
	}
	return ids, nil
}
