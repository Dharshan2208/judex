package middleware

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Dharshan2208/judex/internal/metrics"
)

func PrometheusMetrics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		lrw := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}

		next.ServeHTTP(lrw, r)

		metrics.RequestDuration.WithLabelValues(
			routePattern(r),
			strconv.Itoa(lrw.statusCode),
		).Observe(time.Since(start).Seconds())
	})
}

func routePattern(r *http.Request) string {
	if r.Pattern != "" {
		return r.Pattern
	}

	switch {
	case r.URL.Path == "/judex/run":
		return "/judex/run"
	case r.URL.Path == "/health":
		return "/health"
	case r.URL.Path == "/judex/metrics":
		return "/judex/metrics"
	case strings.HasPrefix(r.URL.Path, "/judex/result/"):
		return "/judex/result/{id}"
	default:
		return "unmatched"
	}
}
