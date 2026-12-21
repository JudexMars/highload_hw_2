package handlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/JudexMars/highload_hw_2/services"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
)

func (a *API) notify(w http.ResponseWriter, action string, id int) {
	event := a.events.Publish(action, id)
	w.Header().Set("X-Notification-URL", "/api/notifications/"+event)
}

func (a *API) read(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["event"]
	if uuid.Validate(id) != nil {
		http.Error(w, "invalid notification id", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	event, err := a.mailbox.Read(ctx, id)
	if errors.Is(err, services.ErrMissing) {
		http.Error(w, "notification not found or pending", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "mailbox unavailable", http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, event)
}
