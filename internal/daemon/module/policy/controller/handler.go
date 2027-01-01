// Package controller exposes runtime settings, policies, group-scoped workload monitoring, and audit endpoints.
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
	"strings"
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
	"github.com/xy200303/runbox/internal/shared/monitor"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type ByteCounters struct {
	UploadBytes   *atomic.Int64
	DownloadBytes *atomic.Int64
}

type Handler struct {
	ready      func(context.Context) error
	started    time.Time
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
	logger *slog.Logger, ready func(context.Context) error, started time.Time,
) *Handler {
	return &Handler{
		ready: ready, started: started,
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
	api.GET("/insights", require(authcontract.Monitor), h.getInsights)
	api.GET("/overview", require(authcontract.Monitor), h.getOverview)
	api.GET("/namespaces", require(authcontract.Monitor), h.getNamespaces)
	api.GET("/identities/:hash/files", require(authcontract.Monitor), h.browse)
	api.POST("/identities/:hash/files", require(authcontract.Monitor), h.browse)
	api.POST("/identities/:hash/transfers", require(authcontract.Monitor), h.browse)
	api.GET("/identities/:hash/text", require(authcontract.Monitor), h.browse)
	api.PUT("/identities/:hash/text", require(authcontract.Monitor), h.browse)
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

type monitorFilter struct {
	groups     []string // nil means all groups (superadmin unfiltered)
	namespaces []string // nil means all namespaces
}

func (f monitorFilter) scope() clustercontract.MonitorScope {
	return clustercontract.MonitorScope{Groups: f.groups, Namespaces: f.namespaces}
}

func (f monitorFilter) unrestricted() bool {
	return f.groups == nil && f.namespaces == nil
}

func (f monitorFilter) allowsGroup(grp string) bool {
	if f.groups == nil {
		return true
	}
	if grp == "" {
		grp = authcontract.DefaultGroup
	}
	return slices.Contains(f.groups, grp)
}

func (f monitorFilter) allowsNamespace(ns string) bool {
	return f.namespaces == nil || slices.Contains(f.namespaces, ns)
}

func (f monitorFilter) allows(grp, ns string) bool {
	return f.allowsGroup(grp) && f.allowsNamespace(ns)
}

func (h *Handler) parseMonitorFilter(c *gin.Context, casbinObj string, actions ...string) (monitorFilter, bool) {
	values, err := url.ParseQuery(c.Request.URL.RawQuery)
	grpVals := values["group"]
	nsVals := values["namespace"]
	if err != nil || len(grpVals) > 1 || len(nsVals) > 1 || len(values["after"]) > 1 || len(values["limit"]) > 1 {
		httpx.Fail(c, h.log, sandbox.BadRequest("invalid or ambiguous query"))
		return monitorFilter{}, false
	}
	for name := range values {
		if c.FullPath() == "/admin/v1/insights" && (name == "window" || name == "utc_offset") && len(values[name]) == 1 {
			continue
		}
		if c.FullPath() == "/admin/v1/identities/:hash/text" && name == "path" && len(values[name]) == 1 {
			continue
		}
		if c.Request.Method == http.MethodGet && c.FullPath() == "/admin/v1/identities/:hash/files" && (name == "path" || name == "offset") && len(values[name]) == 1 {
			continue
		}
		if name != "group" && name != "namespace" && (c.FullPath() != "/admin/v1/identities" || (name != "limit" && name != "after")) {
			httpx.Fail(c, h.log, sandbox.BadRequest("unsupported filter"))
			return monitorFilter{}, false
		}
	}

	t := middleware.Caller(c)
	var out monitorFilter
	enforce := func(group string) bool {
		for _, action := range actions {
			if !h.tokens.Enforce(t.ID, group, casbinObj, action) {
				return false
			}
		}
		return true
	}

	if len(grpVals) == 1 && strings.TrimSpace(grpVals[0]) != "" {
		targetGroup := strings.TrimSpace(grpVals[0])
		if !sandbox.ValidNamespace(targetGroup) {
			httpx.Fail(c, h.log, sandbox.BadRequest("invalid group"))
			return monitorFilter{}, false
		}
		if !t.AllowsGroup(targetGroup) || (h.tokens != nil && !t.IsSuperadmin() && !enforce(targetGroup)) {
			httpx.Fail(c, h.log, sandbox.Forbidden("group is outside token permissions"))
			return monitorFilter{}, false
		}
		if h.tokens != nil {
			if _, exists := h.tokens.LookupGroup(targetGroup); !exists {
				httpx.Fail(c, h.log, authcontract.GroupNotFoundError(targetGroup))
				return monitorFilter{}, false
			}
		}
		out.groups = []string{targetGroup}
	} else if !t.IsSuperadmin() {
		if h.tokens != nil {
			all, allowed := h.tokens.AllowedGroups(t)
			if !all {
				filtered := make([]string, 0, len(allowed))
				for _, g := range allowed {
					if enforce(g) {
						filtered = append(filtered, g)
					}
				}
				if len(filtered) == 0 {
					httpx.Fail(c, h.log, sandbox.Forbidden("insufficient group permissions"))
					return monitorFilter{}, false
				}
				out.groups = filtered
			}
		} else {
			out.groups = t.EffectiveGroups()
		}
	}

	if len(nsVals) == 0 {
		if len(t.Namespaces) > 0 {
			out.namespaces = t.Namespaces
		}
	} else {
		if nsVals[0] != "" && !sandbox.ValidNamespace(nsVals[0]) {
			httpx.Fail(c, h.log, sandbox.BadRequest("invalid namespace"))
			return monitorFilter{}, false
		}
		if !t.Allows(nsVals[0]) {
			httpx.Fail(c, h.log, sandbox.Forbidden("namespace is outside the granted scope"))
			return monitorFilter{}, false
		}
		out.namespaces = nsVals
	}
	return out, true
}

func (h *Handler) keyGroup(key string) string {
	if h.identities == nil {
		return authcontract.DefaultGroup
	}
	return h.identities.LookupGroup(key)
}

func (h *Handler) localTasks(f monitorFilter) []sandbox.TaskInfo {
	tasks := []sandbox.TaskInfo{}
	if h.host != nil {
		for _, t := range h.host.TasksScoped(f.allows) {
			if t.Group == "" {
				t.Group = h.keyGroup(t.IdentityHash)
			}
			if f.allows(t.Group, t.Namespace) {
				tasks = append(tasks, t)
			}
		}
	}
	if h.pool != nil {
		for _, t := range h.pool.TasksScoped(context.Background(), f.allows) {
			if t.Group == "" {
				t.Group = h.keyGroup(t.IdentityHash)
			}
			if f.allows(t.Group, t.Namespace) {
				tasks = append(tasks, t)
			}
		}
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].StartedAt.After(tasks[j].StartedAt) })
	return tasks
}

