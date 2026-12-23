// Package server exposes the Runbox runner over HTTP.
package server

import (
	"crypto/rand"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/infrastructure/cache"
	"github.com/xy200303/runbox/internal/node"
	"github.com/xy200303/runbox/internal/runner"
	"github.com/xy200303/runbox/internal/settings"
	"github.com/xy200303/runbox/internal/store"
	"github.com/xy200303/runbox/sdk/go"
)

// Server binds a runner and configuration to HTTP handlers.
type Server struct {
	cfg         config.Config
	state       *store.Store
	policy      *settings.Service
	controller  *node.Controller
	worker      *node.Worker
	tokens      *auth.Service
	cache       cache.Cache
	transferKey []byte
	runner      *runner.Runner
	log         *slog.Logger
	handler     http.Handler
	started     time.Time
	features    map[string]bool
	metrics     *metrics

	readyMu  sync.Mutex
	readyAt  time.Time
	readyErr error
}

// New builds the HTTP handler. The returned Server is safe for concurrent use.
func New(cfg config.Config, r *runner.Runner, tokens *auth.Service, ephemeral cache.Cache, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	cfg.Token, cfg.AdminToken = "", ""
	cfg.RestoreToken = ""
	cfg.JoinKey, cfg.JoinToken, cfg.DBDSN, cfg.RedisURL = "", "", "", ""
	s := &Server{
		tokens:      tokens,
		cache:       ephemeral,
		transferKey: []byte(rand.Text() + rand.Text()),
		cfg:         cfg,
		runner:      r,
		log:         logger,
		started:     time.Now(),
		features:    detectFeatures(),
		metrics:     &metrics{},
	}

	s.features["transfers"] = !cfg.AllowAnonymous
	s.features["presigned_urls"] = !cfg.AllowAnonymous
	if r != nil {
		s.features["identity_cgroup_v2"] = r.HasGroups()
		s.features["identity_network"] = r.ResourceCapabilities().Network
		s.policy = r.Settings()
		s.state = r.State()
	}
	if cfg.Role == config.Controller {
		s.features = map[string]bool{"routes": true}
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
