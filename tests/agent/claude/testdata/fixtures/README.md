# Claude Code stream fixtures

Each file models the stdout of one `claude -p --output-format stream-json --verbose` process, which the fake `claude` in `../fakeclaude` replays.
Paths and session ids are scrubbed, and init lines omit unrelated fields. The table distinguishes captured output from hand-written fixtures.

| Fixture | Origin |
| --- | --- |
| `success` | Captured from Claude Code 2.1.311: a Write tool call, then text, then a successful result. |
| `resume_missing` | Captured: `--resume` with an id the CLI does not know. Exit status 1. |
| `auth_error` | Captured shape of an invalid credential (synthetic assistant message with `error: authentication_failed`, then an error result), with a fake token added to the provider text. |
| `rate_limit`, `provider_error`, `refusal` | Written by hand from the same shapes: an assistant `error` code and `api_error_status` on the result, and `stop_reason: refusal`. They could not be provoked against a real account. |
| `malformed` | An init line, then a line that is not JSON. |
| `truncated` | An init line, then exit status 3 with no result. |
| `slow` | An init line, then the fake blocks until it is killed. |

When the CLI's output changes, recapture `success`, `resume_missing`, and `auth_error` and keep the hand-written ones in the same shape.
