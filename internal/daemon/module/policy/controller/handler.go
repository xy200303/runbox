// Package controller exposes runtime settings, policies, workload monitoring, and audit endpoints.
package controller

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/daemon/middleware"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	clustercontract "github.com/xy200303/runbox/internal/daemon/module/cluster/contract"
	"github.com/xy200303/runbox/internal/daemon/module/policy/contract"
	"github.com/xy200303/runbox/internal/daemon/module/policy/service"
	poolcontract "github.com/xy200303/runbox/internal/daemon/module/pool/contract"
	transfercontract "github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/httpx"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type ByteCounters struct {
	UploadBytes   *atomic.Int64
	DownloadBytes *atomic.Int64
}

type Handler struct {
	cfg        config.Config
	svc        *service.Service
	access     *middleware.Access
	tokens     authcontract.Authenticator
	identities authcontract.IdentityDirectory
	host       transfercontract.WorkspaceHost
	pool       poolcontract.Manager
	cluster    clustercontract.ControlPlane
	counters   ByteCounters
	log        *slog.Logger
}

func New(
	cfg config.Config,
	svc *service.Service,
	access *middleware.Access,
	tokens authcontract.Authenticator,
	identities authcontract.IdentityDirectory,
	host transfercontract.WorkspaceHost,
	pool poolcontract.Manager,
	cluster clustercontract.ControlPlane,
	counters ByteCounters,
	logger *slog.Logger,
) *Handler {
	return &Handler{
		cfg:        cfg,
		svc:        svc,
		access:     access,
		tokens:     tokens,
		identities: identities,
		host:       host,
		pool:       pool,
		cluster:    cluster,
		counters:   counters,
		log:        logger,
	}
}

func (h *Handler) RegisterAdminRoutes(api *gin.RouterGroup) {
	require := h.access.RequireAdmin
	for _, path := range []string{"/policies/default", "/namespaces/:namespace/policy", "/identities/:hash/policy"} {
		api.GET(path, require(""), h.resourcePolicy)
		api.PATCH(path, require(authcontract.Policies), h.resourcePolicy)
	}
	if h.cluster == nil {
		api.GET("/events", require(authcontract.Monitor), h.MonitorEvents)
	}
	api.GET("/overview", require(authcontract.Monitor), h.getOverview)
	api.GET("/namespaces", require(authcontract.Monitor), h.getNamespaces)
	api.GET("/identities", require(authcontract.Monitor), h.getIdentities)
	api.GET("/tasks", require(authcontract.Monitor), h.getTasks)
	api.POST("/tasks/:id/stop", require(authcontract.StopTasks), h.stopTask)
	api.GET("/audit", require(authcontract.AuditRead), h.listAudit)
	api.POST("/settings/preview", require(authcontract.SettingsRead), h.previewCleanup)
	api.GET("/settings", require(authcontract.SettingsRead), h.getSettings)
	api.PATCH("/settings", require(authcontract.Settings), h.updateSettings)
}

func unavailable() error {
	return sandbox.NewError(503, "unavailable", "temporary state is unavailable")
}

type monitorScope []string

func (scope monitorScope) allows(ns string) bool { return scope == nil || slices.Contains(scope, ns) }

func (h *Handler) monitorFilter(c *gin.Context) (monitorScope, bool) {
	values, err := url.ParseQuery(c.Request.URL.RawQuery)
	ns := values["namespace"]
	if err != nil || len(ns) > 1 || len(values["after"]) > 1 || len(values["limit"]) > 1 {
		httpx.Fail(c, h.log, sandbox.BadRequest("invalid or ambiguous query"))
		return nil, false
	}
	for name := range values {
		if name != "namespace" && (c.FullPath() != "/admin/v1/identities" || (name != "limit" && name != "after")) {
			httpx.Fail(c, h.log, sandbox.BadRequest("unsupported filter"))
			return nil, false
		}
	}
	t := middleware.Caller(c)
	if len(ns) == 0 {
		if len(t.Namespaces) == 0 {
			return nil, true
		}
		return t.Namespaces, true
	}
	if ns[0] != "" && !sandbox.ValidNamespace(ns[0]) {
		httpx.Fail(c, h.log, sandbox.BadRequest("invalid namespace"))
		return nil, false
	}
	if !t.Allows(ns[0]) {
		httpx.Fail(c, h.log, sandbox.Forbidden("namespace is outside the granted scope"))
		return nil, false
	}
	return ns, true
}

func (h *Handler) localTasks(allows func(string) bool) []sandbox.TaskInfo {
	tasks := []sandbox.TaskInfo{}
	if h.host != nil {
		tasks = append(tasks, h.host.Tasks(allows)...)
	}
	if h.pool != nil {
		tasks = append(tasks, h.pool.Tasks(context.Background(), allows)...)
	}
	return tasks
}

