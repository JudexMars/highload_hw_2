package utils

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/time/rate"
)

func TestBudget(t *testing.T) {
	limiter := newLimiter(100)
	now := time.Now()
	if !limiter.AllowN(now, 100) || limiter.AllowN(now, 1) || !limiter.AllowN(now.Add(time.Millisecond), 1) || limiter.AllowN(now.Add(time.Millisecond), 1) {
		t.Fatal("expected 100 tokens initially and one new token after 1ms")
	}
}

func TestConnectionIsolation(t *testing.T) {
	a := ConnectionLimit(context.Background(), nil)
	b := ConnectionLimit(context.Background(), nil)
	budget := a.Value(limiterKey{}).(*rate.Limiter)
	budget.AllowN(time.Now().Add(time.Hour), budget.Burst())
	handler := RateLimit()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	for _, tc := range []struct {
		ctx    context.Context
		status int
	}{{a, 429}, {b, 200}} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequestWithContext(tc.ctx, "GET", "/users", nil))
		if w.Code != tc.status {
			t.Errorf("got %d, want %d", w.Code, tc.status)
		}
	}
}

func TestSharedBudgetAcrossClients(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
		limit := RateLimit()
		a, b := limit(next), limit(next)
		check := func(handler http.Handler, addr string, want int) {
			t.Helper()
			r := httptest.NewRequest("GET", "/users", nil)
			r.RemoteAddr = addr
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != want {
				t.Fatalf("client %s got %d, want %d", addr, w.Code, want)
			}
		}
		for i := 0; i < 100; i++ {
			check(a, "192.0.2.1:1000", 200)
		}
		check(b, "192.0.2.2:2000", 429)
		time.Sleep(time.Millisecond)
		check(b, "192.0.2.2:2000", 200)
		check(a, "192.0.2.1:1000", 429)
	})
}
