package services

import (
	"cmp"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/JudexMars/highload_hw_2/models"
	"github.com/google/uuid"
)

var (
	ErrQueueUnavailable = errors.New("notification queue unavailable")
	ErrUserNotFound     = errors.New("user not found")
)

// UserService holds mu across the change to the store and the enqueue.
type UserService struct {
	mu    sync.RWMutex
	store UserStore
	queue *NotificationQueue
}

func NewUserService(queue *NotificationQueue) *UserService {
	return &UserService{store: UserStore{entries: make(map[int]models.User)}, queue: queue}
}

func (s *UserService) All() []models.User {
	s.mu.RLock()
	users := s.store.snapshot()
	s.mu.RUnlock()
	slices.SortFunc(users, func(a, b models.User) int { return cmp.Compare(a.ID, b.ID) })
	return users
}

func (s *UserService) Get(id int) (models.User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.store.get(id)
}

func (s *UserService) Create(user models.User) (models.User, string, error) {
	return s.commit("CREATE", user)
}

func (s *UserService) Update(user models.User) (string, error) {
	_, eventID, err := s.commit("UPDATE", user)
	return eventID, err
}

func (s *UserService) Delete(id int) (string, error) {
	_, eventID, err := s.commit("DELETE", models.User{ID: id})
	return eventID, err
}

func (s *UserService) commit(action string, user models.User) (models.User, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if action != "CREATE" {
		if _, ok := s.store.get(user.ID); !ok {
			return models.User{}, "", ErrUserNotFound
		}
	}
	publish, ok := s.queue.reserve()
	if !ok {
		return models.User{}, "", ErrQueueUnavailable
	}
	user = s.store.apply(action, user)
	event := models.Notification{ID: uuid.NewString(), UserID: user.ID, Action: action, CreatedAt: time.Now().UTC()}
	publish(event)
	return user, event.ID, nil
}

// UserStore is accessed only under the service lock.
type UserStore struct {
	nextID  int
	entries map[int]models.User
}

func (s *UserStore) get(id int) (models.User, bool) {
	user, found := s.entries[id]
	return user, found
}

func (s *UserStore) snapshot() []models.User {
	users := make([]models.User, 0, len(s.entries))
	for _, u := range s.entries {
		users = append(users, u)
	}
	return users
}

func (s *UserStore) apply(action string, user models.User) models.User {
	if action == "CREATE" {
		s.nextID++
		user.ID = s.nextID
	}
	if action == "DELETE" {
		delete(s.entries, user.ID)
	} else {
		s.entries[user.ID] = user
	}
	return user
}
