package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JudexMars/highload_hw_2/models"
	"github.com/JudexMars/highload_hw_2/utils"
	"github.com/prometheus/client_golang/prometheus"
)

func request(t *testing.T, router http.Handler, method, path, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: got %d (%s), want %d", method, path, w.Code, w.Body.String(), status)
	}
	return w
}

func TestLifecycleAndNotifications(t *testing.T) {
	var delivered []models.Notification
	registry := prometheus.NewRegistry()
	events := utils.StartEvents(func(_ context.Context, n models.Notification) error {
		delivered = append(delivered, n)
		if len(delivered) == 1 {
			return errors.New("mailbox temporarily unavailable")
		}
		return nil
	}, registry)
	router := NewRouter(events, nil, registry)
	first := request(t, router, "POST", "/api/users", `{"name":"Rita","email":"r@example.org"}`, 201)
	second := request(t, router, "POST", "/users", `{"name":"Leo","email":"l@example.org"}`, 201)
	updated := request(t, router, "PUT", "/api/users/2", `{"name":"Lev","email":"lev@example.org"}`, 200)
	item := request(t, router, "GET", "/users/2", "", 200)
	if strings.TrimSpace(item.Body.String()) != `{"id":2,"name":"Lev","email":"lev@example.org"}` {
		t.Fatal(item.Body)
	}
	deleted := request(t, router, "DELETE", "/users/1", "", 204)
	request(t, router, "GET", "/api/users/1", "", 404)
	users := request(t, router, "GET", "/api/users", "", 200)
	if strings.TrimSpace(users.Body.String()) != `[{"id":2,"name":"Lev","email":"lev@example.org"}]` {
		t.Fatal(users.Body)
	}
	events.Close()
	if len(delivered) != 4 {
		t.Fatalf("notifications: %+v", delivered)
	}
	for i, want := range []struct {
		resp   *httptest.ResponseRecorder
		action string
		id     int
	}{{first, "CREATE", 1}, {second, "CREATE", 2}, {updated, "UPDATE", 2}, {deleted, "DELETE", 1}} {
		got := delivered[i]
		if got.Action != want.action || got.UserID != want.id || got.ID == "" || want.resp.Header().Get("X-Notification-URL") != "/api/notifications/"+got.ID {
			t.Fatalf("notification %d: got %+v, want %s for %d", i, got, want.action, want.id)
		}
	}
	metrics := request(t, router, "GET", "/metrics", "", 200).Body.String()
	for _, s := range []string{
		`notifications_total{result="failed"} 1`,
		`notifications_total{result="sent"} 3`,
		`http_requests_total{code="404",endpoint="/api/users/{id}",method="GET"} 1`,
		`http_request_duration_seconds_count{endpoint="/api/users/{id}",method="PUT"} 1`,
	} {
		if !strings.Contains(metrics, s) {
			t.Errorf("missing metric %s", s)
		}
	}
}

func TestRejectInvalidWrites(t *testing.T) {
	registry := prometheus.NewRegistry()
	events := utils.StartEvents(func(context.Context, models.Notification) error {
		t.Error("unexpected notification")
		return nil
	}, registry)
	defer events.Close()
	router := NewRouter(events, nil, registry)
	for _, body := range []string{"{", "null", `{"name":"x","email":"a"}`, `{"name":" ","email":"e@example.org"}`, `{"name":"x","email":"e@example.org"} {}`, `{"name":"x","email":"e@example.org","id":9}`} {
		request(t, router, "POST", "/api/users", body, 400)
	}
	request(t, router, "GET", "/users/0", "", 400)
	request(t, router, "DELETE", "/users/7", "", 404)
	request(t, router, "PUT", "/users/7", `{"name":"A","email":"a@example.org"}`, 404)
	request(t, router, "PUT", "/users/7", `{"name":"A","email":"a@example.org","id":9}`, 400)
	if body := request(t, router, "GET", "/users", "", 200).Body.String(); strings.TrimSpace(body) != "[]" {
		t.Fatal(body)
	}
}