func (h *Handler) overview(ctx context.Context, f monitorFilter, includeNode bool) sandbox.Overview {
	snapshot, active, partial := monitor.Live(ctx, h.svc.Admission(), h.pool)
	out := sandbox.Overview{Partial: partial, ObservedAt: time.Now().UTC()}
	for key, v := range active {
		grp := h.keyGroup(key)
		if !f.allows(grp, v.Namespace) {
			continue
		}
		out.Running += v.Running
		out.Queued += v.Queued
		if v.Running > 0 {
			out.ActiveIdentities++
		}
	}
	for _, task := range h.localTasks(f) {
		if task.Status == "running" {
			out.RunningJobs++
		}
	}
	if includeNode && f.unrestricted() {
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

func (h *Handler) clusterWorkloads(c *gin.Context, f monitorFilter, kind string) bool {
	if h.cluster == nil {
		return false
	}
	rows, err := h.cluster.Monitor(c.Request.Context(), f.scope(), kind)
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
	f, ok := h.parseMonitorFilter(c, authcontract.ObjOverview, authcontract.ActRead)
	if ok && !h.clusterWorkloads(c, f, "overview") {
		tok := middleware.Caller(c)
		httpx.WriteJSON(c, http.StatusOK, h.overview(c.Request.Context(), f, tok.IsSuperadmin()))
	}
}

func (h *Handler) StreamSSE(c *gin.Context, event string, sample func() (any, error)) {
	ctx := c.Request.Context()
	draining := httpx.DrainSignal(ctx)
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
			if _, err := h.tokens.ResumeByID(middleware.Caller(c).ID, authcontract.Admin); err != nil {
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
		if err == nil {
			err = ctrl.Flush()
		}
		_ = ctrl.SetWriteDeadline(time.Time{})
		if err != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-draining:
			return
		case <-t.C:
		}
	}
}

func (h *Handler) MonitorEvents(c *gin.Context) {
	f, ok := h.parseMonitorFilter(c, authcontract.ObjOverview, authcontract.ActRead)
	if !ok {
		return
	}
	tok := middleware.Caller(c)
	h.StreamSSE(c, "overview", func() (any, error) {
		if h.cluster != nil {
			rows, err := h.cluster.Monitor(c.Request.Context(), f.scope(), "overview")
			return rows.Overview, err
		}
		return h.overview(c.Request.Context(), f, tok.IsSuperadmin()), nil
	})
}

func (h *Handler) getNamespaces(c *gin.Context) {
	f, ok := h.parseMonitorFilter(c, authcontract.ObjOverview, authcontract.ActRead)
	if !ok {
		return
	}
	if h.clusterWorkloads(c, f, "namespaces") {
		return
	}
	counts, err := h.identities.NamespaceCountsScoped(c.Request.Context(), f.groups, f.namespaces)
	if err != nil {
		httpx.Fail(c, h.log, unavailable())
		return
	}
	_, active, partial := monitor.Live(c.Request.Context(), h.svc.Admission(), h.pool)
	type groupNS struct {
		group string
		ns    string
	}
	byKey := map[groupNS]sandbox.NamespaceInfo{}
	for _, row := range counts {
		ns := ""
		if row.Namespace != nil {
			ns = *row.Namespace
		}
		grp := row.Group
		if grp == "" {
			grp = authcontract.DefaultGroup
		}
		byKey[groupNS{group: grp, ns: ns}] = sandbox.NamespaceInfo{Group: grp, Namespace: ns, Identities: row.Total}
	}
	for key, ac := range active {
		grp := h.keyGroup(key)
		if !f.allows(grp, ac.Namespace) {
			continue
		}
		gk := groupNS{group: grp, ns: ac.Namespace}
		info := byKey[gk]
		info.Group = grp
		info.Namespace = ac.Namespace
		info.Running += ac.Running
		info.Queued += ac.Queued
		if ac.Running > 0 {
			admission.Accumulate(&info.Usage, nil)
		}
		byKey[gk] = info
	}
	rows := make([]sandbox.NamespaceInfo, 0, len(byKey))
	for _, item := range byKey {
		rows = append(rows, item)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Group != rows[j].Group {
			return rows[i].Group < rows[j].Group
		}
		return rows[i].Namespace < rows[j].Namespace
	})
	httpx.WriteJSON(c, http.StatusOK, gin.H{"namespaces": rows, "partial": partial})
}

