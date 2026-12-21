package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/mux"
	"github.com/prometheus/client_golang/prometheus"
)

type response struct {
	http.ResponseWriter
	code int
}

func (w *response) WriteHeader(code int) {
	w.code = code
	w.ResponseWriter.WriteHeader(code)
}

func Middleware(registry *prometheus.Registry) mux.MiddlewareFunc {
	count := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "http_requests_total", Help: "HTTP responses by method, route and status code.",
	}, []string{"method", "endpoint", "code"})
	duration := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "http_request_duration_seconds", Help: "Server-side request duration in seconds.",
		Buckets: []float64{0.00001, 0.00005, 0.0001, 0.0005, 0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 3},
	}, []string{"method", "endpoint", "code"})
	registry.MustRegister(count, duration)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			path := "unmatched"
			if route := mux.CurrentRoute(r); route != nil {
				path, _ = route.GetPathTemplate()
			}
			method := r.Method
			switch method {
			case http.MethodGet, http.MethodPut, http.MethodDelete, http.MethodPost:
			default:
				method = "OTHER"
			}
			result := &response{w, http.StatusOK}
			next.ServeHTTP(result, r)
			code := strconv.Itoa(result.code)
			count.WithLabelValues(method, path, code).Inc()
			duration.WithLabelValues(method, path, code).Observe(time.Since(start).Seconds())
		})
	}
}
