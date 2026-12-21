package utils

import (
	"context"
	"net"
	"net/http"

	"golang.org/x/time/rate"
)

type limiterKey struct{}

func newLimiter(burst int) *rate.Limiter {
	return rate.NewLimiter(1000, burst)
}

// Each HTTP keep-alive connection owns its token bucket. Closing it
// automatically releases the bucket, without a separate client registry.
func ConnectionLimit(ctx context.Context, _ net.Conn) context.Context {
	return context.WithValue(ctx, limiterKey{}, newLimiter(5000))
}

func RateLimit() func(http.Handler) http.Handler {
	shared := newLimiter(100)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			limiter, ok := r.Context().Value(limiterKey{}).(*rate.Limiter)
			if !ok {
				limiter = shared
			}
			if !limiter.Allow() {
				w.Header().Set("Retry-After", "1")
				http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
