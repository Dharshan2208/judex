package main

import (
	"context"
	"errors"
	"net/http"
	"os/signal"
	"syscall"

	"github.com/Dharshan2208/judex/internal/cleanup"
	"github.com/Dharshan2208/judex/internal/config"
	"github.com/Dharshan2208/judex/internal/logutil"
	"github.com/Dharshan2208/judex/internal/queue"
	"github.com/Dharshan2208/judex/internal/redisclient"
	"github.com/Dharshan2208/judex/internal/sandbox"
	"github.com/Dharshan2208/judex/internal/store"
	"github.com/Dharshan2208/judex/internal/worker"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		logutil.Init("worker", 0)
		logutil.Fatal(context.Background(), "failed to load configuration", "error", err)
	}
	logutil.Init("worker", cfg.LogLevel)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	redisClient, err := redisclient.New(ctx, cfg.Redis)
	if err != nil {
		logutil.Fatal(ctx, "failed to initialize Redis client", "error", err)
	}

	jobStore := store.NewRedisStore(redisClient, cfg.Worker.JobTTL)
	jobQueue := queue.NewQueue(redisClient, cfg.Worker.QueueCapacity)
	stats := queue.NewStats(redisClient)

	pm, err := sandbox.NewPoolManager(ctx, cfg.Worker.Count, cfg.Sandbox.Languages, sandbox.PoolConfig{
		MemoryBytes: cfg.Sandbox.MemoryBytes,
		NanoCPUs:    cfg.Sandbox.NanoCPUs,
		PidsLimit:   cfg.Sandbox.PidsLimit,
	})
	if err != nil {
		_ = redisClient.Close()
		logutil.Fatal(ctx, "failed to initialize container pool manager", "error", err)
	}

	cleanupDone := cleanup.Start(ctx, jobStore, cfg.Worker.CleanupAge, cfg.Worker.CleanupInterval)
	recoveryDone := jobQueue.StartRecovery(ctx, jobStore, cfg.Worker.RecoveryAge, cfg.Worker.RecoveryInterval)

	pool := worker.NewPool(cfg.Worker.Count, jobQueue, jobStore, stats, pm, cfg.Worker.JobTimeout)
	pool.Start(ctx)

	logutil.Info(ctx, "worker service running (with warm pool)")

	metricsMux := http.NewServeMux()
	metricsMux.Handle("/judex/metrics", promhttp.Handler())
	metricsSrv := &http.Server{
		Addr:              cfg.Worker.MetricsAddr,
		Handler:           metricsMux,
		ReadHeaderTimeout: cfg.Worker.ReadHeaderTimeout,
		ReadTimeout:       cfg.Worker.ReadTimeout,
		WriteTimeout:      cfg.Worker.WriteTimeout,
		IdleTimeout:       cfg.Worker.IdleTimeout,
	}

	errCh := make(chan error, 1)
	go func() {
		logutil.Info(ctx, "worker metrics listening", "addr", metricsSrv.Addr)
		if err := metricsSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			logutil.Error(ctx, "worker metrics server failed", "error", err)
			stop()
		}
	case <-ctx.Done():
		logutil.Info(context.Background(), "worker shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()

	if err := metricsSrv.Shutdown(shutdownCtx); err != nil {
		logutil.Error(shutdownCtx, "worker metrics server shutdown failed", "error", err)
	}
	pool.Wait()
	<-cleanupDone
	<-recoveryDone
	if err := pm.Close(shutdownCtx); err != nil {
		logutil.Error(shutdownCtx, "pool manager close failed", "error", err)
	}
	if err := redisClient.Close(); err != nil {
		logutil.Error(shutdownCtx, "redis close failed", "error", err)
	}
}
