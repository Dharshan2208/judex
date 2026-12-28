package middleware

import (
	"net/http"
	"net/netip"

	"github.com/Dharshan2208/judex/internal/limiter"
	"github.com/Dharshan2208/judex/internal/logutil"
)

func RateLimit(rl *limiter.RedisManager, trustedProxies ...netip.Prefix) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := clientIP(r, trustedProxies)

			if !rl.Allow(ip) {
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
