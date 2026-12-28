package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/shared/docker"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func (m *Manager) selectRuntime(tier, requested string) string {
	m.stateMu.RLock()
	gvisorOK := m.gvisorAvailable
	gvisorRT := m.gvisorRuntime
	m.stateMu.RUnlock()

	want := requested
	if want == "" {
		if tier == sandbox.IsolationEphemeral {
			want = m.opts.PoolConfig.EphemeralRuntime
		} else {
			want = m.opts.PoolConfig.DefaultRuntime
		}
	}
	if want == sandbox.RuntimeRunsc {
		if gvisorOK {
			return gvisorRT
		}
		return sandbox.RuntimeRunc
	}
	return sandbox.RuntimeRunc
}

func newID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

func (m *Manager) overridesForSpace(sp SpacePoolSpec) containerOverrides {
	m.stateMu.RLock()
	defImage := m.opts.PoolConfig.Image
	m.stateMu.RUnlock()
	return containerOverrides{
		group:    sp.Group,
		image:    ResolveSandboxImage(sp.Image, defImage),
		cpus:     sp.CPUs,
		memoryMB: sp.MemoryMB,
		pids:     sp.PIDs,
	}
}

func (m *Manager) spawnInstance(
	ctx context.Context,
	tier, poolKey, tenantMode, subject, workspaceDir, runtime string,
	oneShot, netNone bool,
	netMode string,
	tempWorkspace string,
	idleTTL time.Duration,
	ov containerOverrides,
) (*instance, error) {
	if err := m.Ready(); err != nil {
		return nil, sandbox.NewError(http.StatusServiceUnavailable, "pool_not_ready", err.Error())
	}
	cid := newID("ctr_")
	m.stateMu.RLock()
	defaultImage := m.opts.PoolConfig.Image
	useDockerDial := m.useDockerDial
	m.stateMu.RUnlock()

	image := ov.image
	if image == "" {
		image = defaultImage
	}
	if err := m.ensureCustomImage(ctx, image); err != nil {
		return nil, sandbox.NewError(http.StatusServiceUnavailable, "space_image_error", err.Error())
	}

	cpus := ov.cpus
	if cpus <= 0 {
		cpus = m.opts.PoolConfig.ContainerCPUs
	}
	memMB := ov.memoryMB
	if memMB <= 0 {
		memMB = m.opts.PoolConfig.ContainerMemMB
	}
	pids := ov.pids
	if pids <= 0 {
		pids = m.opts.PoolConfig.ContainerPIDs
	}

	var sharedBind string
	if m.opts.Assets != nil && (!oneShot || subject != "" || ov.group != "") {
		group := ov.group
		if group == "" {
			group = "default"
		}
		var err error
		sharedBind, err = m.opts.Assets.BindRoot(group)
		if err != nil {
			return nil, err
		}
	}
	var sockDir, sockPath string
	if !useDockerDial {
		sockDir = filepath.Join(m.opts.PoolConfig.SocketRoot, cid)
		if err := os.MkdirAll(sockDir, 0700); err != nil {
			return nil, err
		}
		sockPath = filepath.Join(sockDir, "exec.sock")
	}

	dockerID, err := m.docker.CreateAndStart(ctx, docker.ContainerSpec{
		Name:          "runbox-" + tier + "-" + strings.TrimPrefix(cid, "ctr_"),
		ContainerID:   cid,
		Scope:         m.opts.WorkspacesDir,
		Image:         image,
		Tier:          tier,
		TenantMode:    tenantMode,
		Subject:       subject,
		OneShot:       oneShot,
		UseDockerDial: useDockerDial,
		WorkspaceBind: workspaceDir,
		SharedBind:    sharedBind,
		SocketDirBind: sockDir,
		Runtime:       runtime,
		NetworkNone:   netNone,
		NetworkMode:   netMode,
		CPUs:          cpus,
		MemoryMB:      memMB,
		PIDs:          pids,
	})
	if err != nil {
		if sockDir != "" {
			_ = os.RemoveAll(sockDir)
		}
		return nil, err
	}

	var transport *http.Transport
	if useDockerDial {
		transport = newDockerExecTransport(m.docker, dockerID, "/run/runbox-sock/exec.sock")
	} else {
		transport = newSocketTransport(sockPath)
	}
	ctrlClient := &http.Client{Transport: transport, Timeout: 8 * time.Second}
	inst := &instance{
		image: image, runtime: runtime,
		id:            cid,
		dockerID:      dockerID,
		tier:          tier,
		poolKey:       poolKey,
		tenantMode:    tenantMode,
		subject:       subject,
		oneShot:       oneShot,
		socketDir:     sockDir,
		socketPath:    sockPath,
		tempWorkspace: tempWorkspace,
		transport:     transport,
		controlClient: ctrlClient,
		idleTTL:       idleTTL,
	}
	inst.touch()

	if err := m.waitReady(ctx, inst); err != nil {
		m.destroyInstance(context.Background(), inst)
		return nil, err
	}
	m.instances.Store(inst.id, inst)
	return inst, nil
}

func (m *Manager) waitReady(ctx context.Context, inst *instance) error {
	waitCtx, cancel := context.WithTimeout(ctx, m.opts.ReadyTimeout)
	defer cancel()
	delay := 15 * time.Millisecond
	for {
		req, _ := http.NewRequestWithContext(waitCtx, http.MethodGet, "http://unix/ready", nil)
		resp, err := inst.controlClient.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-waitCtx.Done():
			return sandbox.NewError(http.StatusServiceUnavailable, "container_timeout", "sandbox container did not become ready in time")
		case <-time.After(delay):
			delay = min(150*time.Millisecond, delay*2)
		}
	}
}

func (m *Manager) destroyInstance(ctx context.Context, inst *instance) {
	if inst == nil {
		return
	}
	if _, ok := m.instances.LoadAndDelete(inst.id); ok && m.ctx.Err() == nil {
		// The last request can finish between two Admin polls, particularly
		// on one-shot sandboxes. Collect the final delta before Docker removal.
		ctxRead, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
		m.readInstance(ctxRead, inst, true)
		cancel()
	}
	inst.transport.CloseIdleConnections()
	_ = m.docker.RemoveContainer(ctx, inst.dockerID)
	if inst.socketDir != "" {
		_ = os.RemoveAll(inst.socketDir)
	}
	if inst.tempWorkspace != "" {
		_ = os.RemoveAll(inst.tempWorkspace)
	}
}
