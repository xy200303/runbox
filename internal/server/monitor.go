package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/sdk/go"
)

// A missing filter means all authorized namespaces. An explicit empty
// namespace selects the single-identity (unscoped) workspaces.
type monitorScope []string

func (scope monitorScope) allows(ns string) bool { return scope == nil || slices.Contains(scope, ns) }

func (s *Server) monitorFilter(c *gin.Context) (monitorScope, bool) {
	values, err := url.ParseQuery(c.Request.URL.RawQuery)
	ns := values["namespace"]
	if err != nil || len(ns) > 1 || len(values["after"]) > 1 || len(values["limit"]) > 1 {
		s.fail(c, sandbox.BadRequest("invalid or ambiguous query"))
		return nil, false
	}
	for name := range values {
		if name != "namespace" && (c.FullPath() != "/admin/v1/identities" || (name != "limit" && name != "after")) {
			s.fail(c, sandbox.BadRequest("unsupported filter"))
			return nil, false
		}
	}
	t := caller(c)
	if len(ns) == 0 {
		if len(t.Namespaces) == 0 {
			return nil, true
		}
		return t.Namespaces, true
	}
	if ns[0] != "" && !sandbox.ValidNamespace(ns[0]) {
		s.fail(c, sandbox.BadRequest("invalid namespace"))
		return nil, false
	}
	if !t.Allows(ns[0]) {
		s.fail(c, sandbox.Forbidden("namespace is outside the granted scope"))
		return nil, false
	}
	return ns, true
}

func (s *Server) overview(scope monitorScope) sandbox.Overview {
	snapshot, active := s.runner.Settings().Admission().Occupancy()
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
	for _, task := range s.localTasks(scope.allows) {
		if task.Status == "running" {
			out.RunningJobs++
		}
	}
	if scope == nil {
		var poolStats *sandbox.PoolStats
		if s.pool != nil {
			ps := s.pool.Stats()
			poolStats = &ps
		}
		out.Node = &sandbox.NodeResources{Gateway: snapshot.Counters(), Volume: snapshot.Volume(s.cfg.Root), Container: resource.Container(),
			Pool:     poolStats,
			Rejected: snapshot.Rejected, Canceled: snapshot.Canceled, AllocationRejected: snapshot.AllocationRejected,
			UploadBytes: s.metrics.uploadBytes.Load(), DownloadBytes: s.metrics.downloadBytes.Load()}
	}
	return out
}

func (s *Server) clusterWorkloads(c *gin.Context, scope monitorScope, kind string) bool {
	if s.controller == nil {
		return false
	}
	rows, err := s.controller.Monitor(c.Request.Context(), scope, kind)
	if err != nil {
		s.fail(c, unavailable())
		return true
	}
	switch kind {
	case "overview":
		writeJSON(c, http.StatusOK, rows.Overview)
	case "tasks":
		writeJSON(c, http.StatusOK, gin.H{"tasks": rows.Tasks, "partial": rows.Overview.Partial})
	case "namespaces":
		writeJSON(c, http.StatusOK, gin.H{"namespaces": rows.Namespaces, "partial": rows.Overview.Partial})
	}
	return true
}

func (s *Server) getOverview(c *gin.Context) {
	scope, ok := s.monitorFilter(c)
	if ok && !s.clusterWorkloads(c, scope, "overview") {
		writeJSON(c, http.StatusOK, s.overview(scope))
	}
}

func (s *Server) monitorEvents(c *gin.Context) {
	scope, ok := s.monitorFilter(c)
	if !ok {
		return
	}
	s.events(c, "overview", func() (any, error) {
		if s.controller != nil {
			rows, err := s.controller.Monitor(c.Request.Context(), scope, "overview")
			return rows.Overview, err
		}
		return s.overview(scope), nil
	})
}

