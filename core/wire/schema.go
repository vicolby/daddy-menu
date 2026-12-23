// Package wire is the core side of the shell and core wire.
// This file is the only statement of the byte order, the frame maximum, and the message set.
package wire

import "github.com/vicolby/daddy-menu/core/codecgen"

// MaxFrameBytes is the largest legal frame length.
// The length counts the kind and the payload.
// A larger length is a protocol error and is not allocated.
const MaxFrameBytes uint32 = 16 << 20 // 16 MiB

// Frame kinds.
const (
	// KindHello is the frame both processes exchange when the wire opens.
	KindHello uint16 = 1
	// KindVisibility is the shell reporting that the popover became visible or hidden.
	KindVisibility uint16 = 2
	// KindTurnSubmit is the shell sending composer text to start a turn.
	KindTurnSubmit uint16 = 3
	// KindTurnStatus is the core reporting how a submitted turn is going.
	KindTurnStatus uint16 = 4
	// KindTurnResult is the core reporting what an accepted turn changed on disk.
	KindTurnResult uint16 = 5
	// KindKeep is the shell asking to keep a turn's changes.
	KindKeep uint16 = 6
	// KindUndo is the shell asking to undo a turn's changes.
	KindUndo uint16 = 7
	// KindChangeActionResult is the core reporting what happened to a Keep or an Undo.
	KindChangeActionResult uint16 = 8
	// KindWidgetTree is the core sending one widget's current view tree.
	KindWidgetTree uint16 = 9
	// KindWidgetRemoved is the core reporting that a widget is gone.
	KindWidgetRemoved uint16 = 10
	// KindWidgetList is the core sending the widgets in the order the built-in column shows them.
	KindWidgetList uint16 = 11
	// KindWidgetStopped is the core reporting that a widget's running instance was cut off.
	KindWidgetStopped uint16 = 12
	// KindInput is the shell sending a user interaction with a node that takes input.
	KindInput uint16 = 13
	// KindTurnStop is the shell canceling the current turn.
	KindTurnStop uint16 = 14
	// KindSessionChanges is the core reporting the change session's live diff while a turn runs.
	KindSessionChanges uint16 = 15
)

// ProtocolMajor and ProtocolMinor are the protocol version this host speaks.
// A hello carries the peer's version. The codec does not negotiate.
const (
	ProtocolMajor uint16 = 1
	ProtocolMinor uint16 = 0
)

// RoleShell and RoleCore are the hello roles.
const (
	RoleShell uint8 = 1
	RoleCore  uint8 = 2
)

// Hello is the frame both processes exchange when the wire opens.
type Hello struct {
	ProtocolMajor uint16
	ProtocolMinor uint16
	Role          uint8
}

// Kind reports the hello frame kind.
func (Hello) Kind() uint16 { return KindHello }

// Visibility is the shell reporting that the popover became visible or hidden.
// The shell also sends it on every new wire, so a restarted core starts from the truth.
type Visibility struct {
	Visible bool
}

// Kind reports the visibility frame kind.
func (Visibility) Kind() uint16 { return KindVisibility }

// Turn states a TurnStatus reports.
const (
	// TurnAccepted is a turn whose change session began and whose agent is starting.
	TurnAccepted uint8 = 1
	// TurnWorking is the agent reporting activity, with the sanitized activity as detail.
	TurnWorking uint8 = 2
	// TurnRejected is a submit refused because another turn is running or its changes are undecided.
	// No change session began and no result follows.
	TurnRejected uint8 = 3
	// TurnRefused is a submit whose change session refused to begin, with its message as detail.
	// No agent started and no result follows.
	TurnRefused uint8 = 4
)

// Turn outcomes a TurnResult reports.
const (
	// OutcomeChanged is a successful turn that changed the workspace on disk.
	OutcomeChanged uint8 = 1
	// OutcomeChangedNothing is a successful turn that left the workspace as it found it.
	OutcomeChangedNothing uint8 = 2
	// OutcomeFailed is a turn whose agent failed or refused, or whose diff could not be read, with sanitized detail.
	// Partial changes stay listed when the diff is available; see TurnResult for action availability.
	OutcomeFailed uint8 = 3
	// OutcomeStopped is a user-stopped turn; its partial changes remain available to Keep or Undo.
	OutcomeStopped uint8 = 4
)

// Workspace surfaces and change kinds a ChangeEntry reports.
const (
	SurfaceExtension    uint8 = 1
	SurfaceLayout       uint8 = 2
	SurfaceSDK          uint8 = 3
	SurfaceInstructions uint8 = 4
	SurfaceRecipes      uint8 = 5
	SurfaceOther        uint8 = 6

	ChangeCreated uint8 = 1
	ChangeUpdated uint8 = 2
	ChangeRemoved uint8 = 3
)

