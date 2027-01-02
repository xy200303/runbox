// Package controller exposes workspace execution, session, job, terminal, text, and MCP endpoints.
package controller

import (
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/executor/proc"
	"github.com/xy200303/runbox/internal/executor/service"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/caller"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/httpx"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// IdentityResolver extracts the authenticated workspace identity and permissions from a request.
type IdentityResolver func(c *gin.Context) (sandbox.Identity, caller.Permissions, error)

// MetricsHooks optionally notifies a host metrics collector of execution and upload events.
type MetricsHooks struct {
	OnExecStart   func()
	OnExecEnd     func()
	OnExecError   func(reason string)
	OnUploadBytes func(n int64)
}

// Handler binds an execution Service to HTTP, WebSocket, and MCP routes.
type Handler struct {
	cfg         config.Config
	svc         *service.Service
	resolve     IdentityResolver
	log         *slog.Logger
	started     time.Time
	features    map[string]bool
	containerID string
	oneShot     bool
	consumed    *atomic.Bool
	hooks       MetricsHooks
}

type Options struct {
	ContainerID string
	OneShot     bool
	Consumed    *atomic.Bool
	Features    map[string]bool
	Hooks       MetricsHooks
}

func New(cfg config.Config, svc *service.Service, resolve IdentityResolver, opts Options, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	feats := opts.Features
	if feats == nil {
		feats = DetectFeatures()
		if svc != nil {
			feats["gvisor"] = svc.IsGVisor()
		}
		feats["transfers"] = false
		feats["presigned_urls"] = false
	}
	consumed := opts.Consumed
	if consumed == nil {
		consumed = &atomic.Bool{}
	}
	return &Handler{
		cfg:         cfg,
		svc:         svc,
		resolve:     resolve,
		log:         logger,
		started:     time.Now(),
		features:    feats,
		containerID: opts.ContainerID,
		oneShot:     opts.OneShot,
		consumed:    consumed,
		hooks:       opts.Hooks,
	}
}

func (h *Handler) fail(c *gin.Context, err error) {
	httpx.Fail(c, h.log, err)
}

func (h *Handler) failExec(c *gin.Context, err error) {
	if h.hooks.OnExecError != nil {
		reason := "other"
		if apiErr, ok := err.(*sandbox.Error); ok {
			switch apiErr.Code {
			case "timeout":
				reason = "timeout"
			case "busy":
				reason = "busy"
			}
		}
		h.hooks.OnExecError(reason)
	}
	h.fail(c, err)
}

func (h *Handler) readJSON(c *gin.Context, limit int64, dst any) error {
	if c.ContentType() != "application/json" {
		return sandbox.UnsupportedMediaType("expected application/json")
	}
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, min(h.cfg.MaxRequestBytes, limit)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return httpx.BodyError(err, "invalid JSON body")
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		if err == nil {
			return sandbox.BadRequest("expected one JSON value")
		}
		return httpx.BodyError(err, "invalid JSON body")
	}
	return nil
}

func (h *Handler) HandleHealth(c *gin.Context) {
	httpx.WriteJSON(c, http.StatusOK, sandbox.Health{
		Status:        "healthy",
		Version:       h.cfg.Version,
		UptimeSeconds: int64(time.Since(h.started).Seconds()),
	})
}

func (h *Handler) HandleReady(c *gin.Context) {
	if h.svc != nil {
		if err := h.svc.Ready(c.Request.Context()); err != nil {
			httpx.WriteJSON(c, http.StatusServiceUnavailable, map[string]string{
				"status":  "not_ready",
				"message": "a required dependency is unavailable",
			})
			return
		}
	}
	httpx.WriteJSON(c, http.StatusOK, map[string]string{"status": "ready"})
}

func (h *Handler) HandleCapabilities(c *gin.Context) {
	httpx.WriteJSON(c, http.StatusOK, sandbox.Capabilities{
		Role:     h.cfg.Role,
		Version:  h.cfg.Version,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		Limits:   h.cfg.Limits(),
		Features: h.features,
	})
}

func (h *Handler) HandleExecState(c *gin.Context) {
	state := h.svc.ActivitySnapshot()
	state.ContainerID = h.containerID
	state.OneShot = h.oneShot
	state.Consumed = h.consumed.Load()
	httpx.WriteJSON(c, http.StatusOK, state)
}

