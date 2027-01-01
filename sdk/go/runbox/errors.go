package runbox

import (
	"fmt"
	"net/http"
)

// Error is the typed error returned by Runbox HTTP and cluster calls.
type Error struct {
	Completed   []UploadedFile `json:"completed,omitempty"`
	FailedIndex *int           `json:"failed_index,omitempty"`
	Status      int            `json:"-"`
	Code        string         `json:"code"`
	Message     string         `json:"message"`
	// LogPath, OutputLines and OutputBytes describe the complete output log
	// when a command failed after its output exceeded the inline limit.
	LogPath         string `json:"log_path,omitempty"`
	OutputLines     int64  `json:"output_lines,omitempty"`
	OutputBytes     int64  `json:"output_bytes,omitempty"`
	OutputTruncated bool   `json:"output_truncated,omitempty"`
	LogTruncated    bool   `json:"log_truncated,omitempty"`
}

func (e *Error) Error() string { return e.Message }

// NewError builds a typed error with an HTTP status and stable machine-readable code.
func NewError(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

// Errorf formats a typed error message.
func Errorf(status int, code, format string, args ...any) *Error {
	return NewError(status, code, fmt.Sprintf(format, args...))
}

func BadRequest(message string) *Error {
	return NewError(http.StatusBadRequest, "bad_request", message)
}

func Unauthorized(message string) *Error {
	return NewError(http.StatusUnauthorized, "unauthorized", message)
}

func Forbidden(message string) *Error {
	return NewError(http.StatusForbidden, "forbidden", message)
}

func NotFound(message string) *Error {
	return NewError(http.StatusNotFound, "not_found", message)
}

func Conflict(code, message string) *Error {
	return NewError(http.StatusConflict, code, message)
}

func TooLarge(message string) *Error {
	return NewError(http.StatusRequestEntityTooLarge, "too_large", message)
}

func UnsupportedMediaType(message string) *Error {
	return NewError(http.StatusUnsupportedMediaType, "unsupported_media_type", message)
}

func Internal(message string) *Error {
	return NewError(http.StatusInternalServerError, "internal", message)
}
