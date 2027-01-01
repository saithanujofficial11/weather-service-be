package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/redis/go-redis/v9"

	"weather-service-be/internal/auth"
	"weather-service-be/internal/cache"
	"weather-service-be/internal/config"
	"weather-service-be/internal/engine"
	"weather-service-be/internal/httpapi"
	"weather-service-be/internal/obs"
	"weather-service-be/internal/provider"
	"weather-service-be/internal/service"
	"weather-service-be/internal/store"
)

type redisPinger struct{ client *redis.Client }

func (p redisPinger) Ping(ctx context.Context) error {
	return p.client.Ping(ctx).Err()
}

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed to load configuration", "error", err)
		os.Exit(1)
	}

	logger := newLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := store.OpenPool(ctx, cfg.Postgres.DSN)
	if err != nil {
		logger.Error("failed to connect to postgres", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := store.Migrate(ctx, pool); err != nil {
		logger.Error("failed to apply database migrations", "error", err)
		os.Exit(1)
	}

	rdb, err := cache.NewClient(ctx, cfg.Redis)
	if err != nil {
		logger.Error("failed to connect to redis", "error", err)
		os.Exit(1)
	}
	defer func() { _ = rdb.Close() }()

	authMgr, err := auth.NewManager(cfg.Auth)
	if err != nil {
		logger.Error("failed to initialize auth manager", "error", err)
		os.Exit(1)
	}

	thresholdsPath := fmt.Sprintf("configs/thresholds/%s.json", cfg.Risk.RuleVersion)
	thresholds, err := engine.LoadThresholds(thresholdsPath)
	if err != nil {
		logger.Error("failed to load risk thresholds", "path", thresholdsPath, "error", err)
		os.Exit(1)
	}
	calc, err := engine.NewHeatIndexCalculator(thresholds)
	if err != nil {
		logger.Error("failed to initialize heat index calculator", "error", err)
		os.Exit(1)
	}

	var baseProvider provider.WeatherProvider
	switch cfg.Provider.Mode {
	case config.ProviderHTTP:
		baseProvider, err = provider.NewHTTPProvider(cfg.Provider.BaseURL, cfg.Provider.APIKey, &http.Client{
			Timeout: cfg.Provider.Timeout,
		})
	default:
		baseProvider, err = provider.NewStubProvider(provider.ScenarioNormal, nil)
	}
	if err != nil {
		logger.Error("failed to initialize weather provider", "mode", cfg.Provider.Mode, "error", err)
		os.Exit(1)
	}
	logger.Info("weather provider initialized", "mode", cfg.Provider.Mode)

	weatherProvider := provider.NewResilientProvider(baseProvider, provider.ResilienceOptions{
		Timeout:    cfg.Provider.Timeout,
		MaxRetries: cfg.Provider.MaxRetries,
		Backoff:    cfg.Provider.RetryBackoff,
		MaxDataAge: cfg.Provider.MaxDataAge,
	})

	profileRepo := store.NewProfileRepo(pool)
	locationRepo := store.NewLocationRepo(pool)
	readingRepo := store.NewRiskReadingRepo(pool)
	riskCache := cache.NewRiskCache(rdb, cfg.Redis.CacheTTL)

	metrics := obs.NewMetrics()
	locationSvc := service.NewLocationService(profileRepo, locationRepo)
	riskSvc := service.NewRiskService(locationRepo, readingRepo, riskCache, weatherProvider, calc, calc.RuleVersion(), logger).WithMetrics(metrics)
	rateLimiter := cache.NewRateLimiter(rdb, cfg.Rate.Requests, cfg.Rate.Window)

	apiServer := httpapi.NewServerWithOptions(httpapi.ServerOptions{
		Checks: httpapi.ReadinessChecks{
			Postgres: pool,
			Redis:    redisPinger{client: rdb},
		},
		Logger:         logger,
		Auth:           authMgr,
		RateLimiter:    rateLimiter,
		Locations:      locationSvc,
		Risks:          riskSvc,
		Metrics:        metrics,
		MetricsHandler: metrics.Handler(),
		AllowedOrigins: cfg.HTTP.CORSAllowedOrigins,
	})

	httpSrv := &http.Server{
		Addr:         cfg.HTTP.Addr,
		Handler:      apiServer.Handler(),
		ReadTimeout:  cfg.HTTP.ReadTimeout,
		WriteTimeout: cfg.HTTP.WriteTimeout,
		IdleTimeout:  cfg.HTTP.IdleTimeout,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("http server listening", "addr", cfg.HTTP.Addr, "env", cfg.AppEnv)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			logger.Error("http server stopped with error", "error", err)
			os.Exit(1)
		}
	case <-ctx.Done():
		logger.Info("shutdown signal received; draining connections")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownTimeout)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			logger.Error("graceful shutdown failed", "error", err)
			os.Exit(1)
		}
		logger.Info("http server stopped cleanly")
	}
}

func newLogger(level string) *slog.Logger {
	var lv slog.Level
	switch level {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lv}))
}
