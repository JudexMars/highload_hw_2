package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/JudexMars/highload_hw_2/models"
	"github.com/JudexMars/highload_hw_2/services"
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
	var attempts []models.Notification
	registry := prometheus.NewRegistry()
	events := services.StartNotificationQueue(func(_ context.Context, n models.Notification) error {
		attempts = append(attempts, n)
		if len(attempts) == 1 {
			return errors.New("mailbox temporarily unavailable")
		}
		return nil
	}, registry)
	router := NewRouter(services.NewUserService(events), nil, registry)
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
	events.Close(context.Background())
	if len(attempts) != 4 {
		t.Fatalf("notifications: %+v", attempts)
	}
	for i, want := range []struct {
		resp   *httptest.ResponseRecorder
		action string
		id     int
	}{{first, "CREATE", 1}, {second, "CREATE", 2}, {updated, "UPDATE", 2}, {deleted, "DELETE", 1}} {
		got := attempts[i]
		if got.Action != want.action || got.UserID != want.id || got.ID == "" || want.resp.Header().Get("X-Notification-URL") != "/api/notifications/"+got.ID {
			t.Fatalf("notification %d: got %+v, want %s for %d", i, got, want.action, want.id)
		}
	}
	checkMetrics(t, router,
		`notifications_total{result="failed"} 1`,
		`notifications_total{result="sent"} 3`,
		`http_requests_total{code="404",endpoint="/api/users/{id}",method="GET"} 1`,
		`http_request_duration_seconds_count{code="200",endpoint="/api/users/{id}",method="PUT"} 1`,
	)
}

func checkMetrics(t *testing.T, router http.Handler, expected ...string) {
	t.Helper()
	metrics := request(t, router, "GET", "/metrics", "", 200).Body.String()
	lines := make(map[string]bool)
	for _, line := range strings.Split(metrics, "\n") {
		lines[line] = true
	}
	for _, line := range expected {
		if !lines[line] {
			t.Errorf("missing metric %s in %s", line, metrics)
		}
	}
}

func TestRejectInvalidWrites(t *testing.T) {
	registry := prometheus.NewRegistry()
	events := services.StartNotificationQueue(func(context.Context, models.Notification) error {
		t.Error("unexpected notification")
		return nil
	}, registry)
	defer events.Close(context.Background())
	router := NewRouter(services.NewUserService(events), nil, registry)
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

func TestExplicitIDValidation(t *testing.T) {
	registry := prometheus.NewRegistry()
	var attempts []models.Notification
	queue := services.StartNotificationQueue(func(_ context.Context, n models.Notification) error {
		attempts = append(attempts, n)
		return nil
	}, registry)
	router := NewRouter(services.NewUserService(queue), nil, registry)
	created := request(t, router, "POST", "/users", `{"name":"Alice","email":"a@example.org"}`, 201)
	for _, id := range []string{"0", "null", "2"} {
		body := fmt.Sprintf(`{"id":%s,"name":"Bob","email":"b@example.org"}`, id)
		request(t, router, "POST", "/users", body, 400)
		request(t, router, "PUT", "/users/1", body, 400)
		got := request(t, router, "GET", "/users/1", "", 200)
		if got.Body.String() != created.Body.String() {
			t.Fatalf("id=%s changed user: %s", id, got.Body)
		}
	}
	list := request(t, router, "GET", "/users", "", 200)
	if strings.TrimSpace(list.Body.String()) != "["+strings.TrimSpace(created.Body.String())+"]" {
		t.Fatal(list.Body)
	}
	request(t, router, "PUT", "/users/1", `{"id":1,"name":"Carol","email":"c@example.org"}`, 200)
	queue.Close(context.Background())
	if len(attempts) != 2 || attempts[0].Action != "CREATE" || attempts[1].Action != "UPDATE" {
		t.Fatalf("unexpected effects: %+v", attempts)
	}
}

func TestFullQueueRejectsBeforeMutation(t *testing.T) {
	registry := prometheus.NewRegistry()
	release := make(chan struct{})
	var attempts []models.Notification
	queue := services.StartNotificationQueue(func(_ context.Context, n models.Notification) error {
		<-release
		attempts = append(attempts, n)
		return nil
	}, registry)
	users := services.NewUserService(queue)
	router := NewRouter(users, nil, registry)
	first := models.User{Name: "Alice", Email: "a@example.org"}
	for i := 0; i < 128; i++ {
		if _, _, err := users.Create(first); err != nil {
			t.Fatal(err)
		}
	}
	before := request(t, router, "GET", "/users", "", 200).Body.String()
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/users", `{"name":"Bob","email":"b@example.org"}`},
		{"PUT", "/users/1", `{"name":"Bob","email":"b@example.org"}`},
		{"DELETE", "/users/1", ""},
	} {
		w := request(t, router, tc.method, tc.path, tc.body, 503)
		if w.Header().Get("X-Notification-URL") != "" || w.Header().Get("Retry-After") != "1" {
			t.Fatal(w.Header())
		}
		after := request(t, router, "GET", "/users", "", 200).Body.String()
		if after != before {
			t.Fatalf("rejected %s changed users", tc.method)
		}
	}
	close(release)
	queue.Close(context.Background())
	if len(attempts) != 128 {
		t.Fatalf("expected 128 attempts, got %d", len(attempts))
	}
	checkMetrics(t, router, `http_requests_total{code="503",endpoint="/users/{id}",method="PUT"} 1`)
}

func TestUnmatchedRoutesShareLimitAndMetrics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		router := NewRouter(services.NewUserService(nil), nil, prometheus.NewRegistry())
		request(t, router, "GET", "/users", "", 200)
		for i := 0; i < 97; i++ {
			request(t, router, fmt.Sprintf("METHOD%d", i), fmt.Sprintf("/unknown/%d", i), "", 404)
		}
		for _, tc := range []struct{ method, path, want string }{
			{"PUT", "/users", "GET, POST"}, {"POST", "/metrics", "GET"},
		} {
			got := request(t, router, tc.method, tc.path, "", 405).Header().Get("Allow")
			if got != tc.want {
				t.Fatalf("Allow for %s: got %q want %q", tc.path, got, tc.want)
			}
		}
		request(t, router, "GET", "/users", "", 429)
		request(t, router, "DELETE", "/users", "", 429)
		request(t, router, "GET", "/unknown", "", 429)
		request(t, router, "POST", "/metrics", "", 429)
		checkMetrics(t, router,
			`http_requests_total{code="404",endpoint="unmatched",method="OTHER"} 97`,
			`http_requests_total{code="405",endpoint="/users",method="PUT"} 1`,
			`http_requests_total{code="429",endpoint="/users",method="DELETE"} 1`,
			`http_requests_total{code="429",endpoint="unmatched",method="GET"} 1`,
			`http_requests_total{code="405",endpoint="/metrics",method="POST"} 1`,
			`http_requests_total{code="429",endpoint="/metrics",method="POST"} 1`,
			`http_request_duration_seconds_count{code="200",endpoint="/users",method="GET"} 1`,
			`http_request_duration_seconds_count{code="429",endpoint="/users",method="GET"} 1`,
		)
	})
}
