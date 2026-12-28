// Package fileops performs file operations under the same credentials as commands.
package fileops

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"github.com/xy200303/runbox/internal/shared/workspace"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const (
	Initialize = "initialize"
	Put        = "put"
	Get        = "get"
	ReadText   = "read_text"
	ChangeText = "change_text"
	Browse     = "browse"
	EditorText = "editor_text"
	Manage     = "manage"
	List       = "list"
	Remove     = "remove"
	Archive    = "archive"
	Outputs    = "outputs"
)

type Request struct {
	View       workspace.View
	CreateOnly bool   `json:",omitempty"`
	Group      string `json:"-"`
	Op, Path   string
	Restricted bool
	Paths      []string
	Limit      int64
	MaxFiles   int
	Offset     int
	Query      workspace.TextRange
	Change     workspace.TextChange
	Operation  *sandbox.FileOperation `json:",omitempty"`
	Content    *[]byte                `json:",omitempty"`
}
type Result struct {
	Status        int
	Code, Message string
	Created       bool
	Size          int64
	Modified      time.Time
	Entries       []sandbox.ListEntry
	Directory     sandbox.DirectoryPage
	Page          workspace.TextPage
	Content       []byte `json:",omitempty"`
	Files         []sandbox.Output
	Outcomes      []sandbox.FileOutcome `json:",omitempty"`
}

func failure(err error) Result {
	var typed *sandbox.Error
	switch {
	case errors.As(err, &typed) && typed.Status < 500:
		return Result{Status: typed.Status, Code: typed.Code, Message: typed.Message}
	case errors.Is(err, os.ErrPermission):
		return Result{Status: 403, Code: "forbidden", Message: "workspace permission denied"}
	case errors.Is(err, os.ErrNotExist):
		return Result{Status: 404, Code: "not_found", Message: "path not found"}
	default:
		return Result{Status: 500, Code: "internal", Message: "file operation failed"}
	}
}

// Control messages and binary chunks share one pipe. Only an explicit zero
// length completes a stream, so a truncated request never publishes a file.
func send(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = chunks{w}.Write(data)
	return err
}
func receive(r io.Reader, v any) error {
	var size uint32
	if err := binary.Read(r, binary.BigEndian, &size); err != nil {
		return err
	}
	if size == 0 || size > 32<<20 {
		return errors.New("invalid control message size")
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

type chunks struct{ io.Writer }

func (w chunks) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if err := binary.Write(w.Writer, binary.BigEndian, uint32(len(b))); err != nil {
		return 0, err
	}
	return w.Writer.Write(b)
}
func (w chunks) end() error { return binary.Write(w.Writer, binary.BigEndian, uint32(0)) }

type stream struct {
	r         io.Reader
	remaining uint32
	done      bool
}

func (s *stream) Read(b []byte) (int, error) {
	if s.done {
		return 0, io.EOF
	}
	if s.remaining == 0 {
		if err := binary.Read(s.r, binary.BigEndian, &s.remaining); err != nil {
			return 0, io.ErrUnexpectedEOF
		}
		if s.remaining == 0 {
			s.done = true
			return 0, io.EOF
		}
	}
	n, err := s.r.Read(b[:min(len(b), int(s.remaining))])
	s.remaining -= uint32(n)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}