// Change actions a ChangeActionResult reports.
const (
	ActionKeep uint8 = 1
	ActionUndo uint8 = 2
)

// TurnStop cancels the running turn. It is a no-op when there is none.
type TurnStop struct{}

// Kind reports the stop frame kind.
func (TurnStop) Kind() uint16 { return KindTurnStop }

// TurnSubmit is the shell sending composer text to start a turn.
type TurnSubmit struct {
	Text string
}

// Kind reports the turn submit frame kind.
func (TurnSubmit) Kind() uint16 { return KindTurnSubmit }

// TurnStatus is the core reporting how a submitted turn is going.
// Detail is sanitized text and may be empty.
type TurnStatus struct {
	State  uint8
	Detail string
}

// Kind reports the turn status frame kind.
func (TurnStatus) Kind() uint16 { return KindTurnStatus }

// MaxTitleRunes bounds a ChangeEntry's Title and Before, which the core cuts to that many characters.
const MaxTitleRunes = 60

// ChangeEntry is one workspace surface a turn changed.
// Name is the extension id for SurfaceExtension and the top-level entry name for every other surface.
// In turn results, Title is the display title of the extension's widget as the core last rendered it, one clean line of at most
// MaxTitleRunes characters. It is empty for every other surface and for an extension the core has no title for.
// The shell uses Title for pending and kept changes and for undone creations, falling back to Name.
// Before is the display title the extension's widget showed when the turn began, cleaned the same way, for an extension
// the turn updated or removed. The shell names undone updates and removals by Before, falling back to Name even when
// Title is nonempty. Before is empty for a created extension, for every other surface, and when the core knew no title
// for the widget then.
type ChangeEntry struct {
	Surface uint8
	Name    string
	Title   string
	Kind    uint8
	Before  string
}

// TurnResult is the core reporting what an accepted turn changed, derived from the change session's diff on disk.
// CanKeep and CanUndo are true while the change session is open.
type TurnResult struct {
	Outcome uint8
	Changes []ChangeEntry
	CanKeep bool
	CanUndo bool
	Detail  string
}

// Kind reports the turn result frame kind.
func (TurnResult) Kind() uint16 { return KindTurnResult }

// SessionChanges reports the active change session's live diff before registry refresh, independently of tree deduplication.
// Changes replaces the previous membership list, including when empty. Entries carry no titles; TurnResult supplies them.
type SessionChanges struct {
	Changes []ChangeEntry
}

// Kind reports the session changes frame kind.
func (SessionChanges) Kind() uint16 { return KindSessionChanges }

// Keep is the shell asking to keep a turn's changes.
type Keep struct{}

// Kind reports the keep frame kind.
func (Keep) Kind() uint16 { return KindKeep }

// Undo is the shell asking to undo a turn's changes.
type Undo struct{}

// Kind reports the undo frame kind.
func (Undo) Kind() uint16 { return KindUndo }

// ChangeActionResult is the core reporting what happened to a Keep or an Undo.
// Open is true while the change session can still be kept or undone, so a refused action can be tried again once its
// cause is gone, and false once the session is completed or there never was one.
// Detail is sanitized text and may be empty.
type ChangeActionResult struct {
	Action uint8
	Ok     bool
	Open   bool
	Detail string
}

// Kind reports the change action result frame kind.
func (ChangeActionResult) Kind() uint16 { return KindChangeActionResult }

// WidgetTree is the core sending one widget's current view tree.
// Tree is the encoding of sdk/abi, forwarded as the core received it from the extension or generated for an error card.
type WidgetTree struct {
	ExtensionID string
	Tree        []byte
}

// Kind reports the widget tree frame kind.
func (WidgetTree) Kind() uint16 { return KindWidgetTree }

// WidgetRemoved is the core reporting that a widget is gone, so the shell drops its retained tree.
type WidgetRemoved struct {
	ExtensionID string
}

// Kind reports the widget removed frame kind.
func (WidgetRemoved) Kind() uint16 { return KindWidgetRemoved }

// WidgetEntry is one widget of a WidgetList.
type WidgetEntry struct {
	ExtensionID string
}

// WidgetList is the core sending every widget's extension id in built-in column order.
// It replaces the previous list whole.
type WidgetList struct {
	Widgets []WidgetEntry
}

// Kind reports the widget list frame kind.
func (WidgetList) Kind() uint16 { return KindWidgetList }

