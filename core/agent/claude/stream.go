package claude

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"github.com/vicolby/daddy-menu/core/agent"
)

// maxLine bounds one stream line. A longer line, such as a tool result holding a large file, is skipped unread.
const maxLine = 32 << 20

// event is one line of the CLI's stream-json output, with only the fields the adapter reads.
type event struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
	// Error is the error code of a synthetic assistant message, such as authentication_failed.
	Error   string `json:"error"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	result
}

// result is the final line of a turn.
type result struct {
	Subtype        string   `json:"subtype"`
	IsError        bool     `json:"is_error"`
	APIErrorStatus int      `json:"api_error_status"`
	StopReason     string   `json:"stop_reason"`
	Errors         []string `json:"errors"`
}

type block struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Name string `json:"name"`
}

// stream is what one CLI process said.
type stream struct {
	sessionID string
	// apiError is the error code of the last assistant message that carried one.
	apiError string
	result   *result
	// unreadable is set when a line was not a JSON event.
	unreadable bool
}

// read consumes the CLI's stdout, delivering updates until the stream ends or a line cannot be read.
func (s *stream) read(r io.Reader, updates func(agent.Update)) {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, ok, err := readLine(br)
		if ok && len(bytes.TrimSpace(line)) > 0 {
			var ev event
			if json.Unmarshal(line, &ev) != nil || ev.Type == "" {
				s.unreadable = true
				return
			}
			s.handle(ev, updates)
		}
		if err != nil {
			return
		}
	}
}

func (s *stream) handle(ev event, updates func(agent.Update)) {
	if ev.SessionID != "" {
		s.sessionID = ev.SessionID
	}
	switch ev.Type {
	case "assistant":
		if ev.Error != "" {
			s.apiError = ev.Error
			return
		}
		var blocks []block
		if json.Unmarshal(ev.Message.Content, &blocks) != nil {
			return
		}
		for _, b := range blocks {
			switch b.Type {
			case "text":
				if strings.TrimSpace(b.Text) != "" {
					updates(agent.Update{Kind: agent.UpdateText, Text: b.Text})
				}
			case "tool_use":
				updates(agent.Update{Kind: agent.UpdateTool, Text: describe(b.Name)})
			}
		}
	case "result":
		res := ev.result
		s.result = &res
	}
}

// readLine returns the next line. ok is false when the line was longer than maxLine and was skipped.
// err is io.EOF after the last line.
func readLine(r *bufio.Reader) (line []byte, ok bool, err error) {
	ok = true
	for {
		chunk, err := r.ReadSlice('\n')
		if ok && len(line)+len(chunk) > maxLine {
			line, ok = nil, false
		}
		if ok {
			line = append(line, chunk...)
		}
		if err != bufio.ErrBufferFull {
			return line, ok, err
		}
	}
}

func describe(name string) string {
	switch name {
	case "Read":
		return "Reading files"
	case "Write":
		return "Writing files"
	case "Edit", "MultiEdit":
		return "Editing files"
	case "NotebookEdit":
		return "Editing a notebook"
	case "Bash":
		return "Running a command"
	case "Grep", "Glob":
		return "Searching files"
	case "WebFetch":
		return "Fetching a web page"
	case "WebSearch":
		return "Searching the web"
	}
	return "Using a tool"
}
