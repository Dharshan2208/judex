package middleware

import (
	"context"
	"net/http"
	"net/netip"

	"github.com/Dharshan2208/judex/internal/logutil"
)

type RateLimiter interface {
	Allow(ctx context.Context, key string) (bool, error)
}

func RateLimit(rl RateLimiter, trustedProxies ...netip.Prefix) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := clientIP(r, trustedProxies)

			allowed, err := rl.Allow(r.Context(), ip)
			if err != nil {
				logutil.Error(r.Context(), "rate limiter check failed",
					"client_ip", ip,
					"path", r.URL.Path,
					"method", r.Method,
					"error", err,
				)
				http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
				return
			}

			if !allowed {
				logutil.Warn(r.Context(), "rate limit exceeded",
					"client_ip", ip,
					"path", r.URL.Path,
					"method", r.Method,
				)
				http.Error(w, "Rate limit exceeded", http.StatusTooManyRequests)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
