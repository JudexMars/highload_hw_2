package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"log/slog"
	"runtime"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JudexMars/highload_hw_2/models"
	"github.com/prometheus/client_golang/prometheus"
)

func TestConcurrentWrites(t *testing.T) {
	var attempts []models.Notification
	q := StartNotificationQueue(func(_ context.Context, n models.Notification) error {
		attempts = append(attempts, n)
		return nil
	}, prometheus.NewRegistry())
	users := NewUserService(q)
	var pending sync.WaitGroup
	// Each writer owns the history of the ID returned by its create call.
	var histories [41][]string
	for range 40 {
		pending.Go(func() {
			u, created, err := users.Create(models.User{Name: "Alice", Email: "a@example.org"})
			if err != nil {
				t.Error(err)
				return
			}
			u.Name = "Bob"
			updated, err := users.Update(u)
			if err != nil {
				t.Error(err)
				return
			}
			histories[u.ID] = []string{created, updated}
			_ = users.All()
			if u.ID%2 == 0 {
				deleted, err := users.Delete(u.ID)
				if err != nil {
					t.Error(err)
					return
				}
				histories[u.ID] = append(histories[u.ID], deleted)
			}
		})
	}
	pending.Wait()
	q.Close(context.Background())
	list := users.All()
	if len(list) != 20 || len(attempts) != 100 {
		t.Fatalf("users=%d attempts=%d", len(list), len(attempts))
	}
	for i, u := range list {
		if u.ID != 2*i+1 || u.Name != "Bob" || u.Email != "a@example.org" {
			t.Fatalf("unexpected user at %d: %+v", i, u)
		}
	}
	nextID := 1
	actions := []string{"CREATE", "UPDATE", "DELETE"}
	seen := make(map[string]bool)
	var steps [41]int
	for _, n := range attempts {
		if n.UserID < 1 || n.UserID > 40 || n.ID == "" || seen[n.ID] {
			t.Fatalf("invalid or duplicate event %+v", n)
		}
		seen[n.ID] = true
		i := steps[n.UserID]
		if i >= len(histories[n.UserID]) || n.ID != histories[n.UserID][i] || n.Action != actions[i] {
			t.Fatalf("unexpected event at step %d: %+v", i, n)
		}
		if n.Action == "CREATE" {
			if n.UserID != nextID {
				t.Fatalf("out-of-order create: got %d, want %d", n.UserID, nextID)
			}
			nextID++
		}
		steps[n.UserID]++
	}
}

func TestAuditAndBoundedShutdownWithBlockedMailbox(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		previous := slog.Default()
		defer log.SetOutput(log.Writer())
		defer log.SetFlags(log.Flags())
		slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
		defer slog.SetDefault(previous)
		attempts := 0
		release := make(chan struct{})
		q := StartNotificationQueue(func(ctx context.Context, _ models.Notification) error {
			attempts++
			<-release
			<-ctx.Done()
			return ctx.Err()
		}, prometheus.NewRegistry())
		users := NewUserService(q)
		var ids []string
		for range 128 {
			_, eventID, err := users.Create(models.User{Name: "Alice", Email: "a@example.org"})
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, eventID)
		}
		synctest.Wait()
		// The mailbox is still blocked. Every accepted write must already be audited.
		decoder := json.NewDecoder(&logs)
		for i, id := range ids {
			var entry struct {
				Message string `json:"msg"`
				ID      string `json:"event_id"`
				UserID  int    `json:"user_id"`
			}
			if err := decoder.Decode(&entry); err != nil || entry.Message != "audit" || entry.ID != id || entry.UserID != i+1 {
				t.Fatalf("audit %d: got %+v err=%v, want %s", i, entry, err, id)
			}
		}
		if _, _, err := users.Create(models.User{}); !errors.Is(err, ErrQueueUnavailable) {
			t.Fatalf("full queue: %v", err)
		}
		close(release)
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := q.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("shutdown: %v", err)
		}
		if elapsed := time.Since(start); elapsed != 8*time.Second || attempts != 3 {
			t.Fatalf("shutdown took %v for %d attempts", elapsed, attempts)
		}
		for _, id := range ids {
			var entry struct {
				Message string `json:"msg"`
				ID      string `json:"event_id"`
			}
			if err := decoder.Decode(&entry); err != nil || entry.Message != "notification failed" || entry.ID != id {
				t.Fatalf("missing delivery error for %s: %+v, %v", id, entry, err)
			}
		}
		if _, err := users.Delete(1); !errors.Is(err, ErrQueueUnavailable) {
			t.Fatalf("write after close: %v", err)
		}
		if len(users.All()) != 128 {
			t.Fatal("failed writes changed the store")
		}
		if err := q.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
}

func TestCloseWithPendingReservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var attempts []models.Notification
		q := StartNotificationQueue(func(_ context.Context, n models.Notification) error {
			attempts = append(attempts, n)
			return nil
		}, prometheus.NewRegistry())
		publish, ok := q.reserve()
		if !ok {
			t.Fatal("reservation denied")
		}
		done := make(chan error, 1)
		go func() { done <- q.Close(context.Background()) }()
		// The reservation already owns a read lock. A new read lock
		// is refused precisely when Close is waiting for the writer lock.
		for q.mu.TryRLock() {
			q.mu.RUnlock()
			select {
			case <-done:
				t.Fatal("closed with a pending reservation")
			default:
				runtime.Gosched()
			}
		}
		publish(models.Notification{ID: "last", Action: "UPDATE", UserID: 17})
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if len(attempts) != 1 || attempts[0].ID != "last" {
			t.Fatal(attempts)
		}
	})
}
