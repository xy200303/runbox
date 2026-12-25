package server

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"os/exec"
	"runtime"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/executor"
	"github.com/xy200303/runbox/sdk/go"
)

func (s *Server) handleHealth(c *gin.Context) {
	writeJSON(c, http.StatusOK, sandbox.Health{
		Status:        "healthy",
		Version:       s.cfg.Version,
		UptimeSeconds: int64(time.Since(s.started).Seconds()),
	})
}

func (s *Server) handleReady(c *gin.Context) {
	if err := s.readiness(c.Request.Context()); err != nil {
		writeJSON(c, http.StatusServiceUnavailable, map[string]string{
			"status":  "not_ready",
			"message": "a required dependency is unavailable",
		})
		return
	}
	writeJSON(c, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) readiness(ctx context.Context) error {
	if s.worker != nil && !s.worker.Ready() {
		return unavailable()
	}
	s.readyMu.Lock()
	defer s.readyMu.Unlock()
	if !s.readyAt.IsZero() && time.Since(s.readyAt) < 2*time.Second {
		return s.readyErr
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if s.runner != nil {
		s.readyErr = s.runner.Ready(ctx)
	} else {
		s.readyErr = s.state.Ping(ctx)
	}
	if s.readyErr == nil && s.cache != nil {
		s.readyErr = s.cache.Ping(ctx)
	}
	if s.readyErr == nil && s.pool != nil {
		s.readyErr = s.pool.Ready()
	}
	s.readyAt = time.Now()
	return s.readyErr
}

func (s *Server) handleMetrics(c *gin.Context) {
	s.metrics.write(c.Writer, s.cfg.Version, time.Since(s.started))
	if s.runner != nil && s.runner.Admission() != nil {
		snap := s.runner.Admission().Snapshot()
		fmt.Fprintf(c.Writer, "# TYPE runbox_gateway_admitted_total counter\nrunbox_gateway_admitted_total %d\n", snap.Admitted)
		fmt.Fprintf(c.Writer, "# TYPE runbox_gateway_rejected_total counter\nrunbox_gateway_rejected_total %d\n", snap.Rejected)
		fmt.Fprintf(c.Writer, "# TYPE runbox_gateway_wait_seconds summary\nrunbox_gateway_wait_seconds_count %d\nrunbox_gateway_wait_seconds_sum %.6f\n", snap.Waited, float64(snap.WaitUS)/1e6)
		fmt.Fprintf(c.Writer, "# TYPE runbox_gateway_queued gauge\nrunbox_gateway_queued %d\n", snap.Queued)
	}
}

func (s *Server) handleCapabilities(c *gin.Context) {
	osName, arch := platform()
	limits := s.cfg.Limits()
	if s.policy != nil {
		limits.RetentionSeconds = int64(s.policy.Admission().Snapshot().RetentionSeconds)
	}
	writeJSON(c, http.StatusOK, sandbox.Capabilities{
		Role:     s.cfg.Role,
		Version:  s.cfg.Version,
		OS:       osName,
		Arch:     arch,
		Limits:   limits,
		Features: s.features,
	})
}

var cachedFeatures = sync.OnceValue(scanFeatures)

func detectFeatures() map[string]bool {
	return maps.Clone(cachedFeatures())
}

func scanFeatures() map[string]bool {
	candidates := map[string][]string{
		"python":      {"python3", "python"},
		"node":        {"node"},
		"npm":         {"npm"},
		"libreoffice": {"soffice", "libreoffice"},
		"pdftotext":   {"pdftotext"},
		"git":         {"git"},
		"rg":          {"rg"},
		"fd":          {"fd", "fdfind"},
		"diff":        {"diff"},
		"grep":        {"grep"},
		"cat":         {"cat"},
		"nl":          {"nl"},
		"sed":         {"sed"},
		"awk":         {"awk"},
		"tee":         {"tee"},
		"patch":       {"patch"},
		"ctags":       {"ctags"},
		"typescript":  {"tsc"},
		"pytest":      {"pytest"},
		"pandoc":      {"pandoc"},
		"xelatex":     {"xelatex"},
		"latexmk":     {"latexmk"},
		"pdflatex":    {"pdflatex"},
	}
	features := make(map[string]bool, len(candidates))
	features["text_api"] = true
	features["jobs"] = true
	for _, language := range []string{"shell", "python", "node"} {
		_, _, err := executor.InterpreterCommand(language)
		features["session_"+language] = err == nil
	}
	features["mcp"] = true
	features["exec_stream"] = true
	features["terminal"] = runtime.GOOS == "linux"
	for feature, binaries := range candidates {
		for _, binary := range binaries {
			if _, err := exec.LookPath(binary); err == nil {
				features[feature] = true
				break
			}
		}
	}
	features["apply_patch"] = features["git"]
	return features
}

func platform() (string, string) { return runtime.GOOS, runtime.GOARCH }
