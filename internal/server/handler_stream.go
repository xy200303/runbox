package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/executor"
	"github.com/xy200303/runbox/sdk/go"
)

type eventWriter struct {
	kind string
	send func(sandbox.Event) error
	tail []byte
}

func (w *eventWriter) Write(p []byte) (int, error) {
	n := len(p)
	if len(w.tail) > 0 {
		p = append(w.tail, p...)
		w.tail = nil
	}
	for i := max(0, len(p)-3); i < len(p); i++ {
		if utf8.RuneStart(p[i]) && !utf8.FullRune(p[i:]) {
			w.tail = append([]byte{}, p[i:]...)
			p = p[:i]
			break
		}
	}
	if len(p) > 0 {
		if err := w.send(sandbox.Event{Type: w.kind, Data: string(p)}); err != nil {
			return 0, err
		}
	}
	return n, nil
}

func eventError(err error) sandbox.Event {
	var api *sandbox.Error
	if !errors.As(err, &api) {
		api = sandbox.Internal("execution failed")
	}
	return sandbox.Event{Type: "error", Error: api}
}

func (s *Server) handleStream(c *gin.Context) {
	id, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	var req sandbox.Command
	if err := s.readJSON(c, 1<<20, &req); err != nil {
		s.fail(c, err)
		return
	}
	if req.TimeoutSeconds < 0 {
		s.fail(c, sandbox.BadRequest("invalid timeout_seconds"))
		return
	}
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	c.Header("Content-Type", "application/x-ndjson")
	c.Header("X-Accel-Buffering", "no")
	var mu sync.Mutex
	enc := json.NewEncoder(c.Writer)
	ctrl := http.NewResponseController(c.Writer)
	send := func(event sandbox.Event) error {
		mu.Lock()
		defer mu.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_ = ctrl.SetWriteDeadline(time.Now().Add(15 * time.Second))
		defer ctrl.SetWriteDeadline(time.Time{})
		err := enc.Encode(event)
		if err == nil {
			err = ctrl.Flush()
		}
		if err != nil {
			cancel()
		}
		return err
	}
	timeout := time.Duration(min(int64(req.TimeoutSeconds), int64(s.cfg.MaxTimeout/time.Second))) * time.Second
	res, err := s.runner.Stream(ctx, id, req.Command, timeout, &eventWriter{kind: "stdout", send: send}, &eventWriter{kind: "stderr", send: send})
	if err != nil {
		_ = send(eventError(err))
		return
	}
	res.Stdout = ""
	_ = send(sandbox.Event{Type: "exit", Result: res})
}

// coder/websocket flushes the 101 response before hijacking. Gin 1.11
// rejects Hijack after WriteHeaderNow, so hand off the underlying connection
// while keeping Gin's response status and accounting intact.
type upgradeWriter struct{ gin.ResponseWriter }

func (w upgradeWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	raw := w.ResponseWriter.(interface{ Unwrap() http.ResponseWriter }).Unwrap()
	return http.NewResponseController(raw).Hijack()
}

func (s *Server) handleTerminal(c *gin.Context) {
	id, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	conn, err := websocket.Accept(upgradeWriter{c.Writer}, c.Request, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(128 << 10)
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	send := func(event sandbox.Event) error {
		write, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		err := wsjson.Write(write, conn, event)
		if err != nil {
			cancel()
		}
		return err
	}
	var start sandbox.Event
	opening, stop := context.WithTimeout(ctx, 10*time.Second)
	err = wsjson.Read(opening, conn, &start)
	stop()
	if err != nil || start.Type != "start" {
		_ = send(eventError(sandbox.BadRequest("expected start message")))
		return
	}
	input := make(chan executor.TerminalInput, 8)
	go func() {
		defer cancel()
		for {
			var msg sandbox.Event
			if wsjson.Read(ctx, conn, &msg) != nil {
				return
			}
			var in executor.TerminalInput
			switch msg.Type {
			case "input":
				in.Data = msg.Data
			case "interrupt":
				in.Data = "\x03"
			case "resize":
				if msg.Rows == 0 || msg.Cols == 0 {
					_ = send(eventError(sandbox.BadRequest("expected positive terminal dimensions")))
					return
				}
				in.Rows, in.Cols = msg.Rows, msg.Cols
			case "close":
				return
			default:
				_ = send(eventError(sandbox.BadRequest("unknown terminal message")))
				return
			}
			select {
			case input <- in:
			case <-ctx.Done():
				return
			}
		}
	}()
	ready := func() error { return send(sandbox.Event{Type: "ready"}) }
	code, err := s.runner.Terminal(ctx, id, start, input, ready, &eventWriter{kind: "output", send: send})
	if err != nil {
		_ = send(eventError(err))
		return
	}
	_ = send(sandbox.Event{Type: "exit", Result: &sandbox.Result{ExitCode: code, Files: []sandbox.Output{}}})
}
