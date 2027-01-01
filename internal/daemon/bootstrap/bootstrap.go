// Package bootstrap owns the lifecycle, listeners, and background workers of runboxd.
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/cache"
	"github.com/xy200303/runbox/internal/daemon/infrastructure/database"
	assetsmodel "github.com/xy200303/runbox/internal/daemon/module/assets/model"
	assetsservice "github.com/xy200303/runbox/internal/daemon/module/assets/service"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	authmodel "github.com/xy200303/runbox/internal/daemon/module/auth/model"
	authservice "github.com/xy200303/runbox/internal/daemon/module/auth/service"
	clustermodel "github.com/xy200303/runbox/internal/daemon/module/cluster/model"
	clusterservice "github.com/xy200303/runbox/internal/daemon/module/cluster/service"
	policymodel "github.com/xy200303/runbox/internal/daemon/module/policy/model"
	policyservice "github.com/xy200303/runbox/internal/daemon/module/policy/service"
	poolcontract "github.com/xy200303/runbox/internal/daemon/module/pool/contract"
	poolservice "github.com/xy200303/runbox/internal/daemon/module/pool/service"
	transferservice "github.com/xy200303/runbox/internal/daemon/module/transfer/service"
	transferworker "github.com/xy200303/runbox/internal/daemon/module/transfer/worker"
	"github.com/xy200303/runbox/internal/daemon/router"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/httpx"
)

