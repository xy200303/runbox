package server

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/identity"
	"github.com/xy200303/runbox/internal/pool"
	"github.com/xy200303/runbox/sdk/go"
)

func (s *Server) execChannel(create bool, fallback gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if s.pool == nil {
			fallback(c)
			return
		}
		s.handlePoolProxy(c, create)
	}
}

func (s *Server) handlePoolProxy(c *gin.Context, create bool) {
	id, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	reqIsolation := strings.TrimSpace(c.GetHeader("X-Runbox-Isolation"))
	if reqIsolation != "" && !sandbox.ValidIsolation(reqIsolation) {
		s.fail(c, sandbox.BadRequest("X-Runbox-Isolation must be shared, dedicated or ephemeral"))
		return
	}
	statelessHdr := strings.ToLower(strings.TrimSpace(c.GetHeader("X-Runbox-Stateless")))
	stateless := statelessHdr == "1" || statelessHdr == "true"
	if hint, ok := identity.RouteHints(c.Request.Context()); ok {
		if reqIsolation == "" {
			reqIsolation = hint.Isolation
		}
		if hint.Stateless {
			stateless = true
		}
	}
	if stateless && reqIsolation != "" && reqIsolation != sandbox.IsolationEphemeral {
		s.fail(c, sandbox.BadRequest("X-Runbox-Stateless requires ephemeral isolation"))
		return
	}
	if stateless {
		reqIsolation = sandbox.IsolationEphemeral
	}

	tok := caller(c)
	if stateless {
		var rnd [32]byte
		_, _ = rand.Read(rnd[:])
		ephemeralKey := hex.EncodeToString(rnd[:])
		s.pool.ServeHTTP(c.Writer, c.Request, pool.DispatchRequest{
			Key:         ephemeralKey,
			Namespace:   id.Namespace,
			UID:         s.runner.AllocateEphemeralUID(),
			Isolation:   sandbox.IsolationEphemeral,
			Stateless:   true,
			NetworkNone: true,
			Permissions: tok.Permissions,
		})
		return
	}

	hostID, err := s.runner.PrepareHostIdentity(c.Request.Context(), id, create)
	if err != nil {
		s.fail(c, err)
		return
	}
	tier := reqIsolation
	if tier == "" {
		tier = sandbox.IsolationFromPolicy(hostID.Budget.IsolationMode)
	}
	rt := sandbox.RuntimeFromPolicy(hostID.Budget.ContainerRuntime)
	idleTTL := time.Duration(hostID.Budget.IdleTTLSeconds) * time.Second
	netNone := tier == sandbox.IsolationEphemeral || hostID.Budget.Kernel.Network.Mode == uint32(sandbox.NetworkDeny)

	s.pool.ServeHTTP(c.Writer, c.Request, pool.DispatchRequest{
		Key:         hostID.Key,
		Namespace:   hostID.Namespace,
		Workspace:   hostID.Dir,
		UID:         hostID.UID,
		Isolation:   tier,
		Stateless:   false,
		NetworkNone: netNone,
		Runtime:     rt,
		IdleTTL:     idleTTL,
		Permissions: tok.Permissions,
		OnActivity:  s.runner.TouchIdentity,
	})
}
