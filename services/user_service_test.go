package services

import (
	"sync"
	"testing"

	"github.com/JudexMars/highload_hw_2/models"
)

func TestConcurrentWrites(t *testing.T) {
	users := NewUsers()
	var pending sync.WaitGroup
	for i := 0; i < 100; i++ {
		pending.Go(func() {
			u := users.Create(models.User{Name: "Alice", Email: "a@example.org"})
			u.Name = "Bob"
			if !users.Update(u) {
				t.Error("missing created user")
			}
			_ = users.All()
			if u.ID%2 == 0 {
				users.Delete(u.ID)
			}
		})
	}
	pending.Wait()
	list := users.All()
	if len(list) != 50 {
		t.Fatalf("expected 50 users, got %d", len(list))
	}
	for i, u := range list {
		if u.ID != 2*i+1 || u.Name != "Bob" || u.Email != "a@example.org" {
			t.Fatalf("unexpected user at %d: %+v", i, u)
		}
	}
}