// WidgetStopped is the core reporting that a widget's running instance was cut off, so the shell shows its
// stopped responding state until the widget's next tree.
type WidgetStopped struct {
	ExtensionID string
}

// Kind reports the widget stopped frame kind.
func (WidgetStopped) Kind() uint16 { return KindWidgetStopped }

// The Input actions: what the user did to the node.
const (
	// InputPress is a press of a button. Value is empty.
	InputPress uint8 = 0
	// InputText is an edit of a field. Value is the field's whole text.
	InputText uint8 = 1
	// InputChoice is a choice in a select. Value is the chosen option.
	InputChoice uint8 = 2
)

// Input is the shell sending a user interaction with a node that takes input, as the node declared it.
// It names no widget feature: Handler and Payload are the node's handler id and payload, which the core passes to the
// widget's on_event as they came, and Action and Value say what the user did and with what text.
type Input struct {
	ExtensionID string
	Handler     uint32
	Payload     []byte
	Action      uint8
	Value       []byte
}

// Kind reports the input frame kind.
func (Input) Kind() uint16 { return KindInput }

// Schema is the wire contract the generator and the Go codec share.
func Schema() codecgen.Schema {
	return codecgen.Schema{
		Package: "wire",
		// Little is the only statement of the wire byte order.
		Order:         codecgen.Little,
		MaxFrameBytes: MaxFrameBytes,
		Consts: []codecgen.Const{
			{Name: "ProtocolMajor", Type: codecgen.U16, Value: uint64(ProtocolMajor)},
			{Name: "ProtocolMinor", Type: codecgen.U16, Value: uint64(ProtocolMinor)},
			{Name: "RoleShell", Type: codecgen.U8, Value: uint64(RoleShell)},
			{Name: "RoleCore", Type: codecgen.U8, Value: uint64(RoleCore)},
			{Name: "TurnAccepted", Type: codecgen.U8, Value: uint64(TurnAccepted)},
			{Name: "TurnWorking", Type: codecgen.U8, Value: uint64(TurnWorking)},
			{Name: "TurnRejected", Type: codecgen.U8, Value: uint64(TurnRejected)},
			{Name: "TurnRefused", Type: codecgen.U8, Value: uint64(TurnRefused)},
			{Name: "OutcomeChanged", Type: codecgen.U8, Value: uint64(OutcomeChanged)},
			{Name: "OutcomeChangedNothing", Type: codecgen.U8, Value: uint64(OutcomeChangedNothing)},
			{Name: "OutcomeFailed", Type: codecgen.U8, Value: uint64(OutcomeFailed)},
			{Name: "OutcomeStopped", Type: codecgen.U8, Value: uint64(OutcomeStopped)},
			{Name: "SurfaceExtension", Type: codecgen.U8, Value: uint64(SurfaceExtension)},
			{Name: "SurfaceLayout", Type: codecgen.U8, Value: uint64(SurfaceLayout)},
			{Name: "SurfaceSDK", Type: codecgen.U8, Value: uint64(SurfaceSDK)},
			{Name: "SurfaceInstructions", Type: codecgen.U8, Value: uint64(SurfaceInstructions)},
			{Name: "SurfaceRecipes", Type: codecgen.U8, Value: uint64(SurfaceRecipes)},
			{Name: "SurfaceOther", Type: codecgen.U8, Value: uint64(SurfaceOther)},
			{Name: "ChangeCreated", Type: codecgen.U8, Value: uint64(ChangeCreated)},
			{Name: "ChangeUpdated", Type: codecgen.U8, Value: uint64(ChangeUpdated)},
			{Name: "ChangeRemoved", Type: codecgen.U8, Value: uint64(ChangeRemoved)},
			{Name: "ActionKeep", Type: codecgen.U8, Value: uint64(ActionKeep)},
			{Name: "ActionUndo", Type: codecgen.U8, Value: uint64(ActionUndo)},
			{Name: "InputPress", Type: codecgen.U8, Value: uint64(InputPress)},
			{Name: "InputText", Type: codecgen.U8, Value: uint64(InputText)},
			{Name: "InputChoice", Type: codecgen.U8, Value: uint64(InputChoice)},
		},
		Messages: codecgen.Describe(Hello{}, Visibility{}, TurnSubmit{}, TurnStatus{}, TurnResult{}, Keep{}, Undo{}, ChangeActionResult{}, WidgetTree{}, WidgetRemoved{}, WidgetList{}, WidgetStopped{}, Input{}, TurnStop{}, SessionChanges{}),
	}
}
