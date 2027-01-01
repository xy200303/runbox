package controller

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/shared/httpx"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// Runbox never ends a call because it is slow or quiet. Long requests commit
// their status early and keep bytes moving so that client response-header
// timeouts and idle proxies do not cut them off. Write deadlines only bound a
// single write to a stalled reader. Variables allow tests to shorten the
// intervals.
var (
	commitDelay          = 2 * time.Second
	keepAliveInterval    = 10 * time.Second
	streamWriteTimeout   = 15 * time.Second
	terminalWriteTimeout = 10 * time.Second
)

var errStreamClosed = errors.New("event stream closed")

// failureEnvelope reports an error after a 200 status has been committed.
type failureEnvelope struct {
	Error  *sandbox.Error `json:"error"`
	Status int            `json:"status"`
}

// longResponse writes a normal status response when the work finishes within
// commitDelay. Otherwise it commits 200, sends a newline every
// keepAliveInterval and writes the final JSON value (or a failureEnvelope)
// when the work completes. JSON decoders ignore the leading newlines.
type longResponse struct {
	c         *gin.Context
	mu        sync.Mutex
	committed bool
	stop      chan struct{}
	done      chan struct{}
}

func startLongResponse(c *gin.Context) *longResponse {
	r := &longResponse{c: c, stop: make(chan struct{}), done: make(chan struct{})}
	go r.run()
	return r
}

func (r *longResponse) run() {
	defer close(r.done)
	ctrl := http.NewResponseController(r.c.Writer)
	next := time.NewTimer(commitDelay)
	defer next.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-r.c.Request.Context().Done():
			return
		case <-next.C:
		}
		r.mu.Lock()
		if !r.committed {
			r.c.Header("Content-Type", "application/json; charset=utf-8")
			r.c.Header("X-Accel-Buffering", "no")
			r.c.Status(http.StatusOK)
			r.c.Writer.WriteHeaderNow()
			r.committed = true
		}
		_, err := r.c.Writer.Write([]byte{'\n'})
		if err == nil {
			err = ctrl.Flush()
		}
		r.mu.Unlock()
		if err != nil {
			return
		}
		next.Reset(keepAliveInterval)
	}
}

// finish stops the keep-alive loop and writes the outcome exactly once. fail
// records and writes errors; once the status is committed it only records them.
func (r *longResponse) finish(status int, body any, err error, fail func(*gin.Context, error)) {
	close(r.stop)
	<-r.done
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.committed {
		if err != nil {
			fail(r.c, err)
			return
		}
		httpx.WriteJSON(r.c, status, body)
		return
	}
	if err != nil {
		fail(r.c, err)
		apiErr := httpx.APIError(err)
		body = failureEnvelope{Error: apiErr, Status: apiErr.Status}
	}
	_ = json.NewEncoder(r.c.Writer).Encode(body)
	_ = http.NewResponseController(r.c.Writer).Flush()
}

// eventStream commits an NDJSON response immediately and sends a heartbeat
// whenever the command stays silent for keepAliveInterval.
type eventStream struct {
	mu       sync.Mutex
	enc      *json.Encoder
	ctrl     *http.ResponseController
	last     time.Time
	finished bool
	cancel   func()
	stop     chan struct{}
	done     chan struct{}
}

func openEventStream(c *gin.Context, cancel func()) *eventStream {
	c.Header("Content-Type", "application/x-ndjson")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	c.Writer.WriteHeaderNow()
	s := &eventStream{
		enc:    json.NewEncoder(c.Writer),
		ctrl:   http.NewResponseController(c.Writer),
		last:   time.Now(),
		cancel: cancel,
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
	}
	if s.ctrl.Flush() != nil {
		cancel()
	}
	go s.heartbeat(c)
	return s
}

func (s *eventStream) heartbeat(c *gin.Context) {
	defer close(s.done)
	ticker := time.NewTicker(keepAliveInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-c.Request.Context().Done():
			return
		case <-ticker.C:
		}
		s.mu.Lock()
		quiet := time.Since(s.last) >= keepAliveInterval
		s.mu.Unlock()
		if quiet && s.send(sandbox.Event{Type: sandbox.EventHeartbeat}) != nil {
			return
		}
	}
}

// send writes one event. A failed write means the client has gone away, so
// the command is canceled.
func (s *eventStream) send(event sandbox.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finished {
		return errStreamClosed
	}
	return s.write(event)
}

// write encodes one event under a per-write deadline, so a stalled reader
// cannot hold the command open forever.
func (s *eventStream) write(event sandbox.Event) error {
	if s.ctrl.SetWriteDeadline(time.Now().Add(streamWriteTimeout)) == nil {
		defer s.ctrl.SetWriteDeadline(time.Time{})
	}
	err := s.enc.Encode(event)
	if err == nil {
		err = s.ctrl.Flush()
	}
	if err != nil {
		s.cancel()
		return err
	}
	s.last = time.Now()
	return nil
}

// finish writes the terminal event under the same lock as heartbeats, so no
// heartbeat can follow it.
func (s *eventStream) finish(event sandbox.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finished {
		return
	}
	s.finished = true
	_ = s.write(event)
}

func (s *eventStream) close() {
	s.mu.Lock()
	s.finished = true
	s.mu.Unlock()
	close(s.stop)
	<-s.done
}
