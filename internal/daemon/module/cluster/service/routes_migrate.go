package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/contract"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/dto"
	transfercontract "github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/monitor"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const (
	probeBatch         = 32
	observationTimeout = 6 * time.Second
)

type claims struct {
	jwt.RegisteredClaims
	Purpose     string   `json:"purpose"`
	Parent      string   `json:"parent"`
	Group       string   `json:"group,omitempty"`
	Namespace   string   `json:"namespace,omitempty"`
	Epoch       string   `json:"epoch"`
	Volume      string   `json:"volume"`
	Isolation   string   `json:"isolation,omitempty"`
	Stateless   bool     `json:"stateless,omitempty"`
	OneShot     bool     `json:"one_shot,omitempty"`
	Permissions []string `json:"permissions"`
}

type snapshot struct {
	keyID, revocations string
	prior              ed25519.PublicKey
	priorUntil         time.Time
	key                ed25519.PublicKey
	until              time.Time
	revoked            map[string]bool
	ready              bool
}

type pendingProbe struct {
	fileBytes         int
	probe             dto.Probe
	node, epoch, boot string
	digest            string
	result            chan dto.Report
}

type monitorRequests struct {
	mu     sync.Mutex
	byNode map[string]map[string]*pendingProbe
}

func (m *monitorRequests) add(p *pendingProbe) func() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byNode == nil {
		m.byNode = make(map[string]map[string]*pendingProbe)
	}
	if m.byNode[p.node] == nil {
		m.byNode[p.node] = make(map[string]*pendingProbe)
	}
	m.byNode[p.node][p.probe.ID] = p
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.byNode[p.node], p.probe.ID)
		if len(m.byNode[p.node]) == 0 {
			delete(m.byNode, p.node)
		}
	}
}

func (m *monitorRequests) dispatch(n NodeMeta, boot string) []dto.Probe {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []dto.Probe
	var payload int
	for _, p := range m.byNode[n.ID] {
		if p.digest != "" || p.epoch != n.Epoch || p.boot != boot || !time.Now().Before(p.probe.Until) {
			continue
		}
		// Leave room for base64 encoding and metadata in the heartbeat.
		if payload+p.fileBytes > 3<<20 {
			continue
		}
		payload += p.fileBytes
		p.digest = n.Digest
		out = append(out, p.probe)
		if len(out) >= probeBatch {
			break
		}
	}
	return out
}

func (c *Controller) ReceiveReport(nodeID, id, token string, decode func(*dto.Report) error) error {
	m := &c.monitor
	d := digest(token)
	m.mu.Lock()
	p := m.byNode[nodeID][id]
	valid := p != nil && p.digest != "" && time.Now().Before(p.probe.Until) && subtle.ConstantTimeCompare([]byte(p.digest), []byte(d)) == 1
	if valid {
		delete(m.byNode[nodeID], id)
	}
	m.mu.Unlock()
	if !valid {
		return sandbox.Unauthorized("invalid or expired observation")
	}
	var report dto.Report
	if err := decode(&report); err != nil {
		return err
	}
	select {
	case p.result <- report:
		return nil
	default:
		return sandbox.Conflict("duplicate_reply", "observation already delivered")
	}
}

func (c *Controller) request(ctx context.Context, id, epoch string, probe dto.Probe) (dto.Report, error) {
	if c.localHandler != nil && id == c.localNodeID {
		return c.localHandler(ctx, epoch, probe)
	}
	live, err := c.live(ctx, id)
	if err != nil || live == nil || live.Epoch != epoch || !live.Healthy {
		return dto.Report{}, notReady()
	}
	probe.ID = rand.Text()
	probe.Until, _ = ctx.Deadline()
	p := &pendingProbe{probe: probe, node: id, epoch: epoch, boot: live.Boot, result: make(chan dto.Report, 1)}
	if probe.File != nil {
		data, err := json.Marshal(probe.File)
		if err != nil || len(data) > 3<<20 {
			return dto.Report{}, sandbox.TooLarge("file request too large")
		}
		p.fileBytes = len(data)
	}
	remove := c.monitor.add(p)
	defer remove()
	c.wake(id)
	select {
	case <-ctx.Done():
		return dto.Report{}, notReady()
	case r := <-p.result:
		if r.Failed {
			return r, notReady()
		}
		return r, nil
	}
}