func (h *Handler) getIdentities(c *gin.Context) {
	f, ok := h.parseMonitorFilter(c, authcontract.ObjOverview, authcontract.ActRead)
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
		page, err := h.cluster.Identities(c.Request.Context(), f.scope(), after, limit)
		if err != nil {
			httpx.Fail(c, h.log, unavailable())
			return
		}
		httpx.WriteJSON(c, http.StatusOK, page)
		return
	}
	rows, err := h.identities.IdentityPageScoped(c.Request.Context(), f.groups, f.namespaces, after, limit+1)
	if err != nil {
		httpx.Fail(c, h.log, unavailable())
		return
	}
	_, active, partial := monitor.Live(c.Request.Context(), h.svc.Admission(), h.pool)
	page := sandbox.IdentityPage{Partial: partial, Identities: []sandbox.IdentityInfo{}}
	if len(rows) > limit {
		page.Next = rows[limit-1].Key
		rows = rows[:limit]
	}
	for _, row := range rows {
		ns := ""
		if row.Namespace != nil {
			ns = *row.Namespace
		}
		grp := row.Group
		if grp == "" {
			grp = authcontract.DefaultGroup
		}
		seen := h.identities.LastSeen(row.Key)
		if seen.Before(row.LastSeenAt) {
			seen = row.LastSeenAt
		}
		info := sandbox.IdentityInfo{
			Group:        grp,
			Namespace:    ns,
			IdentityHash: row.Key,
			LastSeenAt:   seen,
			CreatedAt:    row.CreatedAt,
		}
		if ac, ok := active[row.Key]; ok && ac.Namespace == ns {
			info.Workload = ac.Workload
		}
		page.Identities = append(page.Identities, info)
	}
	httpx.WriteJSON(c, http.StatusOK, page)
}

