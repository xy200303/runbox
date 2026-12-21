package server

import (
	"crypto/subtle"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/sdk/go"
)

func (s *Server) requireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if s.cfg.AllowAnonymous {
			c.Next()
			return
		}
		if s.cfg.APIKey == "" {
			s.fail(c, sandbox.Unauthorized("runner API key is not configured"))
			c.Abort()
			return
		}
		parts := strings.Fields(c.GetHeader("Authorization"))
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
			s.fail(c, sandbox.Unauthorized("missing or invalid Authorization: Bearer token"))
			c.Abort()
			return
		}
		if subtle.ConstantTimeCompare([]byte(parts[1]), []byte(s.cfg.APIKey)) != 1 {
			s.fail(c, sandbox.Unauthorized("invalid bearer token"))
			c.Abort()
			return
		}
		c.Next()
	}
}

// identity reads the two supported identity forms. Supplying both forms, or
// only half of namespace+principal, is rejected instead of merged.
func (s *Server) identity(c *gin.Context) (sandbox.Identity, error) {
	token := strings.TrimSpace(c.GetHeader("X-Runbox-Identity"))
	namespace := strings.TrimSpace(c.GetHeader("X-Runbox-Namespace"))
	principal := strings.TrimSpace(c.GetHeader("X-Runbox-Principal"))

	if token != "" && (namespace != "" || principal != "") {
		return sandbox.Identity{}, sandbox.BadRequest("ambiguous identity: send either X-Runbox-Identity or X-Runbox-Namespace + X-Runbox-Principal")
	}
	if token != "" {
		identity := sandbox.TokenIdentity(token)
		if err := identity.Validate(); err != nil {
			return sandbox.Identity{}, err
		}
		return identity, nil
	}
	if namespace == "" || principal == "" {
		return sandbox.Identity{}, sandbox.BadRequest("missing identity: send X-Runbox-Identity or X-Runbox-Namespace + X-Runbox-Principal")
	}
	identity := sandbox.ScopedIdentity(namespace, principal)
	if err := identity.Validate(); err != nil {
		return sandbox.Identity{}, err
	}
	return identity, nil
}