func (c *Controller) assign(ctx context.Context, sub, group, ns string, required []string) (Assignment, error) {
	if group == "" {
		group = authcontract.DefaultGroup
	}
	found, err := c.store.GetAssignment(ctx, sub)
	if err == nil {
		if found.Group == "" {
			if err := c.store.BindAssignmentGroup(ctx, sub, group); err != nil {
				return Assignment{}, err
			}
			found.Group = group
		}
		return found, nil
	}
	var apiErr *sandbox.Error
	if !errors.As(err, &apiErr) || apiErr.Status != 404 {
		return Assignment{}, err
	}
	options, err := c.Nodes(ctx)
	if err != nil {
		return Assignment{}, err
	}
	chosen, ok := Choose(options, required)
	if !ok {
		return Assignment{}, sandbox.NewError(503, "no_worker", "no ready worker with sufficient capacity")
	}
	return c.store.FindOrCreateAssignment(ctx, sub, group, ns, chosen.ID)
}

func (c *Controller) Resolve(ctx context.Context, parent authcontract.Token, id sandbox.Identity, required []string) (sandbox.Route, error) {
	return c.ResolveWithOptions(ctx, parent, id, sandbox.ResolveRequest{RequiredFeatures: required})
}

func (c *Controller) ResolveWithOptions(ctx context.Context, parent authcontract.Token, id sandbox.Identity, opts sandbox.ResolveRequest) (sandbox.Route, error) {
	var route sandbox.Route
	if !parent.Allows(id.Namespace) || !parent.CanAccess(authcontract.Business) {
		return route, sandbox.Forbidden("not authorized for namespace")
	}
	if !parent.Has(authcontract.Read) && !parent.Has(authcontract.Write) && !parent.Has(authcontract.Execute) && !parent.Has(authcontract.DeleteWorkspace) {
		return route, sandbox.Forbidden("workspace permission required")
	}
	required := opts.RequiredFeatures
	if len(required) > 64 {
		return route, sandbox.BadRequest("too many feature requirements")
	}
	if c.assets != nil {
		group := id.Group
		if group == "" {
			group = authcontract.DefaultGroup
		}
		if c.assets.HasMounts(group) && !slices.Contains(required, "group_mounts") {
			required = append(slices.Clone(required), "group_mounts")
		}
	}
	if opts.Isolation != "" && !sandbox.ValidIsolation(opts.Isolation) {
		return route, sandbox.BadRequest("isolation must be shared, dedicated or ephemeral")
	}
	if opts.Stateless && opts.Isolation != "" && opts.Isolation != sandbox.IsolationEphemeral {
		return route, sandbox.BadRequest("stateless placement requires ephemeral isolation")
	}
	if opts.Stateless {
		return c.resolveStateless(ctx, parent, id.Group, id.Namespace, required)
	}
	sub, err := id.CanonicalKey()
	if err != nil {
		return route, err
	}
	a, err := c.assign(ctx, sub, id.Group, id.Namespace, required)
	if err != nil {
		return route, err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var signing *signingKeys
	for delay := 10 * time.Millisecond; ; delay = min(200*time.Millisecond, delay*2) {
		if a.Namespace != id.Namespace {
			return route, notReady()
		}
		h, err := c.live(ctx, a.NodeID)
		if err != nil || h == nil || !h.Healthy || h.Epoch != a.Epoch {
			return route, notReady()
		}
		signing = c.signer.Load()
		if a.Receipt == h.Boot && h.KeyID == signing.id {
			if a.PolicyFailed {
				return route, sandbox.NewError(503, "missing_capability", "assigned worker cannot enforce the requested resources")
			}
			break
		}
		c.wake(a.NodeID)
		select {
		case <-ctx.Done():
			return route, notReady()
		case <-time.After(delay):
		}
		a, err = c.store.GetAssignment(ctx, sub)
		if err != nil {
			return route, notReady()
		}
	}
	n, err := c.store.GetNode(ctx, a.NodeID)
	if err != nil || n.Epoch != a.Epoch || (n.Status != Ready && n.Status != Draining) || n.LeaseUntil == nil || !n.LeaseUntil.After(time.Now()) {
		return route, notReady()
	}
	if slices.ContainsFunc(required, func(feature string) bool { return !n.Features[feature] }) {
		return route, sandbox.Conflict("missing_features", "assigned worker lacks a required feature")
	}
	tier := opts.Isolation
	if tier == "" {
		rules := c.policy.RulesFor(admission.Scope{Key: sub, Namespace: id.Namespace})
		tier = sandbox.IsolationFromPolicy(rules["isolation_mode"])
	}
	oneShot := tier == sandbox.IsolationEphemeral
	return c.signRoute(ctx, signing, parent, n, sub, id.Group, a.Namespace, tier, false, oneShot)
}

func (c *Controller) resolveStateless(ctx context.Context, parent authcontract.Token, group, namespace string, required []string) (sandbox.Route, error) {
	options, err := c.Nodes(ctx)
	if err != nil {
		return sandbox.Route{}, err
	}
	chosen, ok := Choose(options, required)
	if !ok {
		return sandbox.Route{}, sandbox.NewError(503, "no_worker", "no ready worker with sufficient capacity")
	}
	n, err := c.store.GetNode(ctx, chosen.ID)
	if err != nil || n.Status != Ready || n.LeaseUntil == nil || !n.LeaseUntil.After(time.Now()) {
		return sandbox.Route{}, notReady()
	}
	var rnd [32]byte
	_, _ = rand.Read(rnd[:])
	tempSub := hex.EncodeToString(rnd[:])
	signing := c.signer.Load()
	return c.signRoute(ctx, signing, parent, n, tempSub, group, namespace, sandbox.IsolationEphemeral, true, true)
}

func (c *Controller) signRoute(ctx context.Context, signing *signingKeys, parent authcontract.Token, n NodeMeta, sub, group, namespace, tier string, stateless, oneShot bool) (sandbox.Route, error) {
	var route sandbox.Route
	now := time.Now().UTC().Truncate(time.Second)
	expires := now.Add(accessLifetime)
	if parent.ExpiresAt != nil && parent.ExpiresAt.Before(expires) {
		expires = parent.ExpiresAt.Truncate(time.Second)
	}
	if !expires.After(now) {
		return route, sandbox.Unauthorized("token expired")
	}
	if c.tokens != nil {
		active, err := c.tokens.IsTokenActive(ctx, parent.ID)
		if err != nil {
			return route, notReady()
		}
		if !active {
			return route, sandbox.Unauthorized("token revoked")
		}
	}
	payload := claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    c.id,
			Subject:   sub,
			Audience:  jwt.ClaimStrings{n.ID},
			ID:        rand.Text(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expires),
		},
		Purpose:     "worker_access",
		Parent:      parent.ID,
		Group:       group,
		Namespace:   namespace,
		Epoch:       n.Epoch,
		Volume:      n.VolumeID,
		Isolation:   tier,
		Stateless:   stateless,
		OneShot:     oneShot,
		Permissions: parent.Permissions,
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, payload)
	tok.Header["typ"] = "runbox-access+jwt"
	tok.Header["kid"] = signing.id
	raw, err := tok.SignedString(signing.key)
	if err != nil {
		return route, notReady()
	}
	return sandbox.Route{
		NodeID:      n.ID,
		Endpoint:    n.Endpoint,
		Isolation:   tier,
		OneShot:     oneShot,
		Stateless:   stateless,
		AccessToken: raw,
		ExpiresIn:   int(expires.Sub(now) / time.Second),
	}, nil
}

