package controller

import (
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/daemon/middleware"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/shared/httpx"
	"github.com/xy200303/runbox/internal/shared/monitor"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func (h *Handler) getInsights(c *gin.Context) {
	f, ok := h.parseMonitorFilter(c, authcontract.ObjOverview, authcontract.ActRead)
	if !ok {
		return
	}
	offset, err := strconv.Atoi(c.DefaultQuery("utc_offset", "0"))
	if err != nil || offset < -720 || offset > 840 {
		httpx.Fail(c, h.log, sandbox.BadRequest("invalid UTC offset"))
		return
	}
	now := time.Now().UTC()
	q := monitor.Query{Groups: f.groups, Namespaces: f.namespaces, End: now, Step: time.Hour, Machines: f.unrestricted() && middleware.Caller(c).IsSuperadmin()}
	switch c.DefaultQuery("window", "24h") {
	case "today":
		local := now.In(time.FixedZone("", offset*60))
		q.Start = time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location()).UTC()
	case "1h":
		q.Start = now.Add(-time.Hour)
		q.Step = 5 * time.Minute
	case "24h":
		q.Start = now.Add(-24 * time.Hour)
	default:
		httpx.Fail(c, h.log, sandbox.BadRequest("expected today, 1h or 24h"))
		return
	}
	ctx := c.Request.Context()
	var out sandbox.Insights
	if h.cluster != nil {
		out, err = h.cluster.Insights(ctx, q)
	} else {
		counts, e := h.identities.NamespaceCountsScoped(ctx, f.groups, f.namespaces)
		if e != nil {
			httpx.Fail(c, h.log, unavailable())
			return
		}
		out = q.Collect(ctx, h.host.History(), h.pool, h.svc.Admission().Snapshot().Volume(h.host.WorkspacesDir()))
		for _, r := range counts {
			out.Workspaces += r.Total
		}
	}
	if err != nil {
		httpx.Fail(c, h.log, unavailable())
		return
	}
	out.Version = h.cfg.Version
	out.StartedAt = h.started.UTC()
	out.Ready = h.ready(ctx) == nil
	c.Header("Cache-Control", "no-store")
	httpx.WriteJSON(c, 200, out)
}