func (h *Handler) HandleExecEvict(c *gin.Context) {
	var req struct {
		IdentityHash string `json:"identity_hash"`
		UID          int    `json:"uid"`
		Force        bool   `json:"force"`
	}
	if err := httpx.DecodeStrictJSON(c, 64<<10, &req); err != nil {
		h.fail(c, err)
		return
	}
	if err := h.svc.EvictWorkspace(c.Request.Context(), req.IdentityHash, req.UID, req.Force); err != nil {
		h.fail(c, err)
		return
	}
	httpx.WriteJSON(c, http.StatusOK, gin.H{"evicted": true})
}

func (h *Handler) HandleExecTasks(c *gin.Context) {
	nsFilter := c.Query("namespace")
	hasNS := len(c.Request.URL.Query()["namespace"]) > 0
	tasks := h.svc.Tasks(func(ns string) bool {
		if !hasNS {
			return true
		}
		return ns == nsFilter
	})
	if tasks == nil {
		tasks = []sandbox.TaskInfo{}
	}
	httpx.WriteJSON(c, http.StatusOK, gin.H{"tasks": tasks})
}

func (h *Handler) HandleExecStopTask(c *gin.Context) {
	task, err := h.svc.StopTask(c.Request.Context(), c.Param("id"), func(_, _ string) bool {
		return true
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	httpx.WriteJSON(c, http.StatusOK, task)
}

func (h *Handler) HandleExecPolicy(c *gin.Context) {
	var req struct {
		Namespace    string               `json:"namespace"`
		IdentityHash string               `json:"identity_hash"`
		Values       sandbox.PolicyValues `json:"values"`
	}
	if err := httpx.DecodeStrictJSON(c, 256<<10, &req); err != nil {
		h.fail(c, err)
		return
	}
	scope := admission.Scope{Namespace: req.Namespace, Key: req.IdentityHash}
	h.svc.Admission().Publish(scope, req.Values)
	c.Status(http.StatusNoContent)
}

var cachedFeatures = sync.OnceValue(scanFeatures)

func DetectFeatures() map[string]bool {
	return maps.Clone(cachedFeatures())
}

func scanFeatures() map[string]bool {
	candidates := map[string][]string{
		"python":      {"python3", "python"},
		"node":        {"node"},
		"npm":         {"npm"},
		"pnpm":        {"pnpm"},
		"pip":         {"pip3", "pip"},
		"uv":          {"uv"},
		"uvx":         {"uvx"},
		"pixi":        {"pixi"},
		"mise":        {"mise"},
		"ffmpeg":      {"ffmpeg"},
		"ffprobe":     {"ffprobe"},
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
		"lualatex":    {"lualatex"},
		"latexmk":     {"latexmk"},
		"pdflatex":    {"pdflatex"},
		"kpsewhich":   {"kpsewhich"},
		"fc-list":     {"fc-list"},
		"fc-match":    {"fc-match"},
		"typst":       {"typst"},
		"inkscape":    {"inkscape"},
		"convert":     {"convert"},
		"identify":    {"identify"},
		"fc-scan":     {"fc-scan"},
		"pdfinfo":     {"pdfinfo"},
		"pdftoppm":    {"pdftoppm"},
		"pdftocairo":  {"pdftocairo"},
		"cairosvg":    {"cairosvg"},
		"fonttools":   {"fonttools"},
		"pyftsubset":  {"pyftsubset"},
		"imagemagick": {"magick", "identify"},
		"pdffonts":    {"pdffonts"},
	}
	features := make(map[string]bool, len(candidates)+8)
	features["text_api"] = true
	features["token_limits"] = true
	features["jobs"] = true
	for _, language := range []string{"shell", "python", "node"} {
		_, _, err := proc.InterpreterCommand(language)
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
	// Read the full image's build-time import checks. Never import Python
	// modules from a workspace while discovering executor capabilities.
	if runtime.GOOS == "linux" {
		if modules, err := os.ReadFile("/usr/local/lib/runbox/python-documents"); err == nil {
			for _, name := range strings.Fields(string(modules)) {
				switch name {
				case "pymupdf", "pillow", "cairosvg", "fonttools":
					features[name] = true
				}
			}
		}
	}
	features["apply_patch"] = features["git"]
	return features
}

func (h *Handler) HandleMeasurements(c *gin.Context) {
	cursor, err := strconv.ParseUint(c.DefaultQuery("after", "0"), 10, 64)
	if err != nil {
		h.fail(c, sandbox.BadRequest("invalid sequence"))
		return
	}
	httpx.WriteJSON(c, http.StatusOK, h.svc.Measurements(cursor))
}