func verifyJWT(raw, expectedPurpose string, state *snapshot, member dto.Membership, volume string) (claims, error) {
	var payload claims
	invalid := sandbox.Unauthorized("invalid or expired worker access token")
	if len(state.key) != ed25519.PublicKeySize || len(raw) > 8192 {
		return claims{}, invalid
	}
	parsed, err := jwt.ParseWithClaims(raw, &payload, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodEdDSA || t.Header["typ"] != "runbox-access+jwt" {
			return nil, invalid
		}
		kid, ok := t.Header["kid"].(string)
		if !ok {
			return nil, invalid
		}
		if kid == state.keyID {
			return state.key, nil
		}
		if len(state.prior) == ed25519.PublicKeySize && time.Now().Before(state.priorUntil) && kid == digest(string(state.prior)) {
			return state.prior, nil
		}
		return nil, invalid
	}, jwt.WithValidMethods([]string{"EdDSA"}), jwt.WithIssuer(member.ClusterID), jwt.WithAudience(member.NodeID), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	if err != nil || !parsed.Valid || len(payload.Audience) != 1 || payload.IssuedAt == nil || payload.ExpiresAt.Sub(payload.IssuedAt.Time) > accessLifetime ||
		payload.Volume != volume || payload.Purpose != expectedPurpose || payload.Parent == "" || payload.Epoch != member.Epoch ||
		!sandbox.ValidKey(payload.Subject) || (payload.Group != "" && !sandbox.ValidNamespace(payload.Group)) || (payload.Namespace != "" && !sandbox.ValidNamespace(payload.Namespace)) {
		return claims{}, invalid
	}
	return payload, nil
}

