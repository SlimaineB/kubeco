package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/slim/kubeco/internal/alerts"
	"github.com/slim/kubeco/internal/api"
	"github.com/slim/kubeco/internal/argocd"
	"github.com/slim/kubeco/internal/collector"
	"github.com/slim/kubeco/internal/config"
	"github.com/slim/kubeco/internal/delivery"
	"github.com/slim/kubeco/internal/promproxy"
	"github.com/slim/kubeco/internal/scheduler"
	"github.com/slim/kubeco/internal/storage/clickhouse"
	"github.com/slim/kubeco/internal/version"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "kubeco:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		args = []string{"all"}
	}
	switch args[0] {
	case "version":
		fmt.Println(version.String())
		return nil
	case "server", "collector", "all":
		return runService(args[0], args[1:])
	case "proxy":
		return runProxy(args[1:])
	case "help", "-h", "--help":
		usage()
		return nil
	default:
		usage()
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `kubeco — open source Kubernetes cost analytics

Usage:
  kubeco [all]          run API, collector and alert engine (default)
  kubeco server         run the HTTP API + web UI
  kubeco collector      run the OpenCost collector
  kubeco proxy          run the Prometheus/Mimir gateway
  kubeco version        print version

Flags:
  -config PATH          configuration file (default: $KUBECO_CONFIG or config.yaml)
  -log-level LEVEL      debug, info, warn or error
  -once                 collector only: scrape once and exit
`)
}

func runProxy(args []string) error {
	fs := flag.NewFlagSet("proxy", flag.ContinueOnError)
	configPath := fs.String("config", defaultConfigPath(), "path to config file")
	logLevel := fs.String("log-level", "", "log level override")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	if *logLevel != "" {
		cfg.LogLevel = *logLevel
	}
	logger := newLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	proxy, err := promproxy.New(cfg.PrometheusProxy, logger)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return proxy.Run(ctx)
}

func runService(cmd string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	configPath := fs.String("config", defaultConfigPath(), "path to config file")
	logLevel := fs.String("log-level", "", "log level override")
	once := fs.Bool("once", false, "collect once and exit (collector only)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	if *logLevel != "" {
		cfg.LogLevel = *logLevel
	}
	logger := newLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	store, err := clickhouse.Open(ctx, cfg.ClickHouse)
	if err != nil {
		return err
	}
	defer store.Close()
	logger.Info("clickhouse ready", "database", cfg.ClickHouse.Database)

	argoCfg := cfg.ArgoCD
	storedArgo, found, err := store.GetArgoSettings(ctx)
	if err != nil {
		logger.Warn("argoCD settings load failed", "err", err)
	} else if found && storedArgo.Configured {
		argoCfg = argocd.ConfigFromSettings(storedArgo)
		if argoCfg.Token == "" && argoCfg.TokenFile == "" {
			argoCfg.Token = cfg.ArgoCD.Token
			argoCfg.TokenFile = cfg.ArgoCD.TokenFile
		}
		logger.Info("argoCD settings loaded from database")
	}
	argoManager := argocd.NewManager(argoCfg, logger)
	if argoManager.Enabled() {
		logger.Info("argoCD integration enabled", "url", argoCfg.URL)
	}
	deliveryService, err := newDeliveryService(cfg.Direct, argoManager, logger)
	if err != nil {
		return err
	}

	switch cmd {
	case "server":
		return api.New(cfg.Server, cfg.Collector.Clusters, store, argoManager, deliveryService, cfg.ArgoCD, logger).Run(ctx)
	case "collector":
		col := collector.New(cfg.Collector, store, logger)
		if *once {
			return col.RunOnce(ctx)
		}
		return col.Run(ctx)
	default:
		return runAll(ctx, cfg, store, argoManager, deliveryService, logger)
	}
}

func runAll(ctx context.Context, cfg *config.Config, store *clickhouse.Store, argoManager *argocd.Manager, deliveryService *delivery.Service, logger *slog.Logger) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	errCh := make(chan error, 5)

	server := api.New(cfg.Server, cfg.Collector.Clusters, store, argoManager, deliveryService, cfg.ArgoCD, logger)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := server.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			errCh <- fmt.Errorf("api: %w", err)
		}
	}()

	if len(cfg.Collector.Clusters) > 0 {
		col := collector.New(cfg.Collector, store, logger)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := col.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
				errCh <- fmt.Errorf("collector: %w", err)
			}
		}()
	} else {
		logger.Warn("no collector clusters configured; API will serve existing data only")
	}

	if deliveryService.Enabled() {
		workloadScheduler := scheduler.New(store, deliveryService, logger, time.Minute)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := workloadScheduler.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
				errCh <- fmt.Errorf("scheduler: %w", err)
			}
		}()
		logger.Info("workload scheduler enabled", "providers", deliveryService.Enabled())
	}

	if cfg.Alerts.Enabled {
		engine := alerts.New(cfg.Alerts, store, logger)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := engine.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
				errCh <- fmt.Errorf("alerts: %w", err)
			}
		}()
	}

	logger.Info("kubeco started",
		"addr", cfg.Server.Addr,
		"clusters", len(cfg.Collector.Clusters),
		"alerts", cfg.Alerts.Enabled,
		"argocd", argoManager != nil && argoManager.Enabled(),
		"version", version.String(),
	)

	select {
	case <-ctx.Done():
	case err := <-errCh:
		logger.Error("component failed, shutting down", "err", err)
		cancel()
	}

	wg.Wait()
	logger.Info("kubeco stopped")
	return nil
}

func newDeliveryService(cfg config.DirectConfig, argoManager *argocd.Manager, logger *slog.Logger) (*delivery.Service, error) {
	providers := []delivery.Provider{delivery.NewArgoCDProvider(argoManager)}
	direct, err := delivery.NewDirectProvider(cfg, logger)
	if err != nil {
		return nil, fmt.Errorf("direct provider: %w", err)
	}
	if direct != nil {
		providers = append(providers, direct)
		logger.Info("direct workload provider enabled", "cluster", cfg.ClusterID)
	}
	return delivery.New(providers...), nil
}

func newLogger(level string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn", "warning":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl}))
}

func defaultConfigPath() string {
	if path := os.Getenv("KUBECO_CONFIG"); path != "" {
		return path
	}
	return "config.yaml"
}