func (s *Server) events(c *gin.Context, event string, sample func() (any, error)) {
	ctx := c.Request.Context()
	c.Header("Content-Type", "text/event-stream")
	c.Header("X-Accel-Buffering", "no")
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	ctrl := http.NewResponseController(c.Writer)
	for {
		if len(c.Request.Header.Values("Authorization")) == 0 {
			if _, _, _, err := s.session(c); err != nil {
				return
			}
		} else if _, err := s.tokens.Resume(caller(c).Digest, auth.Admin); err != nil {
			return
		}
		value, err := sample()
		if err != nil {
			if !c.Writer.Written() {
				s.fail(c, unavailable())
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

func (s *Server) getNamespaces(c *gin.Context) {
	scope, ok := s.monitorFilter(c)
	if !ok {
		return
	}
	if s.clusterWorkloads(c, scope, "namespaces") {
		return
	}
	counts, err := s.runner.State().NamespaceCounts(c.Request.Context(), scope)
	if err != nil {
		s.fail(c, unavailable())
		return
	}
	_, active := s.runner.Settings().Admission().Occupancy()
	byName := map[string]sandbox.NamespaceInfo{}
	for _, row := range counts {
		ns := ""
		if row.Namespace != nil {
			ns = *row.Namespace
		}
		byName[ns] = sandbox.NamespaceInfo{Namespace: ns, Identities: row.Total}
	}
	for key, ac := range active {
		if !scope.allows(ac.Namespace) {
			continue
		}
		info := byName[ac.Namespace]
		info.Namespace = ac.Namespace
		info.Running += ac.Running
		info.Queued += ac.Queued
		if ac.Running > 0 {
			resource.Accumulate(&info.Usage, s.runner.GroupUsage(key))
		}
		byName[ac.Namespace] = info
	}
	rows := make([]sandbox.NamespaceInfo, 0, len(byName))
	for _, item := range byName {
		rows = append(rows, item)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Namespace < rows[j].Namespace })
	writeJSON(c, http.StatusOK, gin.H{"namespaces": rows})
}

func (s *Server) getIdentities(c *gin.Context) {
	scope, ok := s.monitorFilter(c)
	if !ok {
		return
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "100"))
	after := c.Query("after")
	if err != nil || limit < 1 || limit > 500 || (after != "" && !sandbox.ValidKey(after)) {
		s.fail(c, sandbox.BadRequest("invalid cursor or page size"))
		return
	}
	if s.controller != nil {
		page, err := s.controller.Identities(c.Request.Context(), scope, after, limit)
		if err != nil {
			s.fail(c, unavailable())
			return
		}
		writeJSON(c, http.StatusOK, page)
		return
	}
	rows, err := s.runner.State().IdentityPage(c.Request.Context(), scope, after, limit+1)
	if err != nil {
		s.fail(c, unavailable())
		return
	}
	_, active := s.runner.Settings().Admission().Occupancy()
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
		seen := s.runner.LastSeen(row.Key)
		if seen.Before(row.LastSeenAt) {
			seen = row.LastSeenAt
		}
		info := sandbox.IdentityInfo{Namespace: ns, IdentityHash: row.Key, LastSeenAt: seen, CreatedAt: row.CreatedAt}
		if ac, ok := active[row.Key]; ok && ac.Namespace == ns {
			info.Workload = ac.Workload
		}
		page.Identities = append(page.Identities, info)
	}
	writeJSON(c, http.StatusOK, page)
}

func (s *Server) localTasks(allows func(string) bool) []sandbox.TaskInfo {
	tasks := s.runner.Tasks(allows)
	if s.pool != nil {
		tasks = append(tasks, s.pool.Tasks(context.Background(), allows)...)
	}
	return tasks
}

func (s *Server) getTasks(c *gin.Context) {
	scope, ok := s.monitorFilter(c)
	if ok && !s.clusterWorkloads(c, scope, "tasks") {
		writeJSON(c, http.StatusOK, gin.H{"tasks": s.localTasks(scope.allows)})
	}
}

func (s *Server) stopTask(c *gin.Context) {
	scope, ok := s.monitorFilter(c)
	if !ok {
		return
	}
	var task sandbox.TaskInfo
	var err error
	if s.controller != nil {
		task, err = s.controller.StopTask(c.Request.Context(), scope, c.Param("id"), caller(c).ID, requestID(c))
	} else {
		task, err = s.runner.StopTask(c.Request.Context(), c.Param("id"), caller(c).ID, requestID(c), func(ns, _ string) bool { return scope.allows(ns) })
		if err != nil && s.pool != nil {
			task, err = s.pool.StopTask(c.Request.Context(), c.Param("id"), func(ns, _ string) bool { return scope.allows(ns) })
		}
	}
	if err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, http.StatusOK, task)
}