func (c *Controller) MigrateWorkspaces(ctx context.Context, sourceNodeID string, req sandbox.WorkspaceMigration, actor, requestID string) (sandbox.WorkspaceMigrationResult, error) {
	var res sandbox.WorkspaceMigrationResult
	src, err := c.store.GetNode(ctx, sourceNodeID)
	if err != nil {
		if e, ok := err.(*sandbox.Error); ok && e.Status == 404 {
			return res, sandbox.NotFound("source node not found")
		}
		return res, err
	}
	if req.IdentityHash != "" && !sandbox.ValidKey(req.IdentityHash) {
		return res, sandbox.BadRequest("invalid identity_hash")
	}
	if req.Namespace != "" && !sandbox.ValidNamespace(req.Namespace) {
		return res, sandbox.BadRequest("invalid namespace")
	}
	targetID := strings.TrimSpace(req.TargetNodeID)
	if targetID == "" {
		nodes, err := c.Nodes(ctx)
		if err != nil {
			return res, err
		}
		candidates := make([]sandbox.NodeStatus, 0, len(nodes))
		for _, n := range nodes {
			if n.ID != sourceNodeID {
				candidates = append(candidates, n)
			}
		}
		chosen, ok := Choose(candidates, nil)
		if !ok {
			return res, sandbox.NewError(http.StatusServiceUnavailable, "no_target_node", "no ready destination host available")
		}
		targetID = chosen.ID
	}
	if targetID == sourceNodeID {
		return res, sandbox.BadRequest("target node must differ from source node")
	}
	dst, err := c.store.GetNode(ctx, targetID)
	if err != nil {
		if e, ok := err.(*sandbox.Error); ok && e.Status == 404 {
			return res, sandbox.NotFound("target node not found")
		}
		return res, err
	}
	if dst.Status != Ready || dst.LeaseUntil == nil || !dst.LeaseUntil.After(time.Now()) {
		return res, sandbox.Conflict("target_not_ready", "target host must be ready with an active lease")
	}

	list, err := c.store.ListNodeAssignments(ctx, sourceNodeID, req.IdentityHash, req.Namespace)
	if err != nil {
		return res, err
	}
	res.SourceNodeID = sourceNodeID
	res.TargetNodeID = dst.ID
	if len(list) == 0 {
		if req.IdentityHash != "" {
			return res, sandbox.NotFound("workspace assignment not found on source node")
		}
		return res, nil
	}

	signing := c.signer.Load()
	for _, a := range list {
		x := Migration{Subject: a.Subject, ID: rand.Text(), Source: src.ID, SourceEpoch: src.Epoch, Target: dst.ID, TargetEpoch: dst.Epoch, Phase: Copying, Deadline: time.Now().Add(2 * time.Minute)}
		tok, err := c.mintImportToken(signing, dst, a, x.ID, actor)
		if err != nil {
			return res, err
		}
		if err := c.store.StartMigration(ctx, x); err != nil {
			return res, err
		}
		stream, cancel := context.WithDeadline(ctx, x.Deadline)
		report, err := c.moveProbe(stream, x, "migrate", dst.Endpoint, tok)
		cancel()
		if err == nil {
			x.Phase = Committed
			err = c.store.DecideMigration(ctx, x, actor, requestID, report.MigratedBytes)
		}
		// The client may already have gone away. Only a durable decision
		// authorizes cleanup, even when the commit response itself was lost.
		finish, stop := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		if err != nil {
			x.Phase = Aborting
			if abortErr := c.store.DecideMigration(finish, x, "", "", 0); abortErr == nil {
				_ = c.finishMigration(finish, x)
			}
			stop()
			return res, err
		}
		c.wake(dst.ID)
		err = c.finishMigration(finish, x)
		stop()
		if err != nil {
			return res, sandbox.Conflict("migration_pending", "ownership changed; activation or cleanup will be retried")
		}
		res.Moved++
		res.Bytes += report.MigratedBytes
	}
	return res, nil
}

