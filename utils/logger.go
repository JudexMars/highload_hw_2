package utils

import (
	"context"
	"log/slog"
	"time"

	"github.com/JudexMars/highload_hw_2/models"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
)

type SendFunc func(context.Context, models.Notification) error

// One worker handles local notifications and audit entries. The bounded
// channel applies backpressure to writers instead of spawning unbounded tasks.
type Events struct {
	events chan models.Notification
	done   chan struct{}
}

func StartEvents(send SendFunc, registry *prometheus.Registry) *Events {
	e := &Events{events: make(chan models.Notification, 128), done: make(chan struct{})}
	delivered := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "notifications_total", Help: "Completed local delivery attempts."}, []string{"result"})
	registry.MustRegister(delivered)
	go func() {
		defer close(e.done)
		for event := range e.events {
			slog.Info("audit", "event_id", event.ID, "action", event.Action, "user_id", event.UserID)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			err := send(ctx, event)
			cancel()
			if err != nil {
				delivered.WithLabelValues("failed").Inc()
				slog.Error("notification failed", "event_id", event.ID, "error", err)
				continue
			}
			delivered.WithLabelValues("sent").Inc()
		}
	}()
	return e
}

func (e *Events) Publish(action string, id int) string {
	event := models.Notification{ID: uuid.NewString(), UserID: id, Action: action, Created: time.Now().UTC()}
	e.events <- event
	return event.ID
}

// Close after the HTTP server has drained all active handlers.
func (e *Events) Close() {
	close(e.events)
	<-e.done
}
