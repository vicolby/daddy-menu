package claude

import (
	"fmt"
	"strings"
)

// Kind classifies why a turn did not complete. The zero Kind is a turn that did.
// Each failure's message is written here, never copied from the CLI or the provider,
// so a payload or credential in their output cannot reach the user.
type Kind string

const (
	// KindNotFound is a Claude Code CLI that is not installed or not on the login shell's PATH.
	KindNotFound Kind = "not-found"
	// KindAuth is a CLI that is not signed in or whose credentials were rejected.
	KindAuth Kind = "auth"
	// KindRateLimit is a usage or rate limit.
	KindRateLimit Kind = "rate-limit"
	// KindProvider is any other failure the model provider reported.
	KindProvider Kind = "provider"
	// KindSession is a session id the CLI cannot resume. Run recovers from it once.
	KindSession Kind = "session"
	// KindProtocol is CLI output the adapter cannot read.
	KindProtocol Kind = "protocol"
	// KindExit is a CLI that exited, or reported an error, without finishing the turn.
	KindExit Kind = "exit"
	// KindRefused is a model that declined the request.
	KindRefused Kind = "refused"
	// KindCanceled is a turn stopped through its context.
	KindCanceled Kind = "canceled"
)

const notFoundMessage = "the Claude Code CLI was not found. Install it (https://docs.claude.com/en/docs/claude-code/setup), run \"claude\" once in a terminal to sign in, and make sure \"claude\" is on the PATH of your login shell."

func message(k Kind) string {
	switch k {
	case KindNotFound:
		return notFoundMessage
	case KindAuth:
		return "Claude Code is not signed in, or its credentials were rejected. Run \"claude\" in a terminal to sign in, then try again."
	case KindRateLimit:
		return "Claude Code hit a usage or rate limit. Wait a while and try again."
	case KindProvider:
		return "the model provider reported an error. Try again shortly."
	case KindSession:
		return "Claude Code could not resume the earlier conversation."
	case KindProtocol:
		return "Claude Code produced output the core could not read."
	case KindExit:
		return "Claude Code stopped before finishing."
	case KindRefused:
		return "the model declined the request."
	case KindCanceled:
		return "the turn was canceled"
	}
	return ""
}

// classify maps the CLI's error result to a Kind and its message.
// apiError is the error code of the last assistant message that carried one.
// Only integers and a fixed word from the subtype reach the message.
func classify(res *result, apiError string) (Kind, string) {
	switch {
	case res.Subtype == "error_during_execution" && sessionMissing(res.Errors):
		return KindSession, message(KindSession)
	case apiError == "authentication_failed" || res.APIErrorStatus == 401:
		return KindAuth, message(KindAuth)
	case apiError == "rate_limit" || res.APIErrorStatus == 429:
		return KindRateLimit, message(KindRateLimit)
	case res.APIErrorStatus != 0 || apiError != "":
		msg := message(KindProvider)
		if res.APIErrorStatus != 0 {
			msg = fmt.Sprintf("the model provider reported an error (status %d). Try again shortly.", res.APIErrorStatus)
		}
		return KindProvider, msg
	}
	msg := message(KindExit)
	if s := word(res.Subtype); s != "" {
		msg = fmt.Sprintf("Claude Code stopped before finishing (%s).", s)
	}
	return KindExit, msg
}

func sessionMissing(errs []string) bool {
	for _, e := range errs {
		if strings.Contains(e, "No conversation found") {
			return true
		}
	}
	return false
}

// word returns s when it is a short snake_case identifier, and "" otherwise.
func word(s string) string {
	if s == "" || len(s) > 40 {
		return ""
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && r != '_' {
			return ""
		}
	}
	return s
}