func (c *Controller) moveProbe(ctx context.Context, x Migration, kind, endpoint, token string) (dto.Report, error) {
	id, epoch := x.Source, x.SourceEpoch
	if kind == "activate" || kind == "discard" {
		id, epoch = x.Target, x.TargetEpoch
	}
	if kind == "discard" {
		kind = "abort"
	}
	report, err := c.request(ctx, id, epoch, dto.Probe{Kind: kind, Migrate: &dto.MigrateOrder{ID: x.ID, Subject: x.Subject, TargetEndpoint: endpoint, ImportToken: token}})
	if report.Missing || report.Failed {
		msg := report.Error
		if msg == "" {
			msg = "workspace missing or unavailable"
		}
		return report, sandbox.Conflict("migration_failed", msg)
	}
	return report, err
}

func (c *Controller) finishMigration(ctx context.Context, x Migration) error {
	switch x.Phase {
	case Committed:
		if _, err := c.moveProbe(ctx, x, "activate", "", ""); err != nil {
			return err
		}
		if _, err := c.moveProbe(ctx, x, "retire", "", ""); err != nil {
			return err
		}
	case Aborting:
		_, srcErr := c.moveProbe(ctx, x, "abort", "", "")
		_, dstErr := c.moveProbe(ctx, x, "discard", "", "")
		if err := errors.Join(srcErr, dstErr); err != nil {
			return err
		}
	default:
		return errors.New("migration has no decision")
	}
	return c.store.ForgetMigration(ctx, x)
}

// RecoverMigrations resolves abandoned copies and retries interrupted decisions.
func (c *Controller) RecoverMigrations(ctx context.Context) error {
	rows, err := c.store.PendingMigrations(ctx, time.Now())
	if err != nil {
		return err
	}
	var failures []error
	for _, x := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if x.Phase == Copying {
			x.Phase = Aborting
			if err := c.store.DecideMigration(ctx, x, "", "", 0); err != nil {
				failures = append(failures, err)
				continue
			}
		}
		retry, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := c.finishMigration(retry, x)
		cancel()
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (c *Controller) mintImportToken(signing *signingKeys, dst NodeMeta, a Assignment, id, actor string) (string, error) {
	now := time.Now().UTC().Truncate(time.Second)
	payload := claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    c.id,
			Subject:   a.Subject,
			Audience:  jwt.ClaimStrings{dst.ID},
			ID:        id,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(2 * time.Minute)),
		},
		Purpose:   "workspace_import",
		Parent:    actor,
		Namespace: a.Namespace, Group: a.Group,
		Epoch:  dst.Epoch,
		Volume: dst.VolumeID,
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, payload)
	tok.Header["typ"] = "runbox-access+jwt"
	tok.Header["kid"] = signing.id
	return tok.SignedString(signing.key)
}

// Cluster workload monitoring

type sample struct {
	NodeEpochTarget
	dto.Report
}

func (s sample) owns(a Assignment) bool {
	return a.Subject != "" && a.NodeID == s.NodeID && a.Epoch == s.Epoch
}