func (h *Handler) overview(scope monitorScope) sandbox.Overview {
	snapshot, active := h.svc.Admission().Occupancy()
	out := sandbox.Overview{ObservedAt: time.Now().UTC()}
	for _, v := range active {
		if !scope.allows(v.Namespace) {
			continue
		}
		out.Running += v.Running
		out.Queued += v.Queued
		if v.Running > 0 {
			out.ActiveIdentities++
		}
	}
	for _, task := range h.localTasks(scope.allows) {
		if task.Status == "running" {
			out.RunningJobs++
		}
	}
	if scope == nil {
		var poolStats *sandbox.PoolStats
		if h.pool != nil {
			ps := h.pool.Stats()
			poolStats = &ps
		}
		var up, down int64
		if h.counters.UploadBytes != nil {
			up = h.counters.UploadBytes.Load()
		}
		if h.counters.DownloadBytes != nil {
			down = h.counters.DownloadBytes.Load()
		}
		out.Node = &sandbox.NodeResources{
			Gateway:            snapshot.Counters(),
			Volume:             snapshot.Volume(h.cfg.Root),
			Container:          admission.Container(),
			Pool:               poolStats,
			Rejected:           snapshot.Rejected,
			Canceled:           snapshot.Canceled,
			AllocationRejected: snapshot.AllocationRejected,
			UploadBytes:        up,
			DownloadBytes:      down,
		}
	}
	return out
}

func (h *Handler) clusterWorkloads(c *gin.Context, scope monitorScope, kind string) bool {
	if h.cluster == nil {
		return false
	}
	rows, err := h.cluster.Monitor(c.Request.Context(), scope, kind)
	if err != nil {
		httpx.Fail(c, h.log, unavailable())
		return true
	}
	switch kind {
	case "overview":
		httpx.WriteJSON(c, http.StatusOK, rows.Overview)
	case "tasks":
		if rows.Tasks == nil {
			rows.Tasks = []sandbox.TaskInfo{}
		}
		httpx.WriteJSON(c, http.StatusOK, gin.H{"tasks": rows.Tasks, "partial": rows.Overview.Partial})
	case "namespaces":
		if rows.Namespaces == nil {
			rows.Namespaces = []sandbox.NamespaceInfo{}
		}
		httpx.WriteJSON(c, http.StatusOK, gin.H{"namespaces": rows.Namespaces, "partial": rows.Overview.Partial})
	}
	return true
}

func (h *Handler) getOverview(c *gin.Context) {
	scope, ok := h.monitorFilter(c)
	if ok && !h.clusterWorkloads(c, scope, "overview") {
		httpx.WriteJSON(c, http.StatusOK, h.overview(scope))
	}
}

