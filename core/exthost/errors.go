package exthost

import (
	"errors"
	"fmt"
	"time"
)

// ErrClosed is returned for a call on an instance its owner closed.
var ErrClosed = errors.New("exthost: instance is closed")

// Reason says what cut an instance off.
type Reason int

const (
	// ReasonDeadline is a call that passed its hard deadline.
	ReasonDeadline Reason = iota + 1
	// ReasonTrap is a guest fault: a panic, an unreachable instruction, an exit, or output outside the guest's memory.
	ReasonTrap
	// ReasonMemory is a guest that hit the linear memory cap.
	ReasonMemory
	// ReasonCanceled is a call whose caller's context ended while it ran, which leaves the instance in an unknown state.
	ReasonCanceled
)

// String returns the reason's lowercase name.
func (r Reason) String() string {
	switch r {
	case ReasonDeadline:
		return "deadline"
	case ReasonTrap:
		return "trap"
	case ReasonMemory:
		return "memory"
	case ReasonCanceled:
		return "canceled"
	}
	return fmt.Sprintf("reason(%d)", int(r))
}

// CutOff is the error for a call that closed its instance, or that was refused because an earlier call did.
// The instance is closed whenever a call returns one.
type CutOff struct {
	Reason Reason
	// Export is the export of the call this error answers.
	Export string
	// Limit is the hard deadline that passed, for ReasonDeadline.
	Limit time.Duration
	// Dropped is true when the call never ran because the instance was already cut off, whether it was queued behind the culprit or issued afterwards.
	Dropped bool
	// Err is the guest fault, or for a dropped call the CutOff that closed the instance.
	Err error
}

// Error reports which call was cut off and why.
func (c *CutOff) Error() string {
	if c.Dropped {
		return fmt.Sprintf("%s not run: the instance stopped responding earlier (%v)", c.Export, c.Err)
	}
	switch c.Reason {
	case ReasonDeadline:
		return fmt.Sprintf("%s stopped responding: it ran past its %v hard deadline", c.Export, c.Limit)
	case ReasonMemory:
		return fmt.Sprintf("%s stopped responding: it reached the linear memory cap (%v)", c.Export, c.Err)
	case ReasonCanceled:
		return fmt.Sprintf("%s was interrupted: %v", c.Export, c.Err)
	}
	return fmt.Sprintf("%s stopped responding: %v", c.Export, c.Err)
}

// Unwrap returns the guest fault, or for a dropped call the CutOff that closed the instance.
func (c *CutOff) Unwrap() error { return c.Err }

// ABIError is a module refused before instantiation because it does not record an ABI version this core speaks.
type ABIError struct {
	// Recorded is true when exactly one canonical version marker was parsed.
	Recorded     bool
	Major, Minor uint16
	// HostMajor and HostMinor are the ABI this core speaks.
	HostMajor, HostMinor uint16
	Message              string
}

// Error reports the refusal message.
func (e *ABIError) Error() string { return e.Message }

// NoExportError is a call to an export that the module does not have or that is not an entry point of its kind.
type NoExportError struct{ Export string }

// Error reports the export that is not an entry point.
func (e *NoExportError) Error() string {
	return fmt.Sprintf("exthost: %q is not an entry point this module exports", e.Export)
}

// ErrIllegalInvoke is the guest fault of a raw invoke import call made outside on_event.
var ErrIllegalInvoke = errors.New("exthost: invoke called outside on_event")