func (c *Controller) samples(ctx context.Context, queries map[NodeEpochTarget]dto.Probe) ([]sample, bool) {
	ctx, cancel := context.WithTimeout(ctx, observationTimeout)
	defer cancel()
	results := make(chan sample, len(queries))
	for t, q := range queries {
		go func(target NodeEpochTarget, query dto.Probe) {
			report, err := c.request(ctx, target.NodeID, target.Epoch, query)
			if err != nil {
				report = dto.Report{Failed: true}
			}
			results <- sample{NodeEpochTarget: target, Report: report}
		}(t, q)
	}
	var rows []sample
	partial := false
	for range queries {
		row := <-results
		partial = partial || row.Partial
		if !row.Failed && !row.Missing {
			rows = append(rows, row)
		}
	}
	return rows, partial || len(rows) != len(queries)
}

func (c *Controller) owners(ctx context.Context, scope MonitorScope, samples []sample) (map[string]Assignment, error) {
	keys := make(map[string]bool)
	for _, s := range samples {
		for k := range s.Usage {
			if sandbox.ValidKey(k) {
				keys[k] = true
			}
		}
		for _, task := range s.Tasks {
			if sandbox.ValidKey(task.IdentityHash) {
				keys[task.IdentityHash] = true
			}
		}
	}
	list := make([]string, 0, len(keys))
	for k := range keys {
		list = append(list, k)
	}
	return c.store.AssignmentsForSubjects(ctx, scope, list)
}

func (c *Controller) PreviewCleanup(ctx context.Context, seconds int) (sandbox.CleanupPreview, error) {
	result := sandbox.CleanupPreview{RetentionSeconds: seconds}
	nodes, err := c.store.ListMonitorNodes(ctx)
	if err != nil {
		return result, err
	}
	queries := make(map[NodeEpochTarget]dto.Probe, len(nodes))
	for _, n := range nodes {
		queries[NodeEpochTarget{n.ID, n.Epoch}] = dto.Probe{Kind: "cleanup", RetentionSeconds: seconds}
	}
	reports, partial := c.samples(ctx, queries)
	result.Partial = partial
	for _, r := range reports {
		p := r.Preview
		if p == nil || p.RetentionSeconds != seconds || p.Eligible < 0 || p.Active < 0 || p.Eligible > 100001 || p.Active > 100001 {
			result.Partial = true
			continue
		}
		result.Eligible += p.Eligible
		result.Active += p.Active
	}
	return result, nil
}

func (c *Controller) Monitor(ctx context.Context, scope MonitorScope, kind string) (contract.MonitorResult, error) {
	var out contract.MonitorResult
	queries := map[NodeEpochTarget]dto.Probe{}
	type groupNS struct{ group, namespace string }
	names := map[groupNS]sandbox.NamespaceInfo{}
	if kind == "namespaces" {
		counts, err := c.store.NamespaceAssignmentCounts(ctx, scope)
		if err != nil {
			return out, err
		}
		for _, row := range counts {
			queries[NodeEpochTarget{row.NodeID, row.Epoch}] = dto.Probe{Kind: kind}
			info := names[groupNS{row.GroupName, row.Namespace}]
			info.Group = row.GroupName
			info.Namespace = row.Namespace
			info.Identities += row.Total
			names[groupNS{row.GroupName, row.Namespace}] = info
		}
	} else {
		targets, err := c.store.DistinctAssignedTargets(ctx, scope)
		if err != nil {
			return out, err
		}
		for _, t := range targets {
			queries[t] = dto.Probe{Kind: kind}
		}
	}
	samples, partial := c.samples(ctx, queries)
	owners, err := c.owners(ctx, scope, samples)
	if err != nil {
		return out, err
	}
	out.Overview = sandbox.Overview{Partial: partial, ObservedAt: time.Now().UTC()}
	out.Tasks = []sandbox.TaskInfo{}
	for _, s := range samples {
		for k, u := range s.Usage {
			a := owners[k]
			if !s.owns(a) || u.Running < 0 || u.Queued < 0 || u.Jobs < 0 {
				continue
			}
			out.Overview.Running += u.Running
			out.Overview.Queued += u.Queued
			out.Overview.RunningJobs += u.Jobs
			if u.Running > 0 {
				out.Overview.ActiveIdentities++
			}
			if info, ok := names[groupNS{a.Group, a.Namespace}]; ok {
				info.Running += u.Running
				info.Queued += u.Queued
				if u.Running > 0 {
					admission.Accumulate(&info.Usage, u.Consumption)
				}
				names[groupNS{a.Group, a.Namespace}] = info
			}
		}
		if kind == "tasks" {
			for _, row := range s.Tasks {
				a := owners[row.IdentityHash]
				if task, ok := qualifyTask(row, a); s.owns(a) && ok {
					out.Tasks = append(out.Tasks, task)
				}
			}
		}
	}
	sort.Slice(out.Tasks, func(i, j int) bool { return out.Tasks[i].StartedAt.After(out.Tasks[j].StartedAt) })
	out.Namespaces = make([]sandbox.NamespaceInfo, 0, len(names))
	for _, info := range names {
		out.Namespaces = append(out.Namespaces, info)
	}
	sort.Slice(out.Namespaces, func(i, j int) bool {
		if out.Namespaces[i].Group != out.Namespaces[j].Group {
			return out.Namespaces[i].Group < out.Namespaces[j].Group
		}
		return out.Namespaces[i].Namespace < out.Namespaces[j].Namespace
	})
	return out, nil
}

