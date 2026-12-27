// Package controller forwards container execution traffic over UDS or hijacked vsock streams.
package controller

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/daemon/middleware"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/daemon/module/pool/contract"
	transfercontract "github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	"github.com/xy200303/runbox/internal/shared/caller"
	"github.com/xy200303/runbox/internal/shared/httpx"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type Handler struct {
	pool   contract.Manager
	access *middleware.Access
	tokens authcontract.Authenticator
	host   transfercontract.WorkspaceHost
	log    *slog.Logger
}

func New(
	pool contract.Manager,
	access *middleware.Access,
	tokens authcontract.Authenticator,
	host transfercontract.WorkspaceHost,
	logger *slog.Logger,
) *Handler {
	return &Handler{
		pool:   pool,
		access: access,
		tokens: tokens,
		host:   host,
		log:    logger,
	}
}

func HasDedicatedSpacePool(sp sandbox.SpaceSpec) bool {
	name := strings.TrimSpace(sp.Name)
	return name != "" && name != authcontract.DefaultGroup
}

func buildSpacePoolSpec(sp sandbox.SpaceSpec, spaceRoot string) contract.SpacePoolSpec {
	var out contract.SpacePoolSpec
	out.Image = sp.Image
	out.CPUs = sp.CPUs
	out.MemoryMB = sp.MemoryMB
	out.PIDs = sp.PIDs
	out.NetworkNone = sp.NetworkNone || sp.NetworkMode == sandbox.GroupNetworkNone
	out.NetworkMode = sp.NetworkMode
	out.Runtime = sp.Runtime
	if sp.IdleTTLSeconds > 0 {
		out.IdleTTL = time.Duration(sp.IdleTTLSeconds) * time.Second
	}
	if HasDedicatedSpacePool(sp) {
		out.PoolKey = "space:" + sp.Name
		out.SpaceRoot = spaceRoot
	}
	return out
}

func (h *Handler) ExecChannel(create bool, fallback gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if h.pool == nil {
			fallback(c)
			return
		}
		h.handlePoolProxy(c, create)
	}
}

func (h *Handler) resolveGroupSpec(c *gin.Context, id sandbox.Identity) sandbox.SpaceSpec {
	resolved := middleware.ResolvedGroup(c)
	if resolved.Name != "" && resolved.Name != authcontract.DefaultGroup {
		return resolved.GroupSpec
	}
	if sp, ok := caller.SpaceFromContext(c.Request.Context()); ok && sp.Name != "" {
		return sp
	}
	if h.tokens != nil {
		if id.Group != "" && id.Group != authcontract.DefaultGroup {
			if grp, ok := h.tokens.LookupGroup(id.Group); ok {
				return grp.GroupSpec
			}
		}
		if grp, ok := h.tokens.LookupGroup(authcontract.DefaultGroup); ok {
			return grp.GroupSpec
		}
	}
	return resolved.GroupSpec
}

func (h *Handler) handlePoolProxy(c *gin.Context, create bool) {
	id, err := h.access.Identity(c)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	reqIsolation := strings.TrimSpace(c.GetHeader("X-Runbox-Isolation"))
	if reqIsolation != "" && !sandbox.ValidIsolation(reqIsolation) {
		httpx.Fail(c, h.log, sandbox.BadRequest("X-Runbox-Isolation must be shared, dedicated or ephemeral"))
		return
	}
	statelessHdr := strings.ToLower(strings.TrimSpace(c.GetHeader("X-Runbox-Stateless")))
	stateless := statelessHdr == "1" || statelessHdr == "true"
	if hint, ok := caller.RouteHints(c.Request.Context()); ok {
		if reqIsolation == "" {
			reqIsolation = hint.Isolation
		}
		if hint.Stateless {
			stateless = true
		}
	}
	if stateless && reqIsolation != "" && reqIsolation != sandbox.IsolationEphemeral {
		httpx.Fail(c, h.log, sandbox.BadRequest("X-Runbox-Stateless requires ephemeral isolation"))
		return
	}
	if stateless {
		reqIsolation = sandbox.IsolationEphemeral
	}

	tok := middleware.Caller(c)
	spaceSpec := h.resolveGroupSpec(c, id)
	grpName := id.Group
	if grpName == "" {
		grpName = spaceSpec.Name
	}
	if grpName == "" {
		grpName = authcontract.DefaultGroup
	}

	if stateless {
		var rnd [32]byte
		_, _ = rand.Read(rnd[:])
		ephemeralKey := hex.EncodeToString(rnd[:])
		h.pool.ServeHTTP(c.Writer, c.Request, contract.DispatchRequest{
			Key:         ephemeralKey,
			Group:       grpName,
			Namespace:   id.Namespace,
			UID:         h.host.AllocateEphemeralUID(),
			Isolation:   sandbox.IsolationEphemeral,
			Stateless:   true,
			NetworkNone: true,
			NetworkMode: sandbox.GroupNetworkNone,
			Runtime:     spaceSpec.Runtime,
			Permissions: tok.Permissions,
			Space:       buildSpacePoolSpec(spaceSpec, ""),
		})
		return
	}

	hostID, err := h.host.PrepareHostIdentity(c.Request.Context(), id, create)
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	defer hostID.Release()
	tier := reqIsolation
	if tier == "" && spaceSpec.Isolation != "" {
		tier = spaceSpec.Isolation
	}
	if tier == "" {
		tier = sandbox.IsolationFromPolicy(hostID.Budget.IsolationMode)
	}
	rt := spaceSpec.Runtime
	if rt == "" {
		rt = sandbox.RuntimeFromPolicy(hostID.Budget.ContainerRuntime)
	}
	idleTTL := time.Duration(hostID.Budget.IdleTTLSeconds) * time.Second
	if spaceSpec.IdleTTLSeconds > 0 {
		idleTTL = time.Duration(spaceSpec.IdleTTLSeconds) * time.Second
	}
	netNone := tier == sandbox.IsolationEphemeral ||
		spaceSpec.NetworkNone ||
		spaceSpec.NetworkMode == sandbox.GroupNetworkNone ||
		hostID.Budget.Kernel.Network.Mode == uint32(sandbox.NetworkDeny)
	netMode := spaceSpec.NetworkMode
	if netNone {
		netMode = sandbox.GroupNetworkNone
	} else if netMode == "" {
		netMode = sandbox.GroupNetworkPublicOnly
	}

	h.pool.ServeHTTP(c.Writer, c.Request, contract.DispatchRequest{
		Key:         hostID.Key,
		Group:       grpName,
		Namespace:   hostID.Namespace,
		Workspace:   hostID.Dir,
		UID:         hostID.UID,
		Isolation:   tier,
		Stateless:   false,
		NetworkNone: netNone,
		NetworkMode: netMode,
		Runtime:     rt,
		IdleTTL:     idleTTL,
		Permissions: tok.Permissions,
		Space:       buildSpacePoolSpec(spaceSpec, hostID.SpaceRoot),
		OnActivity:  h.host.TouchIdentity,
	})
}
