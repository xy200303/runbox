package sandbox

import "time"

// Command describes a shell command without attachments.
type Command struct {
	SkipOutputs    bool   `json:"skip_outputs,omitempty"`
	Command        string `json:"command"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

type Job struct {
	ID          string     `json:"id"`
	Status      string     `json:"status"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	ExitCode    *int       `json:"exit_code,omitempty"`
	OutputBytes int64      `json:"output_bytes"`
	Error       string     `json:"error,omitempty"`
}

type JobOutput struct {
	Output       string `json:"output"`
	Offset       int64  `json:"offset"`
	NextOffset   int64  `json:"next_offset"`
	DroppedBytes int64  `json:"dropped_bytes"`
	Status       string `json:"status"`
	Done         bool   `json:"done"`
}

// Event is one NDJSON record or one terminal message.
type Event struct {
	Type           string  `json:"type"`
	Data           string  `json:"data,omitempty"`
	Result         *Result `json:"result,omitempty"`
	Error          *Error  `json:"error,omitempty"`
	Cols           uint16  `json:"cols,omitempty"`
	Rows           uint16  `json:"rows,omitempty"`
	Command        string  `json:"command,omitempty"`
	TimeoutSeconds int     `json:"timeout_seconds,omitempty"`
}

type PatchRequest struct {
	Diff  string `json:"diff"`
	Check bool   `json:"check,omitempty"`
}

type PatchResult struct {
	Applied bool `json:"applied"`
}

type TextRange struct {
	StartLine int `json:"start_line,omitempty"`
	EndLine   int `json:"end_line,omitempty"`
	Offset    int `json:"offset,omitempty"`
	MaxBytes  int `json:"max_bytes,omitempty"`
}

type TextPage struct {
	Content    string `json:"content"`
	StartLine  int    `json:"start_line"`
	EndLine    int    `json:"end_line"`
	TotalLines int    `json:"total_lines"`
	NextByte   int    `json:"next_byte,omitempty"`
}

type Edit struct {
	OldText   string `json:"old_text"`
	NewText   string `json:"new_text"`
	StartLine int    `json:"start_line,omitempty"`
}