func (c *Controller) Identities(ctx context.Context, scope MonitorScope, after string, limit int) (sandbox.IdentityPage, error) {
	out := sandbox.IdentityPage{Identities: []sandbox.IdentityInfo{}}
	rows, err := c.store.AssignmentPage(ctx, scope, after, limit+1)
	if err != nil {
		return out, err
	}
	if len(rows) > limit {
		out.Next = rows[limit-1].Subject
		rows = rows[:limit]
	}
	queries := map[NodeEpochTarget]dto.Probe{}
	for _, a := range rows {
		t := NodeEpochTarget{a.NodeID, a.Epoch}
		q := queries[t]
		q.Kind = "identities"
		q.Subjects = append(q.Subjects, a.Subject)
		queries[t] = q
	}
	samples, partial := c.samples(ctx, queries)
	out.Partial = partial
	byNode := map[NodeEpochTarget]map[string]dto.Usage{}
	for _, s := range samples {
		byNode[s.NodeEpochTarget] = s.Usage
	}
	for _, a := range rows {
		u, ok := byNode[NodeEpochTarget{a.NodeID, a.Epoch}][a.Subject]
		if !ok || u.Running < 0 || u.Queued < 0 {
			u = dto.Usage{}
			ok = false
			out.Partial = true
		}
		out.Identities = append(out.Identities, sandbox.IdentityInfo{
			Group:        a.Group,
			NodeID:       a.NodeID,
			Namespace:    a.Namespace,
			IdentityHash: a.Subject,
			CreatedAt:    a.CreatedAt,
			LastSeenAt:   u.Seen,
			Workload:     u.Workload,
			Unavailable:  !ok,
		})
	}
	return out, nil
}

func qualifyTask(row sandbox.TaskInfo, a Assignment) (sandbox.TaskInfo, bool) {
	if a.Subject == "" || row.IdentityHash != a.Subject || row.Namespace != a.Namespace || row.StartedAt.IsZero() {
		return sandbox.TaskInfo{}, false
	}
	if node, _, _, ok := sandbox.TaskReference(row.ID); !ok || node != "" {
		return sandbox.TaskInfo{}, false
	}
	switch row.Status {
	case "running", "succeeded", "failed", "timed_out", "canceled":
	default:
		return sandbox.TaskInfo{}, false
	}
	row.Group = a.Group
	row.NodeID, row.JobID = a.NodeID, row.ID
	row.ID = a.NodeID + "." + a.Subject + "." + row.ID
	return row, true
}

