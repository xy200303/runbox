package server

import (
	"context"
	"net/http"
	"os/exec"
	"runtime"
	"time"

	"github.com/gin-gonic/gin"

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
			"message": err.Error(),
		})
		return
	}
	writeJSON(c, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) readiness(ctx context.Context) error {
	s.readyMu.Lock()
	defer s.readyMu.Unlock()
	if !s.readyAt.IsZero() && time.Since(s.readyAt) < 2*time.Second {
		return s.readyErr
	}
	s.readyErr = s.runner.Ready(ctx)
	s.readyAt = time.Now()
	return s.readyErr
}

func (s *Server) handleMetrics(c *gin.Context) {
	s.metrics.write(c.Writer, s.cfg.Version, time.Since(s.started))
}

func (s *Server) handleCapabilities(c *gin.Context) {
	osName, arch := platform()
	writeJSON(c, http.StatusOK, sandbox.Capabilities{
		Version:  s.cfg.Version,
		OS:       osName,
		Arch:     arch,
		Limits:   s.cfg.Limits(),
		Features: s.features,
	})
}

func detectFeatures() map[string]bool {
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