func (h *Handler) getTasks(c *gin.Context) {
	f, ok := h.parseMonitorFilter(c, authcontract.ObjTasks, authcontract.ActRead)
	if ok && !h.clusterWorkloads(c, f, "tasks") {
		httpx.WriteJSON(c, http.StatusOK, gin.H{"tasks": h.localTasks(f)})
	}
}

func (h *Handler) stopTask(c *gin.Context) {
	f, ok := h.parseMonitorFilter(c, authcontract.ObjTasks, authcontract.ActStop)
	if !ok {
		return
	}
	actor := middleware.Caller(c)
	reqID := httpx.RequestID(c)
	var task sandbox.TaskInfo
	var err error
	if h.cluster != nil {
		task, err = h.cluster.StopTask(c.Request.Context(), f.scope(), c.Param("id"), actor.ID, reqID)
	} else {
		allowsStop := func(ns, key string) bool {
			return f.allows(h.keyGroup(key), ns)
		}
		if h.host != nil {
			task, err = h.host.StopTask(c.Request.Context(), c.Param("id"), allowsStop)
		} else {
			err = sandbox.NotFound("task not found")
		}
		if err != nil && h.pool != nil {
			task, err = h.pool.StopTask(c.Request.Context(), c.Param("id"), allowsStop)
		}
		if err == nil {
			if task.Group == "" {
				task.Group = h.keyGroup(task.IdentityHash)
			}
			ev := contract.AuditEvent{
				Actor:     actor.ID,
				RequestID: reqID,
				Action:    "task.stop.request",
				Target:    c.Param("id"),
				Group:     task.Group,
			}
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
	f, ok := h.parseMonitorFilter(c, authcontract.ObjAudit, authcontract.ActRead)
	if !ok {
		return
	}
	actor := middleware.Caller(c)
	explicitGroup := strings.TrimSpace(c.Query("group")) != ""
	events, err := h.svc.ListAuditScoped(c.Request.Context(), func(group string, ns []string) bool {
		effGroup := group
		if effGroup == "" && len(ns) > 0 {
			effGroup = authcontract.DefaultGroup
		}
		if explicitGroup && effGroup == "" {
			return false
		}
		if effGroup == "" {
			return actor.IsSuperadmin() && f.namespaces == nil
		}
		if !f.allowsGroup(effGroup) {
			return false
		}
		if f.namespaces != nil {
			if len(ns) == 0 {
				return false
			}
			for _, item := range ns {
				if !f.allowsNamespace(item) {
					return false
				}
			}
		}
		if actor.IsSuperadmin() {
			return true
		}
		if !actor.AllowsGroup(effGroup) {
			return false
		}
		return actor.Covers(authcontract.Grant{Namespaces: ns})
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
	var targetGroup string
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
			targetGroup = row.Group
			if row.Namespace != nil {
				t.Namespace = *row.Namespace
			}
		}
		if err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
		if !actor.Allows(t.Namespace) || (targetGroup != "" && !actor.AllowsGroup(targetGroup)) {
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
	case !actor.IsSuperadmin() && len(actor.Namespaces) > 0:
		httpx.Fail(c, h.log, sandbox.Forbidden("global policy requires an unrestricted token"))
		return
	case !actor.IsSuperadmin() && len(actor.Groups) > 0 && !slices.Contains(actor.Groups, authcontract.DomainWildcard):
		if c.Request.Method == http.MethodPatch {
			httpx.Fail(c, h.log, sandbox.Forbidden("global default policy requires superadmin"))
			return
		}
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
