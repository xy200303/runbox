package service

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/shared/docker"
)

// PullImage triggers an immediate image pull and refreshes the warm shared pool.
func (m *Manager) PullImage(ctx context.Context, image string) error {
	m.stateMu.Lock()
	if strings.TrimSpace(image) == "" {
		image = m.opts.PoolConfig.Image
	}
	m.opts.PoolConfig.Image = image
	m.imagePulling = true
	m.imageErr = ""
	m.stateMu.Unlock()

	used, err := m.docker.PullImageWithOptions(ctx, image, docker.PullOptions{
		Mirrors:      m.opts.PoolConfig.ImageMirrors,
		StallTimeout: 45 * time.Second,
	})
	m.stateMu.Lock()
	m.imagePulling = false
	if err != nil {
		m.imageErr = err.Error()
		m.stateMu.Unlock()
		return err
	}
	m.imageReady = true
	m.dockerAvailable = true
	m.stateMu.Unlock()
	if used != "" && used != image {
		m.log.Info("pulled sandbox image via registry mirror", "image", image, "source", used)
	}

	_, release, err := m.ensureSharedPool(ctx, SpacePoolSpec{})
	if err != nil {
		return err
	}
	release()
	m.triggerReplenish()
	return nil
}

func (m *Manager) bootstrapLoop() {
	defer m.wg.Done()
	for m.ctx.Err() == nil {
		if err := m.bootstrapOnce(); err == nil {
			m.warmLoop()
			return
		}
		select {
		case <-m.ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (m *Manager) bootstrapOnce() error {
	if err := m.docker.Ping(m.ctx); err != nil {
		m.stateMu.Lock()
		m.dockerAvailable = false
		m.imageErr = "cannot connect to Docker Engine: " + err.Error()
		m.stateMu.Unlock()
		return err
	}
	daemonInfo, _ := m.docker.InspectDaemon(m.ctx)
	runtimes := daemonInfo.Runtimes
	gvisorRT := ""
	if runtimes["runbox-runsc"] {
		gvisorRT = "runbox-runsc"
	} else if runtimes["runsc"] {
		gvisorRT = "runsc"
	}
	useDockerDial := m.opts.ForceDockerDial || (runtime.GOOS != "linux" && daemonInfo.OSType == "linux")

	m.stateMu.Lock()
	m.dockerAvailable = true
	m.gvisorAvailable = gvisorRT != ""
	m.gvisorRuntime = gvisorRT
	m.useDockerDial = useDockerDial
	image := m.opts.PoolConfig.Image
	m.stateMu.Unlock()

	if orphans, err := m.docker.ListManagedContainers(m.ctx, m.opts.WorkspacesDir); err == nil {
		for _, c := range orphans {
			_ = m.docker.RemoveContainer(m.ctx, c.DockerID)
		}
	}

	exists, err := m.docker.ImageExists(m.ctx, image)
	if err != nil {
		return err
	}
	if !exists {
		if !m.opts.PoolConfig.AutoPull {
			m.stateMu.Lock()
			m.imageErr = fmt.Sprintf("image %s not present locally and auto-pull is disabled", image)
			m.stateMu.Unlock()
			return errors.New("image missing")
		}
		m.log.Info("auto-pulling sandbox image", "image", image)
		if err := m.PullImage(m.ctx, image); err != nil {
			m.log.Warn("sandbox image pull failed", "image", image, "error", err)
			return err
		}
		return nil
	}

	m.stateMu.Lock()
	m.imageReady = true
	m.imageErr = ""
	m.stateMu.Unlock()

	if _, release, err := m.ensureSharedPool(m.ctx, SpacePoolSpec{}); err != nil {
		m.log.Warn("initial shared container warm-up failed", "error", err)
	} else if release != nil {
		release()
	}
	m.triggerReplenish()
	return nil
}

func (m *Manager) ensureCustomImage(ctx context.Context, image string) error {
	m.stateMu.RLock()
	defImage := m.opts.PoolConfig.Image
	m.stateMu.RUnlock()
	if image == "" || image == defImage {
		return nil
	}
	exists, err := m.docker.ImageExists(ctx, image)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	if !m.opts.PoolConfig.AutoPull {
		return fmt.Errorf("space image %s not present locally and auto-pull is disabled", image)
	}
	_, err = m.docker.PullImageWithOptions(ctx, image, docker.PullOptions{
		Mirrors:      m.opts.PoolConfig.ImageMirrors,
		StallTimeout: 45 * time.Second,
	})
	return err
}