func (h *Handler) StreamSSE(c *gin.Context, event string, sample func() (any, error)) {
	ctx := c.Request.Context()
	c.Header("Content-Type", "text/event-stream")
	c.Header("X-Accel-Buffering", "no")
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	ctrl := http.NewResponseController(c.Writer)
	for {
		if len(c.Request.Header.Values("Authorization")) == 0 {
			if h.access.Session != nil {
				if _, err := h.access.Session(c); err != nil {
					return
				}
			}
		} else if h.tokens != nil {
			if _, err := h.tokens.Resume(middleware.Caller(c).Digest, authcontract.Admin); err != nil {
				return
			}
		}
		value, err := sample()
		if err != nil {
			if !c.Writer.Written() {
				httpx.Fail(c, h.log, unavailable())
			}
			return
		}
		data, err := json.Marshal(value)
		if err != nil {
			return
		}
		_ = ctrl.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_, err = c.Writer.Write(append(append([]byte("event: "+event+"\ndata: "), data...), '\n', '\n'))
		if err != nil || ctrl.Flush() != nil {
			return
		}
		_ = ctrl.SetWriteDeadline(time.Time{})
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (h *Handler) MonitorEvents(c *gin.Context) {
	scope, ok := h.monitorFilter(c)
	if !ok {
		return
	}
	h.StreamSSE(c, "overview", func() (any, error) {
		if h.cluster != nil {
			rows, err := h.cluster.Monitor(c.Request.Context(), scope, "overview")
			return rows.Overview, err
		}
		return h.overview(scope), nil
	})
}

func (h *Handler) getNamespaces(c *gin.Context) {
	scope, ok := h.monitorFilter(c)
	if !ok {
		return
	}
	if h.clusterWorkloads(c, scope, "namespaces") {
		return
	}
	counts, err := h.identities.NamespaceCounts(c.Request.Context(), scope)
	if err != nil {
		httpx.Fail(c, h.log, unavailable())
		return
	}
	_, active := h.svc.Admission().Occupancy()
	byName := map[string]sandbox.NamespaceInfo{}
	for _, row := range counts {
		ns := ""
		if row.Namespace != nil {
			ns = *row.Namespace
		}
		byName[ns] = sandbox.NamespaceInfo{Namespace: ns, Identities: row.Total}
	}
	for _, ac := range active {
		if !scope.allows(ac.Namespace) {
			continue
		}
		info := byName[ac.Namespace]
		info.Namespace = ac.Namespace
		info.Running += ac.Running
		info.Queued += ac.Queued
		if ac.Running > 0 {
			admission.Accumulate(&info.Usage, nil)
		}
		byName[ac.Namespace] = info
	}
	rows := make([]sandbox.NamespaceInfo, 0, len(byName))
	for _, item := range byName {
		rows = append(rows, item)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Namespace < rows[j].Namespace })
	httpx.WriteJSON(c, http.StatusOK, gin.H{"namespaces": rows})
}

func (h *Handler) getIdentities(c *gin.Context) {
	scope, ok := h.monitorFilter(c)
	if !ok {
		return
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "100"))
	after := c.Query("after")
	if err != nil || limit < 1 || limit > 500 || (after != "" && !sandbox.ValidKey(after)) {
		httpx.Fail(c, h.log, sandbox.BadRequest("invalid cursor or page size"))
		return
	}
	if h.cluster != nil {
		page, err := h.cluster.Identities(c.Request.Context(), scope, after, limit)
		if err != nil {
			httpx.Fail(c, h.log, unavailable())
			return
		}
		httpx.WriteJSON(c, http.StatusOK, page)
		return
	}
	rows, err := h.identities.IdentityPage(c.Request.Context(), scope, after, limit+1)
	if err != nil {
		httpx.Fail(c, h.log, unavailable())
		return
	}
	_, active := h.svc.Admission().Occupancy()
	page := sandbox.IdentityPage{Identities: []sandbox.IdentityInfo{}}
	if len(rows) > limit {
		page.Next = rows[limit-1].Key
		rows = rows[:limit]
	}
	for _, row := range rows {
		ns := ""
		if row.Namespace != nil {
			ns = *row.Namespace
		}
		seen := h.identities.LastSeen(row.Key)
		if seen.Before(row.LastSeenAt) {
			seen = row.LastSeenAt
		}
		info := sandbox.IdentityInfo{Namespace: ns, IdentityHash: row.Key, LastSeenAt: seen, CreatedAt: row.CreatedAt}
		if ac, ok := active[row.Key]; ok && ac.Namespace == ns {
			info.Workload = ac.Workload
		}
		page.Identities = append(page.Identities, info)
	}
	httpx.WriteJSON(c, http.StatusOK, page)
}

func (h *Handler) getTasks(c *gin.Context) {
	scope, ok := h.monitorFilter(c)
	if ok && !h.clusterWorkloads(c, scope, "tasks") {
		httpx.WriteJSON(c, http.StatusOK, gin.H{"tasks": h.localTasks(scope.allows)})
	}
}

func (h *Handler) stopTask(c *gin.Context) {
	scope, ok := h.monitorFilter(c)
	if !ok {
		return
	}
	actor := middleware.Caller(c)
	reqID := httpx.RequestID(c)
	var task sandbox.TaskInfo
	var err error
	if h.cluster != nil {
		task, err = h.cluster.StopTask(c.Request.Context(), scope, c.Param("id"), actor.ID, reqID)
	} else {
		if h.host != nil {
			task, err = h.host.StopTask(c.Request.Context(), c.Param("id"), func(ns, _ string) bool { return scope.allows(ns) })
		} else {
			err = sandbox.NotFound("task not found")
		}
		if err != nil && h.pool != nil {
			task, err = h.pool.StopTask(c.Request.Context(), c.Param("id"), func(ns, _ string) bool { return scope.allows(ns) })
		}
		if err == nil {
			ev := contract.AuditEvent{Actor: actor.ID, RequestID: reqID, Action: "task.stop.request", Target: c.Param("id")}
			if task.Namespace != "" {
				ev.Namespaces = []string{task.Namespace}
			}
			_ = h.svc.RecordAudit(c.Request.Context(), ev)
		}
	}
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	httpx.WriteJSON(c, http.StatusOK, task)
}

func (h *Handler) listAudit(c *gin.Context) {
	actor := middleware.Caller(c)
	events, err := h.svc.ListAudit(c.Request.Context(), func(ns []string) bool {
		return actor.IsMaster || actor.Covers(authcontract.Grant{Namespaces: ns})
	})
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	if events == nil {
		events = []contract.AuditEvent{}
	}
	httpx.WriteJSON(c, http.StatusOK, gin.H{"events": events})
}

