// Package controller exposes managed group files and read-only projections.
package controller

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/xy200303/runbox/internal/daemon/middleware"
	"github.com/xy200303/runbox/internal/daemon/module/assets/service"
	auth "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/shared/httpx"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type Groups interface {
	GetGroup(context.Context, auth.Token, string) (sandbox.GroupInfo, error)
}
type Handler struct {
	Assets *service.Service
	Groups Groups
	Log    *slog.Logger
	Notify func()
}

func (h Handler) Register(api *gin.RouterGroup, a *middleware.Access) {
	routes := api.Group("/groups/:name", a.RequireAdmin(auth.GroupsRead), h.authorize)
	routes.GET("/mounts", h.rules)
	routes.PUT("/mounts", h.mount)
	routes.DELETE("/mounts", h.mount)
	routes.GET("/shared", h.browse)
	routes.POST("/shared", h.manage)
	routes.GET("/shared/text", httpx.SinglePathQuery, h.text)
	routes.PUT("/shared/text", httpx.SinglePathQuery, h.text)
	routes.GET("/shared/file", httpx.SinglePathQuery, h.download)
	routes.PUT("/shared/file", httpx.SinglePathQuery, h.upload)
}

func (h Handler) fail(c *gin.Context, e error) {
	switch {
	case errors.Is(e, fs.ErrNotExist):
		e = sandbox.NotFound("shared entry not found")
	case errors.Is(e, fs.ErrExist):
		e = sandbox.Conflict("exists", "shared entry already exists")
	case errors.Is(e, fs.ErrPermission):
		e = sandbox.Forbidden("cannot access shared entry")
	}
	httpx.Fail(c, h.Log, e)
}
func (h Handler) authorize(c *gin.Context) {
	actor := middleware.Caller(c)
	if !actor.IsSuperadmin() && (actor.Role != sandbox.RoleGroupAdmin || !actor.AllowsGroup(c.Param("name")) || (len(actor.Namespaces) > 0 && !slices.Contains(actor.Namespaces, auth.DomainWildcard))) {
		h.fail(c, sandbox.Forbidden("group-wide administrator access required"))
		c.Abort()
		return
	}
	release, err := h.Assets.Pin(c.Param("name"))
	if err != nil {
		h.fail(c, err)
		c.Abort()
		return
	}
	defer release()
	g, err := h.Groups.GetGroup(c.Request.Context(), actor, c.Param("name"))
	if err != nil {
		h.fail(c, err)
		c.Abort()
		return
	}
	c.Set("assetMutation", service.Mutation{Actor: actor.ID, Request: httpx.RequestID(c), Group: g.Name, Limit: g.MaxUploadBytes})
	c.Next()
}
func (h Handler) changed(c *gin.Context, err error) {
	if err != nil {
		h.fail(c, err)
		return
	}
	if h.Notify != nil {
		h.Notify()
	}
	c.Status(http.StatusNoContent)
}
func (h Handler) rules(c *gin.Context) {
	out, err := h.Assets.Rules(c.Param("name"))
	if err != nil {
		h.fail(c, err)
		return
	}
	httpx.WriteJSON(c, http.StatusOK, out)
}
func (h Handler) mount(c *gin.Context) {
	remove := c.Request.Method == http.MethodDelete
	m := sandbox.Mount{Target: c.Query("target"), ReadOnly: true}
	if !remove {
		if err := httpx.DecodeStrictJSON(c, 64<<10, &m); err != nil {
			h.fail(c, err)
			return
		}
		if !m.ReadOnly {
			h.fail(c, sandbox.BadRequest("only read-only mounts are supported"))
			return
		}
	}
	h.changed(c, h.Assets.Mount(c.Request.Context(), c.MustGet("assetMutation").(service.Mutation), m, remove))
}
func (h Handler) browse(c *gin.Context) {
	offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if err != nil {
		h.fail(c, sandbox.BadRequest("invalid offset"))
		return
	}
	out, err := h.Assets.Browse(c.Param("name"), c.Query("path"), offset)
	if err != nil {
		h.fail(c, err)
		return
	}
	httpx.WriteJSON(c, http.StatusOK, out)
}
func (h Handler) manage(c *gin.Context) {
	var op sandbox.FileOperation
	if err := httpx.DecodeStrictJSON(c, 512<<10, &op); err != nil {
		h.fail(c, err)
		return
	}
	result, err := h.Assets.Manage(c.Request.Context(), c.MustGet("assetMutation").(service.Mutation), op)
	if err != nil {
		h.fail(c, err)
		return
	}
	if h.Notify != nil {
		h.Notify()
	}
	httpx.WriteJSON(c, http.StatusOK, result)
}
func (h Handler) upload(c *gin.Context) {
	h.changed(c, h.Assets.Upload(c.Request.Context(), c.MustGet("assetMutation").(service.Mutation), c.Query("path"), c.Request.Body, c.Query("create_only") == "true"))
}
func (h Handler) download(c *gin.Context) {
	name := c.Query("path")
	release, err := h.Assets.ReadPermit(c.Request.Context(), c.Param("name"))
	if err != nil {
		h.fail(c, err)
		return
	}
	defer release()
	f, err := h.Assets.Download(c.Param("name"), name)
	if err != nil {
		h.fail(c, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		h.fail(c, err)
		return
	}
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(name)}))
	c.Header("Content-Type", "application/octet-stream")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, no-store")
	http.ServeContent(c.Writer, c.Request, path.Base(name), st.ModTime(), f)
}

func (h Handler) text(c *gin.Context) {
	var input struct {
		Content *string `json:"content"`
	}
	if c.Request.Method == http.MethodPut {
		if err := httpx.DecodeStrictJSON(c, 7<<20, &input); err != nil {
			h.fail(c, err)
			return
		}
		if input.Content == nil {
			h.fail(c, sandbox.BadRequest("content required"))
			return
		}
	}
	data, err := h.Assets.Text(c.Request.Context(), c.MustGet("assetMutation").(service.Mutation), c.Query("path"), input.Content)
	if input.Content != nil {
		h.changed(c, err)
		return
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	httpx.WriteJSON(c, http.StatusOK, gin.H{"content": data})
}