func (c *Controller) StopTask(ctx context.Context, scope MonitorScope, id, actor, requestID string) (sandbox.TaskInfo, error) {
	var empty sandbox.TaskInfo
	node, subject, job, ok := sandbox.TaskReference(id)
	missing := sandbox.NotFound("task not found")
	if !ok || node == "" {
		return empty, missing
	}
	a, err := c.store.FindScopedAssignment(ctx, scope, subject, node)
	if err != nil {
		return empty, err
	}
	var ns []string
	if a.Namespace != "" {
		ns = []string{a.Namespace}
	}
	if err := c.store.RecordAudit(ctx, actor, requestID, "task.stop.request", id, ns); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, observationTimeout)
	defer cancel()
	r, err := c.request(ctx, a.NodeID, a.Epoch, dto.Probe{
		Kind: "stop",
		Stop: &dto.StopRequest{Subject: subject, Namespace: a.Namespace, ID: job, Actor: actor, Request: requestID},
	})
	if err != nil {
		return empty, err
	}
	if r.Missing {
		return empty, missing
	}
	if len(r.Tasks) != 1 {
		return empty, notReady()
	}
	task, ok := qualifyTask(r.Tasks[0], a)
	if !ok || task.ID != id || task.Status == "running" {
		return empty, notReady()
	}
	return task, nil
}

func (c *Controller) AdminFile(ctx context.Context, scope MonitorScope, req transfercontract.AdminFileRequest, actor, requestID string) (transfercontract.AdminFileResult, error) {
	var empty transfercontract.AdminFileResult
	key := req.Key
	owners, err := c.store.AssignmentsForSubjects(ctx, scope, []string{key})
	if err != nil {
		return empty, err
	}
	a, ok := owners[key]
	if !ok {
		return empty, sandbox.NotFound("workspace not found")
	}
	var ns []string
	if a.Namespace != "" {
		ns = []string{a.Namespace}
	}
	if req.Transfer != nil && a.NodeID != c.localNodeID {
		node, err := c.store.GetNode(ctx, a.NodeID)
		if err != nil || node.Epoch != a.Epoch || node.Endpoint == "" || (node.Status != Ready && node.Status != Draining) {
			return empty, notReady()
		}
		req.Transfer.Endpoint = node.Endpoint
	}
	if err := c.store.RecordAudit(ctx, actor, requestID, req.Action(), key, ns); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, observationTimeout)
	defer cancel()
	r, err := c.request(ctx, a.NodeID, a.Epoch, dto.Probe{Kind: "workspace_file", File: &req})
	if err != nil || r.Failed {
		return empty, sandbox.NewError(503, "unavailable", "workspace node unavailable")
	}
	switch r.FileStatus {
	case 400:
		return empty, sandbox.BadRequest("invalid workspace path")
	case 403:
		return empty, sandbox.Forbidden("workspace permission denied")
	case 409:
		return empty, sandbox.NewError(409, "conflict", "workspace busy")
	case 413:
		return empty, sandbox.TooLarge("file exceeds the editor limit")
	case 415:
		return empty, sandbox.UnsupportedMediaType("expected UTF-8 text without NUL bytes")
	}
	if r.Missing || r.File == nil {
		return empty, sandbox.NotFound("workspace path not found")
	}
	if req.Transfer != nil {
		if r.File.Transfer == nil || !strings.HasPrefix(r.File.Transfer.URL, req.Transfer.Endpoint+"/v1/path?") {
			return empty, notReady()
		}
		return transfercontract.AdminFileResult{Transfer: r.File.Transfer}, nil
	}
	return *r.File, nil
}

func (c *Controller) Insights(ctx context.Context, q monitor.Query) (sandbox.Insights, error) {
	scope := MonitorScope{Groups: q.Groups, Namespaces: q.Namespaces}
	out := q.Empty()
	rows, err := c.store.NamespaceAssignmentCounts(ctx, scope)
	if err != nil {
		return out, err
	}
	targets := map[NodeEpochTarget]dto.Probe{}
	for _, r := range rows {
		out.Workspaces += r.Total
		targets[NodeEpochTarget{r.NodeID, r.Epoch}] = dto.Probe{Kind: "insights", Query: &q}
	}
	if q.Machines {
		nodes, err := c.store.ListMonitorNodes(ctx)
		if err != nil {
			return out, err
		}
		for _, n := range nodes {
			targets[NodeEpochTarget{n.ID, n.Epoch}] = dto.Probe{Kind: "insights", Query: &q}
		}
	}
	samples, partial := c.samples(ctx, targets)
	out.Partial = partial
	for _, s := range samples {
		q.Merge(&out, s.NodeID, s.Insights)
	}
	sort.Slice(out.Machines, func(i, j int) bool { return out.Machines[i].NodeID < out.Machines[j].NodeID })
	return out, nil
}
