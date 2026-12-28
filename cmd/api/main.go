package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/Dharshan2208/judex/internal/app"
	"github.com/Dharshan2208/judex/internal/handler"
	"github.com/Dharshan2208/judex/internal/limiter"
	"github.com/Dharshan2208/judex/internal/logutil"
	"github.com/Dharshan2208/judex/internal/middleware"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func main() {
	logutil.Init("api", slog.LevelInfo)

	application := app.NewAPI()
	ratelimiter := limiter.NewRedisManager(application.Redis, 10, 1)

	trustedProxies, err := middleware.ParseTrustedProxies(os.Getenv("TRUSTED_PROXIES"))
	if err != nil {
		logutil.Fatal(context.Background(), "invalid TRUSTED_PROXIES config", "error", err)
	}
	loggingMW := middleware.LoggingWithTrustedProxies(trustedProxies...)

	mux := http.NewServeMux()

	mux.Handle("/judex/metrics", promhttp.Handler())

	mux.Handle("/judex/run",
		middleware.RequestID(
			loggingMW(
				middleware.PrometheusMetrics(
					middleware.CORS(
						middleware.RateLimit(ratelimiter, trustedProxies...)(
							http.HandlerFunc(handler.SubmitHandler(application.Store, application.Queue, application.Stats)),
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
					middleware.CORS(
						http.HandlerFunc(handler.ResultHandler(application.Store)),
					),
				),
			),
		),
	)

	mux.Handle("/health",
		middleware.RequestID(
			loggingMW(
				middleware.PrometheusMetrics(
					middleware.CORS(
						http.HandlerFunc(handler.HealthHandler(application.Queue, application.Stats)),
					),
				),
			),
		),
	)

	srv := &http.Server{
		Addr:              ":8080",
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	logutil.Info(context.Background(), "api server starting", "addr", srv.Addr)
	if err := srv.ListenAndServe(); err != nil {
		logutil.Fatal(context.Background(), "http server failed", "error", err)
	}
}
