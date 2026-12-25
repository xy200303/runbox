// Package middleware enforces host bearer tokens, Admin sessions, and cluster worker JWTs.
package middleware

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	clustercontract "github.com/xy200303/runbox/internal/daemon/module/cluster/contract"
	"github.com/xy200303/runbox/internal/shared/caller"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/httpx"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const tokenContextKey = "runbox.token"

func Caller(c *gin.Context) authcontract.Token {
	return c.MustGet(tokenContextKey).(authcontract.Token)
}

func SetCaller(c *gin.Context, tok authcontract.Token) {
	c.Set(tokenContextKey, tok)
}

func Bearer(c *gin.Context) (string, error) {
	parts := strings.Fields(c.GetHeader("Authorization"))
	if len(c.Request.Header.Values("Authorization")) != 1 || len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", sandbox.Unauthorized("expected a single bearer token")
	}
	return parts[1], nil
}

func AdminOrigin(r *http.Request, tlsCert string) bool {
	origins := r.Header.Values("Origin")
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	if len(origins) == 0 {
		return r.Method == http.MethodGet || r.Method == http.MethodHead
	}
	if len(origins) != 1 || r.Host == "" {
		return false
	}
	if strings.EqualFold(origins[0], "https://"+r.Host) {
		return true
	}
	return tlsCert == "" && strings.EqualFold(origins[0], "http://"+r.Host)
}

// Access coordinates authentication across single-host, cluster Server, and Worker roles.
type Access struct {
	Config    config.Config
	Tokens    authcontract.Authenticator
	Session   func(c *gin.Context) (authcontract.Token, error)
	Worker    clustercontract.NodeAuthorizer
	LocalNode clustercontract.NodeAuthorizer
	Logger    *slog.Logger
}

func (a *Access) RequireAuth(permission string) gin.HandlerFunc {
	return a.Authorize(authcontract.Business, permission)
}

func (a *Access) RequireAdmin(permission string) gin.HandlerFunc {
	return a.Authorize(authcontract.Admin, permission)
}

func (a *Access) Authorize(purpose, permission string) gin.HandlerFunc {
	return func(c *gin.Context) {
		var token authcontract.Token
		switch {
		case a.Config.AllowAnonymous && purpose == authcontract.Business:
			token = authcontract.Token{
				Grant: authcontract.Grant{
					Purpose:     authcontract.Business,
					Permissions: []string{authcontract.Read, authcontract.Write, authcontract.Execute, authcontract.DeleteWorkspace, authcontract.Metrics},
				},
			}
		case purpose == authcontract.Admin && a.Config.AdminUIEnabled && len(c.Request.Header.Values("Authorization")) == 0 && a.Session != nil:
			var err error
			token, err = a.Session(c)
			if err != nil {
				httpx.Fail(c, a.Logger, err)
				c.Abort()
				return
			}
		default:
			raw, err := Bearer(c)
			if err != nil {
				httpx.Fail(c, a.Logger, err)
				c.Abort()
				return
			}
			if a.Worker != nil {
				if hasIdentityOverride(c) {
					httpx.Fail(c, a.Logger, sandbox.Forbidden("cannot override delegated identity"))
					c.Abort()
					return
				}
				var ctx context.Context
				ctx, token, err = a.Worker.Authorize(c.Request.Context(), raw)
				if err == nil && token.ExpiresAt != nil {
					var cancel context.CancelFunc
					ctx, cancel = context.WithDeadline(ctx, *token.ExpiresAt)
					defer cancel()
					c.Request = c.Request.WithContext(ctx)
				}
			} else if a.LocalNode != nil && purpose == authcontract.Business && strings.Count(raw, ".") == 2 {
				if hasIdentityOverride(c) {
					httpx.Fail(c, a.Logger, sandbox.Forbidden("cannot override delegated identity"))
					c.Abort()
					return
				}
				var ctx context.Context
				ctx, token, err = a.LocalNode.Authorize(c.Request.Context(), raw)
				if err == nil && token.ExpiresAt != nil {
					var cancel context.CancelFunc
					ctx, cancel = context.WithDeadline(ctx, *token.ExpiresAt)
					defer cancel()
					c.Request = c.Request.WithContext(ctx)
				}
			} else if a.Tokens != nil {
				token, err = a.Tokens.Authenticate(raw, purpose)
			} else {
				err = sandbox.Unauthorized("authentication unavailable")
			}
			if err != nil {
				httpx.Fail(c, a.Logger, err)
				c.Abort()
				return
			}
		}
		if permission != "" && !token.Has(permission) {
			httpx.Fail(c, a.Logger, sandbox.Forbidden("insufficient permissions"))
			c.Abort()
			return
		}
		if purpose == authcontract.Business && !token.IsMaster && token.Name != "" && token.Name != "default" {
			c.Request = c.Request.WithContext(caller.WithSpace(c.Request.Context(), token.SpaceSpec))
		}
		SetCaller(c, token)
		c.Next()
	}
}

func hasIdentityOverride(c *gin.Context) bool {
	h := c.Request.Header
	q := c.Request.URL.Query()
	return len(h.Values("X-Runbox-Identity"))+len(h.Values("X-Runbox-Namespace"))+len(h.Values("X-Runbox-Principal")) != 0 ||
		q.Has("identity") || q.Has("namespace") || q.Has("identity_hash")
}

// Identity extracts and validates the workspace identity for the current request.
func (a *Access) Identity(c *gin.Context) (sandbox.Identity, error) {
	h := c.Request.Header
	ids := h.Values("X-Runbox-Identity")
	ns := h.Values("X-Runbox-Namespace")
	tok := Caller(c)
	if subject, ok := caller.Verified(c.Request.Context()); ok {
		if len(ids)+len(ns)+len(h.Values("X-Runbox-Principal")) != 0 || !tok.Allows(subject.Namespace()) {
			return sandbox.Identity{}, sandbox.Forbidden("cannot override delegated identity")
		}
		return sandbox.Identity{Namespace: subject.Namespace()}, nil
	}
	if len(ids) != 1 || len(ns) > 1 || len(h.Values("X-Runbox-Principal")) != 0 {
		return sandbox.Identity{}, sandbox.BadRequest("expected one X-Runbox-Identity and optional X-Runbox-Namespace")
	}
	id := sandbox.NewIdentity(ids[0])
	if len(ns) == 1 {
		if ns[0] == "" {
			return sandbox.Identity{}, sandbox.BadRequest("empty namespace")
		}
		id.Namespace = ns[0]
	} else if !tok.IsMaster && tok.Name != "" && tok.Name != "default" {
		id.Namespace = tok.Name
	}
	if err := id.Validate(); err != nil {
		return sandbox.Identity{}, err
	}
	if !tok.Allows(id.Namespace) {
		return sandbox.Identity{}, sandbox.Forbidden("namespace is outside the granted space")
	}
	return id, nil
}
