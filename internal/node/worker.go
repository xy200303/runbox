package node

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"github.com/xy200303/runbox/internal/audit"
	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/identity"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/internal/runner"
	"github.com/xy200303/runbox/sdk/go"
)

// The only secret persisted by workers is their own node token, protected
// by the same service-only SQLite directory as the UID mappings.
type localMember struct {
	Slot          int `gorm:"primaryKey;autoIncrement:false"`
	Membership    `gorm:"embedded"`
	RestoreDigest string
	Controller    string
	Endpoint      string
	VolumeID      string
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

// PoolBridge connects node membership with an optional host Docker container pool.
type PoolBridge interface {
	Stats() sandbox.PoolStats
	Tasks(ctx context.Context, allows func(namespace string) bool) []sandbox.TaskInfo
	StopTask(ctx context.Context, jobID string, allows func(namespace, key string) bool) (sandbox.TaskInfo, error)
	PublishPolicy(ctx context.Context, scope resource.Scope, values sandbox.PolicyValues)
	EvictIdentity(ctx context.Context, key string, uid int, force bool) error
}

type Worker struct {
	local               localMember
	client              http.Client
	runner              *runner.Runner
	pool                PoolBridge
	root, boot, version string
	features            map[string]bool
	current             atomic.Pointer[snapshot]
	leases              sync.Map
	reports             sync.WaitGroup
}

func (w *Worker) SetPool(p PoolBridge) { w.pool = p }

func OpenWorker(ctx context.Context, r *runner.Runner, opts config.Config, features map[string]bool) (*Worker, error) {
	w := &Worker{runner: r, root: opts.Root, features: features, version: opts.Version, boot: rand.Text(),
		client: http.Client{Timeout: 9 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	db := r.State().DB()
	if db.Migrator().HasTable(&auth.Token{}) {
		return nil, errors.New("cannot start a worker on a standalone authentication volume")
	}
	if err := db.AutoMigrate(&localMember{}, &audit.Event{}); err != nil {
		return nil, errors.New("cannot initialize worker state")
	}
	volume := r.State().VolumeID()
	err := db.First(&w.local, "slot = ?", 1).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, errors.New("cannot read worker membership")
	}
	existing := err == nil
	if existing && (w.local.Controller != opts.ControllerURL || w.local.VolumeID != volume) {
		return nil, errors.New("saved worker identity does not match controller or volume")
	}
	restore := opts.RestoreToken != "" && (!existing || w.local.RestoreDigest != digest(opts.RestoreToken))
	if existing && !restore {
		if w.local.Controller != opts.ControllerURL || w.local.Endpoint != opts.AdvertiseURL || w.local.VolumeID != volume || w.local.NodeToken == "" || !sandbox.ValidNamespace(w.local.NodeID) {
			return nil, errors.New("saved worker identity does not match controller, endpoint or volume")
		}
		return w, nil
	}
	credential := opts.JoinToken
	if restore {
		credential = opts.RestoreToken
	}
	if credential == "" {
		return nil, errors.New("RUNBOX_JOIN_TOKEN is required for first worker registration")
	}
	w.local = localMember{Slot: 1, Controller: opts.ControllerURL, Endpoint: opts.AdvertiseURL, VolumeID: volume}
	if restore {
		w.local.RestoreDigest = digest(credential)
	}
	req := Registration{Restore: restore, Endpoint: opts.AdvertiseURL, VolumeID: volume, Version: opts.Version, Features: features}
	if err := w.post(ctx, "/cluster/v1/nodes/join", credential, req, &w.local.Membership); err != nil {
		return nil, fmt.Errorf("register worker: %w", err)
	}
	if !sandbox.ValidNamespace(w.local.NodeID) || w.local.NodeToken == "" || w.local.ClusterID == "" || w.local.Epoch == "" {
		return nil, errors.New("incomplete node registration")
	}
	if db.Save(&w.local).Error != nil {
		return nil, errors.New("cannot persist membership, verify registration on controller")
	}
	return w, nil
}

func (w *Worker) post(ctx context.Context, path, token string, body, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.local.Controller+path, bytes.NewReader(data))
	if err != nil {
		return errors.New("invalid controller endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.client.Do(req)
	if err != nil {
		return errors.New("controller connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("controller returned HTTP %d", resp.StatusCode)
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out) != nil {
		return errors.New("malformed controller response")
	}
	return nil
}

func (w *Worker) Ready() bool {
	s := w.current.Load()
	return s != nil && s.ready && time.Now().Before(s.until)
}

func (w *Worker) sync(ctx, lifecycle context.Context, received []Acknowledgement) ([]Acknowledgement, time.Duration, error) {
	state := w.current.Load()
	gateway := w.runner.Settings().Admission()
	limits := gateway.Snapshot()
	healthy := state != nil && w.runner.Ready(ctx) == nil
	var poolStats *sandbox.PoolStats
	if w.pool != nil {
		ps := w.pool.Stats()
		poolStats = &ps
	}
	req := Heartbeat{ClusterID: w.local.ClusterID, Endpoint: w.local.Endpoint, VolumeID: w.local.VolumeID, Epoch: w.local.Epoch,
		Boot: w.boot, Version: w.version, Features: w.features, Healthy: healthy, Gateway: limits, Volume: limits.Volume(w.root), Container: resource.Container(), Pool: poolStats, Received: received}
	if state != nil {
		req.KeyID = state.keyID
		req.Revocations = state.revocations
	}
	var policy Policy
	if err := w.post(ctx, "/cluster/v1/nodes/"+w.local.NodeID+"/heartbeat", w.local.NodeToken, req, &policy); err != nil {
		return received, 0, err
	}
	if policy.Status == Pending {
		return nil, time.Second, nil
	}
	if policy.Status != Checking && policy.Status != Ready && policy.Status != Draining {
		return nil, 0, errors.New("invalid node status")
	}
	if len(policy.PublicKey) != ed25519.PublicKeySize || !policy.Expires.After(time.Now()) || policy.Expires.After(time.Now().Add(leaseDuration+5*time.Second)) {
		return nil, 0, errors.New("invalid node lease or clock skew")
	}
	if limits.Limits != policy.Limits {
		if err := gateway.Configure(policy.Limits); err != nil {
			return nil, 0, err
		}
	}
	next := &snapshot{keyID: digest(string(policy.PublicKey)), prior: policy.PriorKey, priorUntil: policy.PriorUntil, revocations: revocationDigest(policy.Revoked), until: policy.Expires, key: policy.PublicKey, ready: healthy && (policy.Status == Ready || policy.Status == Draining), revoked: map[string]bool{}}
	for _, id := range policy.Revoked {
		next.revoked[id] = true
	}
	ack := make([]Acknowledgement, 0, len(policy.Leases))
	for _, a := range policy.Leases {
		if a.NodeID != w.local.NodeID || a.Epoch != w.local.Epoch || !sandbox.ValidKey(a.Subject) || (a.Namespace != "" && !sandbox.ValidNamespace(a.Namespace)) {
			return nil, 0, errors.New("invalid assignment from controller")
		}
		for k, v := range a.Rules {
			if err := resource.ValidateField(k, v); err != nil {
				return nil, 0, errors.New("invalid assignment limits")
			}
		}
		gateway.Publish(resource.Scope{Namespace: a.Namespace, Key: a.Subject}, a.Rules)
		if w.pool != nil {
			w.pool.PublishPolicy(ctx, resource.Scope{Namespace: a.Namespace, Key: a.Subject}, a.Rules)
		}
		w.leases.Store(a.Subject, a.Namespace)
		ack = append(ack, Acknowledgement{Subject: a.Subject, Delivery: a.Delivery, Failed: w.runner.ResourceCapabilities().Check(a.Rules) != nil})
	}
	w.current.Store(next)
	for _, probe := range policy.Probes {
		w.reports.Go(func() { w.report(lifecycle, probe) })
	}
	if !healthy && state != nil {
		return ack, time.Second, nil
	}
	return ack, 0, nil
}

// Run renews only from authenticated replies. Expiry ends the worker process
// so that a partitioned instance cannot continue to serve existing streams.
func (w *Worker) Run(ctx context.Context, log *slog.Logger) error {
	defer w.client.CloseIdleConnections()
	defer w.reports.Wait()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	delay := time.Duration(0)
	backoff := time.Second
	var received []Acknowledgement
	for ctx.Err() == nil {
		turn := ctx
		cancel := func() {}
		if s := w.current.Load(); s != nil {
			if !time.Now().Before(s.until) {
				w.current.Store(nil)
				return errors.New("worker lease expired")
			}
			turn, cancel = context.WithDeadline(ctx, s.until)
		}
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-turn.Done():
				cancel()
				continue
			}
		}
		var err error
		received, delay, err = w.sync(turn, ctx, received)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Warn("worker heartbeat failed", "reason", err.Error())
			delay = backoff
			backoff = min(5*time.Second, backoff*2)
		} else {
			backoff = time.Second
		}
	}
	return nil
}

func (w *Worker) Authorize(ctx context.Context, raw string) (context.Context, auth.Token, error) {
	state := w.current.Load()
	if state == nil || !state.ready || !time.Now().Before(state.until) {
		return ctx, auth.Token{}, notReady()
	}
	p, err := verify(raw, state, w.local.Membership, w.local.VolumeID)
	if err != nil {
		return ctx, auth.Token{}, err
	}
	if state.revoked[p.Parent] {
		return ctx, auth.Token{}, sandbox.Unauthorized("inactive worker grant")
	}
	if !p.Stateless {
		ns, ok := w.leases.Load(p.Subject)
		if !ok || ns != p.Namespace {
			return ctx, auth.Token{}, sandbox.Unauthorized("inactive worker grant")
		}
	}
	ctx, err = identity.WithVerified(ctx, p.Subject, p.Namespace, 0)
	if err != nil {
		return ctx, auth.Token{}, err
	}
	ctx = identity.WithRouteHints(ctx, p.Isolation, p.Stateless)
	grant := auth.Grant{Purpose: auth.Business, Permissions: p.Permissions, ExpiresAt: &p.ExpiresAt.Time}
	if p.Namespace != "" {
		grant.Namespaces = []string{p.Namespace}
	}
	return ctx, auth.Token{ID: p.Parent, Digest: p.Parent, Grant: grant}, nil
}

// AuthorizeImport validates a single-use P2P workspace migration token.
func (w *Worker) AuthorizeImport(raw string) (string, string, error) {
	state := w.current.Load()
	if state == nil || !state.ready || !time.Now().Before(state.until) {
		return "", "", notReady()
	}
	p, err := verifyPurpose(raw, "workspace_import", state, w.local.Membership, w.local.VolumeID)
	if err != nil {
		return "", "", err
	}
	return p.Subject, p.Namespace, nil
}

// A single-use grant is stored locally and was already narrowed by its issuer.
func (w *Worker) CheckTransfer(parent, subject, namespace string) error {
	s := w.current.Load()
	ns, ok := w.leases.Load(subject)
	if s == nil || !s.ready || !time.Now().Before(s.until) || !ok || ns != namespace || s.revoked[parent] {
		return sandbox.Unauthorized("inactive transfer grant")
	}
	return nil
}
