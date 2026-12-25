package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/infrastructure/cache"
	"github.com/xy200303/runbox/internal/node"
	"github.com/xy200303/runbox/internal/pool"
	"github.com/xy200303/runbox/internal/runner"
	"github.com/xy200303/runbox/internal/server"
	"github.com/xy200303/runbox/internal/settings"
	"github.com/xy200303/runbox/internal/store"
)

// run owns the service resources. Shutdown drains requests and stops the
// workspace sweeper before the identity database is closed.
func run(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	state := filepath.Join(cfg.Root, "state")
	var r *runner.Runner
	var database *store.Store
	var err error
	var cacheScope string
	if cfg.Role == config.Controller {
		if _, e := os.Lstat(filepath.Join(cfg.Root, ".runbox-volume")); !os.IsNotExist(e) {
			return errors.New("controller requires a separate state volume")
		}
		if err = os.MkdirAll(state, 0700); err != nil {
			return err
		}
		info, e := os.Lstat(state)
		if e != nil || !info.IsDir() || os.Chmod(state, 0700) != nil {
			return errors.New("cannot secure controller state")
		}
		if cfg.DBDriver == "postgres" {
			database, err = store.OpenPostgres(cfg.DBDSN)
			if err != nil {
				return err
			}
			defer database.Close()
			var occupied bool
			if database.DB().Raw("SELECT to_regclass('volume_bindings') IS NOT NULL OR to_regclass('identities') IS NOT NULL").Scan(&occupied).Error != nil || occupied {
				return errors.New("controller requires a private PostgreSQL database")
			}
		} else {
			database, err = store.Open(filepath.Join(state, "controller.db"))
			if err != nil {
				return err
			}
			defer database.Close()
		}
		cacheScope = "controller:" + cfg.ControllerURL
	} else {
		r, err = runner.Open(cfg.Runner, cfg.Persistence, logger)
		if err != nil {
			return fmt.Errorf("initialize runner: %w", err)
		}
		defer r.Close()
		database = r.State()
		cacheScope = database.VolumeID()
		if cfg.Role != config.Worker && database.DB().Migrator().HasTable("local_members") {
			return errors.New("worker volumes cannot be started in standalone mode")
		}
	}
	var ephemeral cache.Cache
	if cfg.CacheDriver == "redis" {
		pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		ephemeral, err = cache.Redis(pingCtx, cfg.RedisURL, cacheScope)
		cancel()
		if err != nil {
			return fmt.Errorf("initialize Redis: %w", err)
		}
	} else {
		ephemeral = cache.Memory()
	}
	defer ephemeral.Close()
	cfg.DBDSN, cfg.RedisURL = "", ""

	listener, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	var tokens *auth.Service
	var ctrl *node.Controller
	var policy *settings.Service
	// Authentication owns the audit table used during cluster bootstrap.
	if cfg.Role != config.Worker {
		tokens, err = auth.Open(database.DB(), auth.Bootstrap{
			BusinessToken: cfg.Token, AdminEnabled: cfg.AdminEnabled, AdminToken: cfg.AdminToken, StateDir: state,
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
	if cfg.Role == config.Controller {
		policy, err = settings.Open(database.DB(), cfg.GatewayLimits())
		if err != nil {
			return err
		}
		ctrl, err = node.OpenController(database.DB(), ephemeral, policy, cfg.Cluster, state)
		if err != nil {
			return err
		}
	} else if cfg.Role == config.Primary {
		policy = r.Settings()
		ctrl, err = node.OpenController(database.DB(), ephemeral, policy, cfg.Cluster, state)
		if err != nil {
			return err
		}
	}
	cfg.Token, cfg.AdminToken = "", ""
	var poolMgr *pool.Manager
	if r != nil && cfg.Pool.Enabled {
		poolMgr, err = pool.Open(pool.Options{
			PoolConfig:    cfg.Pool,
			WorkspacesDir: r.WorkspacesDir(),
			Logger:        logger,
		})
		if err != nil {
			return fmt.Errorf("initialize container pool: %w", err)
		}
		defer poolMgr.Close()
	}
	app := server.New(cfg, r, tokens, ephemeral, logger)
	if poolMgr != nil {
		app.BindPool(poolMgr)
	}
	if ctrl != nil {
		app.BindController(database, policy, ctrl)
	}
	var localNode *node.LocalNode
	if cfg.Role == config.Primary {
		var bridge node.PoolBridge
		if poolMgr != nil {
			bridge = poolMgr
		}
		localNode, err = ctrl.EnableLocalNode(ctx, cfg.AdvertiseURL, cfg.Schedulable, r, bridge, app.Features(), cfg.Root, cfg.Version)
		if err != nil {
			return fmt.Errorf("enable primary local node: %w", err)
		}
		app.BindLocalNode(localNode)
	}
	var worker *node.Worker
	if cfg.Role == config.Worker {
		worker, err = app.RegisterWorker(ctx, cfg)
		if err != nil {
			return err
		}
	}
	cfg.RestoreToken = ""
	cfg.JoinKey, cfg.JoinToken = "", ""
	var admin net.Listener
	if cfg.AdminEnabled {
		admin, err = net.Listen("tcp", cfg.AdminAddr)
		if err != nil {
			return fmt.Errorf("management listener: %w", err)
		}
		defer admin.Close()
		stopLocal, err := localControl(state, tokens, ctrl)
		if err != nil {
			return fmt.Errorf("local recovery: %w", err)
		}
		defer stopLocal()
		logger.Info("management enabled", "addr", admin.Addr().String())
	}
	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// Large uploads and downloads can legitimately run longer than a
		// command. Put slow-client protection in the reverse proxy instead of
		// imposing a fixed body timeout here.
		ReadTimeout:    0,
		WriteTimeout:   0,
		IdleTimeout:    2 * time.Minute,
		MaxHeaderBytes: 1 << 20,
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
				auth.ExpireBootstrap(state)
				if err := tokens.Flush(); err != nil {
					logger.Warn("flush token activity", "error", err)
				}
			}
		}
	}()
	sweepDone := make(chan struct{})
	go func() {
		defer close(sweepDone)
		if r == nil {
			return
		}
		sweepLoop(sweepCtx, r, cfg.SweepInterval, logger, worker)
	}()
	logger.Info("runboxd starting",
		"version", cfg.Version, "role", cfg.Role,
		"addr", listener.Addr().String(),
		"root", cfg.Root,
		"max_concurrency", cfg.MaxConcurrency,
		"tls", cfg.TLSCert != "",
	)

	if worker != nil {
		completed := make(chan error, 1)
		go func() {
			failure := worker.Run(sweepCtx, logger)
			if failure != nil {
				// Expiry fences ongoing I/O immediately, bypassing the usual drain period.
				_ = httpServer.Close()
				r.Fence()
			}
			completed <- failure
		}()
		err = serve(sweepCtx, httpServer, listener, cfg, logger)
		stopSweep()
		err = errors.Join(err, <-completed)
	} else if admin == nil {
		err = serve(sweepCtx, httpServer, listener, cfg, logger)
	} else {
		adminServer := &http.Server{Handler: app.AdminHandler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 32 << 10}
		results := make(chan error, 2)
		go func() { results <- serve(sweepCtx, httpServer, listener, cfg, logger) }()
		go func() { results <- serve(sweepCtx, adminServer, admin, cfg, logger) }()
		err = <-results
		stopSweep()
		err = errors.Join(err, <-results)
	}
	stopSweep()
	<-maintenanceDone
	<-sweepDone
	return err
}

func sweepLoop(ctx context.Context, r *runner.Runner, interval time.Duration, logger *slog.Logger, worker *node.Worker) {
	gateway := r.Settings().Admission()
	current := func() time.Duration {
		if seconds := gateway.Snapshot().SweepIntervalSeconds; seconds > 0 {
			return time.Duration(seconds) * time.Second
		}
		return interval
	}
	ticker := time.NewTicker(current())
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-gateway.ScheduleChanged():
			ticker.Reset(current())
		case <-ticker.C:
			if worker != nil && !worker.Ready() {
				continue
			}
			swept, err := r.Sweep(ctx)
			if err != nil && !errors.Is(err, context.Canceled) {
				logger.Warn("workspace sweep failed", "error", err)
				continue
			}
			if swept > 0 {
				logger.Info("workspace sweep finished", "removed", swept)
			}
		}
	}
}
