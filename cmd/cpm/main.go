package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"cpm/internal/auth"
	"cpm/internal/caddy"
	"cpm/internal/config"
	"cpm/internal/db"
	"cpm/internal/health"
	"cpm/internal/logs"
	"cpm/internal/models"
	"cpm/internal/web"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "reset-password" {
		os.Exit(resetPassword(os.Args[2:]))
	}
	os.Exit(run())
}

func run() int {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	dbPath := filepath.Join(cfg.DataDir, "cpm.db")
	if err := migrateLegacyDB(filepath.Join(cfg.DataDir, "scpm.db"), dbPath); err != nil {
		log.Fatalf("database: %v", err)
	}
	sqlDB, err := db.Open(dbPath)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer sqlDB.Close()

	store := models.NewStore(sqlDB)
	for key, value := range map[string]string{
		models.KeyCaddyAdminURL:  cfg.CaddyAdminURL,
		models.KeyConfigMode:     cfg.ConfigMode,
		models.KeyConfigDir:      cfg.ConfigDir,
		models.KeyCaddyConfigDir: cfg.CaddyConfigDir,
		models.KeyLogAddress:     cfg.LogAddress,
		models.KeyAccessAddress:  cfg.AccessAddress,
	} {
		if value == "" {
			continue
		}
		if err := store.SetSettingIfEmpty(key, value); err != nil {
			log.Fatalf("settings: %v", err)
		}
	}
	if cfg.AdminListen != "" {
		if err := store.SetSettingIfFresh(models.KeyAdminListen, cfg.AdminListen); err != nil {
			log.Fatalf("settings: %v", err)
		}
	}
	if cfg.DryRun != "" {
		if err := store.SetSetting(models.KeyDryRun, cfg.DryRun); err != nil {
			log.Fatalf("settings: %v", err)
		}
		log.Printf("Dry-run: set to %s by CPM_DRY_RUN", map[string]string{"1": "on", "0": "off"}[cfg.DryRun])
	}

	logStore, err := logs.Open(filepath.Join(cfg.DataDir, "logs"))
	if err != nil {
		log.Fatalf("logs: %v", err)
	}
	defer logStore.Close()
	logStore.Known = func(source string) bool {
		kind, id, ok := logs.SourceHost(source)
		if !ok {
			return false
		}
		_, _, err := store.GetHost(kind, id)
		return err == nil
	}
	collector, err := logs.Listen(cfg.LogListen, cfg.LogAllow, logStore)
	if err != nil {
		log.Printf("logs: collector not started on %s: %v", cfg.LogListen, err)
	} else {
		nets, open := describeAllow(cfg.LogAllow)
		log.Printf("Log collector listening on %s, accepting %s", cfg.LogListen, nets)
		if open {
			log.Printf("WARNING: CPM_LOG_ALLOW lets any address send logs; limit it to the IP of Caddy")
		}
		go collector.Serve()
		defer collector.Close()
	}

	var caddyProc *caddy.Process
	var caddyDone <-chan struct{}
	if len(cfg.CaddyRun) > 0 {
		if path := caddy.ConfigPath(cfg.CaddyRun); path != "" {
			st, err := store.GetSettings()
			if err != nil {
				log.Fatalf("settings: %v", err)
			}
			if err := caddy.EnsureBootstrap(path, st.AdminListen); err != nil {
				log.Fatalf("caddy: %v", err)
			}
		}
		caddyProc, err = caddy.StartProcess(cfg.CaddyRun)
		if err != nil {
			log.Fatalf("%v", err)
		}
		caddyDone = caddyProc.Done()
		log.Printf("Caddy started: %s", strings.Join(cfg.CaddyRun, " "))
	}

	applier := caddy.NewApplier(store)
	applier.SetDataDir(cfg.CaddyDataDir)
	if len(cfg.CaddyRun) > 0 {
		applier.SetVersion(caddy.BinaryVersion(cfg.CaddyRun[0]))
	}
	go func() {
		if caddyProc != nil {
			applier.WaitReachable(10 * time.Second)
		}
		applier.StartupApply()
	}()

	monitor := health.New(store)
	var opts []web.Option
	if cfg.TurnstileOff {
		log.Printf("Turnstile: switched off by CPM_TURNSTILE=off")
		opts = append(opts, web.TurnstileOff())
	}
	handler, err := web.New(store, auth.NewManager(cfg.Secret, store), applier, logStore, monitor, len(cfg.CaddyRun) > 0, opts...)
	if err != nil {
		log.Fatalf("web: %v", err)
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		// No ReadTimeout: it would end uploads and live streams. The handler
		// limits how long it waits for a request body instead.
		IdleTimeout: 2 * time.Minute,
	}
	srv.RegisterOnShutdown(logStore.Hub.Close)
	srv.RegisterOnShutdown(monitor.Close)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go monitor.Start(ctx)
	go web.RunCertCleanup(ctx, store, applier)
	go web.RunGeoIPUpdates(ctx, store, applier)

	go func() {
		log.Printf("Caddy Proxy Manager listening on %s (data: %s)", cfg.Addr, cfg.DataDir)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http: %v", err)
		}
	}()

	exitCode := 0
	select {
	case <-ctx.Done():
	case <-caddyDone:
		if ctx.Err() == nil {
			log.Printf("caddy: stopped unexpectedly: %v", caddyProc.Err())
			exitCode = 1
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	_ = srv.Shutdown(shutdownCtx)
	cancel()
	if caddyProc != nil {
		if err := caddyProc.Stop(10 * time.Second); err != nil {
			log.Printf("caddy: stop: %v", err)
		}
	}
	return exitCode
}

// describeAllow lists the networks for the startup log and reports whether one
// of them covers every address.
func describeAllow(allow []*net.IPNet) (list string, open bool) {
	names := make([]string, 0, len(allow))
	for _, n := range allow {
		names = append(names, n.String())
		if ones, _ := n.Mask.Size(); ones == 0 {
			open = true
		}
	}
	return strings.Join(names, ", "), open
}

// migrateLegacyDB renames the database of the former SCPM name, together with
// its SQLite -wal and -shm files, when no CPM database exists yet.
func migrateLegacyDB(oldPath, newPath string) error {
	if _, err := os.Stat(newPath); err == nil {
		return nil
	}
	if _, err := os.Stat(oldPath); err != nil {
		return nil
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(oldPath + suffix); err == nil {
			if err := os.Rename(oldPath+suffix, newPath+suffix); err != nil {
				return err
			}
		}
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		return err
	}
	log.Printf("Database %s renamed to %s", filepath.Base(oldPath), filepath.Base(newPath))
	return nil
}