// Run wires all daemon domain modules, listeners, and background loops until ctx is canceled.
func Run(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}
	stateDir := filepath.Join(cfg.Root, "state")

	dbStore, err := database.OpenBackend(cfg.Root, cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		return fmt.Errorf("initialize database: %w", err)
	}
	defer dbStore.Close()

	if cfg.Role != config.Worker && clustermodel.HasWorkerMemberTable(dbStore) {
		return errors.New("worker volumes cannot be started in server mode")
	}

	authStore, err := authmodel.New(dbStore)
	if err != nil {
		return fmt.Errorf("initialize auth store: %w", err)
	}
	identities, err := authservice.RestoreRegistry(authStore, false, cfg.UIDMin, cfg.UIDMax, logger)
	if err != nil {
		return fmt.Errorf("initialize identity registry: %w", err)
	}
	defer identities.Close()

	policyStore, err := policymodel.New(dbStore)
	if err != nil {
		return fmt.Errorf("initialize policy store: %w", err)
	}
	policySvc, err := policyservice.Open(policyStore, admission.Limits(cfg.Runner.GatewayLimits()))
	if err != nil {
		return fmt.Errorf("initialize policy service: %w", err)
	}
	defer policySvc.Admission().Close()

	var ephemeral cache.Cache
	if cfg.CacheDriver == "redis" {
		pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		ephemeral, err = cache.Redis(pingCtx, cfg.RedisURL, dbStore.VolumeID())
		cancel()
		if err != nil {
			return fmt.Errorf("initialize Redis: %w", err)
		}
	} else {
		ephemeral = cache.Memory()
	}
	defer ephemeral.Close()
	cfg.DBDSN, cfg.RedisURL = "", ""

	var tokens *authservice.Service
	if cfg.Role != config.Worker {
		tokens, err = authservice.Open(authStore, authservice.Bootstrap{
			MasterToken:   cfg.Token,
			ReadOnlyToken: cfg.ReadOnlyToken,
		})
		if err != nil {
			return fmt.Errorf("initialize authentication: %w", err)
		}
		defer func() {
			if err := tokens.Flush(); err != nil {
				logger.Error("flush token activity", "error", err)
			}
		}()
	}
	cfg.ReadOnlyToken = ""

	var assetStore assetsservice.Store
	if cfg.Role != config.Worker {
		assetStore, err = assetsmodel.New(dbStore.DB())
		if err != nil {
			return fmt.Errorf("initialize asset store: %w", err)
		}
	}
	assets, err := assetsservice.Open(ctx, cfg.Root, assetStore, policySvc.Admission(), cfg.Runner.MaxUploadBytes)
	if err != nil {
		return fmt.Errorf("initialize shared directories: %w", err)
	}
	if tokens != nil {
		tokens.SetGroupDeletionCheck(assets.BeginDelete)
	}
	hostSvc, err := transferservice.Open(transferservice.Options{
		Assets:     assets,
		Runner:     cfg.Runner,
		VolumeID:   dbStore.VolumeID(),
		PingState:  dbStore.Ping,
		Identities: identities,
		Admission:  policySvc.Admission(),
		Cache:      ephemeral,
		Logger:     logger,
	})
	if err != nil {
		return fmt.Errorf("initialize workspace host: %w", err)
	}
	defer hostSvc.Close()

	listener, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	defer listener.Close()

	clusterStore := clustermodel.New(dbStore)
	var ctrl *clusterservice.Controller
	if cfg.IsClusterServer() {
		var tokenAuth authcontract.Authenticator
		if tokens != nil {
			tokenAuth = tokens
		}
		ctrl, err = clusterservice.OpenController(clusterStore, tokenAuth, ephemeral, policySvc, cfg.Cluster, stateDir)
		if err != nil {
			return err
		}
	}
	cfg.Token = ""

	if ctrl != nil {
		ctrl.SetAssets(assets)
	}
	var poolMgr *poolservice.Manager
	var poolContract poolcontract.Manager
	if cfg.Pool.Enabled {
		poolMgr, err = poolservice.Open(poolservice.Options{
			Assets:        assets,
			PoolConfig:    cfg.Pool,
			WorkspacesDir: hostSvc.WorkspacesDir(),
			Logger:        logger,
		})
		if err != nil {
			return fmt.Errorf("initialize container pool: %w", err)
		}
		defer poolMgr.Close()
		poolContract = poolMgr
	}

	app := router.New(router.Dependencies{
		Assets:     assets,
		Config:     cfg,
		Cache:      ephemeral,
		Tokens:     tokens,
		Identities: identities,
		Policy:     policySvc,
		Host:       hostSvc,
		Pool:       poolContract,
		Controller: ctrl,
		PingState:  dbStore.Ping,
		Logger:     logger,
	})

	var localNode *clusterservice.LocalNode
	if cfg.IsClusterServer() && ctrl != nil {
		localNode, err = ctrl.EnableLocalNode(
			ctx,
			cfg.AdvertiseURL,
			cfg.Schedulable,
			hostSvc,
			identities,
			poolContract,
			app.Features(),
			cfg.Root,
			cfg.Version,
		)
		if err != nil {
			return fmt.Errorf("enable cluster local node: %w", err)
		}
		app.BindLocalNode(localNode)
	}

	var worker *clusterservice.Worker
	if cfg.Role == config.Worker {
		worker, err = clusterservice.OpenWorker(
			ctx,
			clusterStore,
			hostSvc,
			identities,
			policySvc,
			cfg,
			app.Features(),
		)
		if err != nil {
			return err
		}
		worker.SetAssets(assets, logger)
		app.BindWorker(worker)
	}
	cfg.JoinToken = ""

	var adminListener net.Listener
	if cfg.AdminEnabled && strings.TrimSpace(cfg.AdminAddr) != "" {
		adminListener, err = net.Listen("tcp", cfg.AdminAddr)
		if err != nil {
			return fmt.Errorf("management listener: %w", err)
		}
		defer adminListener.Close()
		logger.Info("separate management listener enabled", "addr", adminListener.Addr().String())
	}

	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       0,
		WriteTimeout:      0,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}

	sweepCtx, stopSweep := context.WithCancel(ctx)
	defer stopSweep()
	if localNode != nil {
		go localNode.Run(sweepCtx, logger)
	}
	maintenanceDone := make(chan struct{})
	go func() {
		defer close(maintenanceDone)
		if tokens == nil {
			return
		}
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-sweepCtx.Done():
				return
			case <-ticker.C:
				if ctrl != nil {
					if err := ctrl.RecoverMigrations(sweepCtx); err != nil {
						logger.Warn("retry workspace migrations", "error", err)
					}
				}
				if err := tokens.Flush(); err != nil {
					logger.Warn("flush token activity", "error", err)
				}
			}
		}
	}()

	var nodeReady func() bool
	if worker != nil {
		nodeReady = worker.Ready
	}
	sweepDone := make(chan struct{})
	go func() {
		defer close(sweepDone)
		transferworker.RunSweepLoop(sweepCtx, hostSvc, policySvc.Admission(), cfg.SweepInterval, nodeReady, logger)
	}()

	logger.Info("runboxd starting",
		"version", cfg.Version,
		"role", cfg.Role,
		"addr", listener.Addr().String(),
		"admin_single_port", cfg.AdminEnabled && adminListener == nil,
		"root", cfg.Root,
		"tls", cfg.TLSCert != "",
	)

	if worker != nil {
		completed := make(chan error, 1)
		go func() {
			failure := worker.Run(sweepCtx, logger)
			if failure != nil {
				_ = httpServer.Close()
				hostSvc.Fence()
			}
			completed <- failure
		}()
		err = Serve(sweepCtx, httpServer, listener, cfg, logger)
		stopSweep()
		err = errors.Join(err, <-completed)
	} else if adminListener == nil {
		err = Serve(sweepCtx, httpServer, listener, cfg, logger)
	} else {
		// No ReadTimeout: shared-file uploads can stream for longer than any fixed limit.
		adminServer := &http.Server{
			Handler:           app.AdminHandler(),
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       time.Minute,
			MaxHeaderBytes:    32 << 10,
		}
		results := make(chan error, 2)
		go func() { results <- Serve(sweepCtx, httpServer, listener, cfg, logger) }()
		go func() { results <- Serve(sweepCtx, adminServer, adminListener, cfg, logger) }()
		err = <-results
		stopSweep()
		err = errors.Join(err, <-results)
	}
	stopSweep()
	<-maintenanceDone
	<-sweepDone
	return err
}

// Serve keeps request contexts alive while in-flight handlers drain during graceful shutdown.
func Serve(ctx context.Context, srv *http.Server, listener net.Listener, cfg config.Config, log *slog.Logger) error {
	requests, cancelRequests := context.WithCancel(httpx.WithDrainSignal(context.Background(), ctx.Done()))
	defer cancelRequests()
	srv.BaseContext = func(net.Listener) context.Context { return requests }

	done := make(chan error, 1)
	go func() {
		if cfg.TLSCert != "" {
			done <- srv.ServeTLS(listener, cfg.TLSCert, cfg.TLSKey)
		} else {
			done <- srv.Serve(listener)
		}
	}()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		log.Info("shutdown requested")
	}

	deadline, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(deadline); err != nil {
		log.Warn("graceful shutdown timed out; cancelling in-flight requests", "error", err)
		cancelRequests()
		_ = srv.Close()
	}
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
