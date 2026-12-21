// Package server exposes the Runbox runner over HTTP.
package server

import (
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/runner"
	"github.com/xy200303/runbox/sdk/go"
)

// Server binds a runner and configuration to HTTP handlers.
type Server struct {
	cfg      config.Config
	runner   *runner.Runner
	log      *slog.Logger
	handler  http.Handler
	started  time.Time
	features map[string]bool
	metrics  *metrics

	readyMu  sync.Mutex
	readyAt  time.Time
	readyErr error
}

// New builds the HTTP handler. The returned Server is safe for concurrent use.
func New(cfg config.Config, r *runner.Runner, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		cfg:      cfg,
		runner:   r,
		log:      logger,
		started:  time.Now(),
		features: detectFeatures(),
		metrics:  &metrics{},
	}

	s.handler = s.routes()
	return s
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler { return s.handler }

func writeJSON(c *gin.Context, status int, body any) {
	c.JSON(status, body)
}

// Compile-time guard: the runner must keep satisfying the public contract.
var _ sandbox.Backend = (*runner.Runner)(nil)
