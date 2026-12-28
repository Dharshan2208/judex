package main

import (
	"context"
	"errors"
	"net/http"
	"os/signal"
	"syscall"

	"github.com/Dharshan2208/judex/internal/config"
	"github.com/Dharshan2208/judex/internal/handler"
	"github.com/Dharshan2208/judex/internal/limiter"
	"github.com/Dharshan2208/judex/internal/logutil"
	"github.com/Dharshan2208/judex/internal/middleware"
	"github.com/Dharshan2208/judex/internal/queue"
	"github.com/Dharshan2208/judex/internal/redisclient"
	"github.com/Dharshan2208/judex/internal/store"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		logutil.Init("api", 0)
		logutil.Fatal(context.Background(), "failed to load configuration", "error", err)
	}
	logutil.Init("api", cfg.LogLevel)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	redisClient, err := redisclient.New(ctx, cfg.Redis)
	if err != nil {
		logutil.Fatal(ctx, "failed to initialize Redis client", "error", err)
	}

	jobStore := store.NewRedisStore(redisClient, cfg.Worker.JobTTL)
	jobQueue := queue.NewQueue(redisClient, cfg.Worker.QueueCapacity)
	stats := queue.NewStats(redisClient)
	ratelimiter := limiter.NewRedisManager(
		redisClient,
		cfg.API.RateLimitCapacity,
		cfg.API.RateLimitRefillRate,
		cfg.API.RateLimitTTL,
	)

	loggingMW := middleware.LoggingWithTrustedProxies(cfg.API.TrustedProxies...)
	corsMW := middleware.CORSWithOrigins(cfg.API.CORSAllowedOrigins)

	mux := http.NewServeMux()
	mux.Handle("/judex/metrics", promhttp.Handler())

	mux.Handle("/judex/run",
		middleware.RequestID(
			loggingMW(
				middleware.PrometheusMetrics(
					corsMW(
						middleware.RateLimit(ratelimiter, cfg.API.TrustedProxies...)(
							http.HandlerFunc(handler.SubmitHandler(jobStore, jobQueue, stats)),
						),
					),
				),
			),
		),
	)

	mux.Handle("/judex/result/",
		middleware.RequestID(
			loggingMW(
				middleware.PrometheusMetrics(
					corsMW(
						http.HandlerFunc(handler.ResultHandler(jobStore)),
					),
				),
			),
		),
	)

	mux.Handle("/health",
		middleware.RequestID(
			loggingMW(
				middleware.PrometheusMetrics(
					corsMW(
						http.HandlerFunc(handler.HealthHandler(jobQueue, stats)),
					),
				),
			),
		),
	)

	srv := &http.Server{
		Addr:              cfg.API.Addr,
		Handler:           mux,
		ReadHeaderTimeout: cfg.API.ReadHeaderTimeout,
		ReadTimeout:       cfg.API.ReadTimeout,
		WriteTimeout:      cfg.API.WriteTimeout,
		IdleTimeout:       cfg.API.IdleTimeout,
	}

	errCh := make(chan error, 1)
	go func() {
		logutil.Info(ctx, "api server starting", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			logutil.Error(ctx, "http server failed", "error", err)
			stop()
		}
	case <-ctx.Done():
		logutil.Info(context.Background(), "api shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logutil.Error(shutdownCtx, "api server shutdown failed", "error", err)
	}
	if err := redisClient.Close(); err != nil {
		logutil.Error(shutdownCtx, "redis close failed", "error", err)
	}
}
