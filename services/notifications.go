package services

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/JudexMars/highload_hw_2/models"
	"github.com/prometheus/client_golang/prometheus"
)

const queueCapacity = 128

type SendFunc func(context.Context, models.Notification) error

type NotificationQueue struct {
	mu     sync.RWMutex
	closed bool
	slots  chan struct{}
	audit  chan models.Notification
	done   chan struct{}
	cancel context.CancelFunc
}

func StartNotificationQueue(send SendFunc, registry *prometheus.Registry) *NotificationQueue {
	ctx, cancel := context.WithCancel(context.Background())
	q := &NotificationQueue{
		slots:  make(chan struct{}, queueCapacity),
		audit:  make(chan models.Notification, queueCapacity),
		done:   make(chan struct{}),
		cancel: cancel,
	}
	delivery := make(chan models.Notification, queueCapacity)
	results := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "notifications_total", Help: "Local notification outcomes, including cancellation during shutdown.",
	}, []string{"result"})
	registry.MustRegister(results)
	go func() {
		defer close(delivery)
		for event := range q.audit {
			slog.Info("audit", "event_id", event.ID, "action", event.Action, "user_id", event.UserID)
			// Each event already owns one of the queueCapacity slots. Even
			// a stalled mailbox therefore cannot block logging accepted events.
			delivery <- event
		}
	}()
	go func() {
		defer close(q.done)
		for event := range delivery {
			err := ctx.Err()
			if err == nil {
				attempt, stop := context.WithTimeout(ctx, 3*time.Second)
				err = send(attempt, event)
				stop()
			}
			if err != nil {
				results.WithLabelValues("failed").Inc()
				slog.Error("notification failed", "event_id", event.ID, "error", err)
			} else {
				results.WithLabelValues("sent").Inc()
			}
			<-q.slots
		}
	}()
	return q
}

// reserve guarantees a nonblocking enqueue and keeps Close from closing
// the channel during the short, infallible in-memory commit.
func (q *NotificationQueue) reserve() (publish func(models.Notification), ok bool) {
	q.mu.RLock()
	if !q.closed {
		select {
		case q.slots <- struct{}{}:
			return func(event models.Notification) {
				q.audit <- event
				q.mu.RUnlock()
			}, true
		default:
		}
	}
	q.mu.RUnlock()
	return nil, false
}

func (q *NotificationQueue) Close(ctx context.Context) error {
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		close(q.audit)
	}
	q.mu.Unlock()

	defer q.cancel()
	select {
	case <-q.done:
		return nil
	case <-ctx.Done():
		// Give up on delivery, but drain all audit entries before returning.
		q.cancel()
		<-q.done
		return ctx.Err()
	}
}