func (h *Handler) previewCleanup(c *gin.Context) {
	var req struct {
		RetentionSeconds int `json:"retention_seconds"`
	}
	if err := httpx.DecodeStrictJSON(c, 64<<10, &req); err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	if req.RetentionSeconds < 1 || int64(req.RetentionSeconds) > 9223372036 {
		httpx.Fail(c, h.log, sandbox.BadRequest("invalid retention_seconds"))
		return
	}
	if h.cluster != nil {
		result, err := h.cluster.PreviewCleanup(c.Request.Context(), req.RetentionSeconds)
		if err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
		httpx.WriteJSON(c, http.StatusOK, result)
		return
	}
	httpx.WriteJSON(c, http.StatusOK, h.host.PreviewCleanup(req.RetentionSeconds))
}

func (h *Handler) getSettings(c *gin.Context) {
	h.writeSettings(c, h.svc.View())
}

func (h *Handler) updateSettings(c *gin.Context) {
	var patch map[string]*int
	if err := httpx.DecodeStrictJSON(c, 64<<10, &patch); err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	view, err := h.svc.Update(c.Request.Context(), middleware.Caller(c).ID, httpx.RequestID(c), patch)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	if h.cluster != nil {
		h.cluster.NotifyWorkers()
	}
	h.writeSettings(c, view)
}

func (h *Handler) writeSettings(c *gin.Context, view contract.View) {
	httpx.WriteJSON(c, http.StatusOK, struct {
		contract.View
		Volume admission.Volume `json:"volume"`
	}{view, view.Effective.Volume(h.cfg.Root)})
}

func (h *Handler) resourcePolicy(c *gin.Context) {
	actor := middleware.Caller(c)
	if !actor.Has(authcontract.Monitor) && !actor.Has(authcontract.Policies) {
		httpx.Fail(c, h.log, sandbox.Forbidden("policy access required"))
		return
	}
	if c.Request.URL.RawQuery != "" {
		httpx.Fail(c, h.log, sandbox.BadRequest("unexpected policy query"))
		return
	}
	ctx := c.Request.Context()
	t := admission.Scope{Key: c.Param("hash"), Namespace: c.Param("namespace")}
	var err error
	switch {
	case t.Key != "":
		if !sandbox.ValidKey(t.Key) {
			httpx.Fail(c, h.log, sandbox.BadRequest("invalid identity hash"))
			return
		}
		if h.cluster != nil {
			owner, oErr := h.cluster.Owner(ctx, t.Key)
			err = oErr
			t.Namespace = owner.Namespace
		} else {
			row, gErr := h.identities.GetIdentity(ctx, t.Key)
			if errors.Is(gErr, authcontract.ErrIdentityNotFound) {
				err = sandbox.NotFound("identity not found")
			} else {
				err = gErr
			}
			if row.Namespace != nil {
				t.Namespace = *row.Namespace
			}
		}
		if err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
		if !actor.Allows(t.Namespace) {
			httpx.Fail(c, h.log, sandbox.NotFound("identity not found"))
			return
		}
	case t.Namespace != "":
		if !sandbox.ValidNamespace(t.Namespace) {
			httpx.Fail(c, h.log, sandbox.BadRequest("invalid namespace"))
			return
		}
		if !actor.Allows(t.Namespace) {
			httpx.Fail(c, h.log, sandbox.Forbidden("namespace is outside the granted scope"))
			return
		}
	case len(actor.Namespaces) > 0:
		httpx.Fail(c, h.log, sandbox.Forbidden("global policy requires an unrestricted token"))
		return
	}

	var available contract.Capabilities
	var onChanged func(context.Context, admission.Scope) error
	if h.cluster != nil {
		onChanged = h.cluster.InvalidateLeases
	}
	var view sandbox.ResourcePolicy
	if c.Request.Method == http.MethodPatch {
		var patch sandbox.PolicyPatch
		if err := httpx.DecodeStrictJSON(c, 64<<10, &patch); err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
		view, err = h.svc.UpdatePolicy(ctx, t, actor.ID, httpx.RequestID(c), patch, available, onChanged)
		if err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
		if h.cluster != nil {
			h.cluster.NotifyWorkers()
		}
		if h.pool != nil {
			h.pool.PublishPolicy(ctx, t, view.Overrides)
		}
	} else {
		view = h.svc.Admission().Policy(t)
		view.KernelAvailable = available.Kernel
		view.NetworkAvailable = available.Network
	}
	httpx.WriteJSON(c, http.StatusOK, view)
}
