package services

import (
	"cmp"
	"slices"
	"sync"

	"github.com/JudexMars/highload_hw_2/models"
)

type Users struct {
	mu      sync.RWMutex
	nextID  int
	entries map[int]models.User
}

func NewUsers() *Users {
	return &Users{entries: make(map[int]models.User)}
}

func (s *Users) All() []models.User {
	s.mu.RLock()
	users := make([]models.User, 0, len(s.entries))
	for _, u := range s.entries {
		users = append(users, u)
	}
	s.mu.RUnlock()
	slices.SortFunc(users, func(a, b models.User) int { return cmp.Compare(a.ID, b.ID) })
	return users
}

func (s *Users) Get(id int) (models.User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, found := s.entries[id]
	return u, found
}

func (s *Users) Create(user models.User) models.User {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	user.ID = s.nextID
	s.entries[user.ID] = user
	return user
}

func (s *Users) Update(user models.User) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.entries[user.ID]; !ok {
		return false
	}
	s.entries[user.ID] = user
	return true
}

func (s *Users) Delete(id int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.entries[id]; !ok {
		return false
	}
	delete(s.entries, id)
	return true
}
