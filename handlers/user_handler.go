package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/JudexMars/highload_hw_2/metrics"
	"github.com/JudexMars/highload_hw_2/models"
	"github.com/JudexMars/highload_hw_2/services"
	"github.com/JudexMars/highload_hw_2/utils"
	"github.com/gorilla/mux"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type API struct {
	users   *services.Users
	events  *utils.Events
	mailbox *services.Mailbox
}

func NewRouter(events *utils.Events, mailbox *services.Mailbox, registry *prometheus.Registry) http.Handler {
	api := &API{services.NewUsers(), events, mailbox}
	r := mux.NewRouter()
	for _, path := range []string{"/api/users", "/users"} {
		r.HandleFunc(path, api.list).Methods(http.MethodGet)
		r.HandleFunc(path, api.create).Methods(http.MethodPost)
		r.HandleFunc(path+"/{id}", api.item).Methods(http.MethodGet, http.MethodPut, http.MethodDelete)
	}
	r.HandleFunc("/api/notifications/{event}", api.read).Methods(http.MethodGet)
	r.Use(metrics.Middleware(registry), utils.RateLimit())
	root := http.NewServeMux()
	root.Handle("/metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	root.Handle("/", r)
	return root
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func decodeUser(w http.ResponseWriter, r *http.Request) (models.User, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var u models.User
	if dec.Decode(&u) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "expected a single user object up to 8 KiB", http.StatusBadRequest)
		return u, false
	}
	u.Name = strings.TrimSpace(u.Name)
	u.Email = strings.TrimSpace(u.Email)
	if !u.Valid() {
		http.Error(w, "expected a name (1-100 characters) and a valid email address", http.StatusBadRequest)
		return u, false
	}
	return u, true
}

func (a *API) list(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, a.users.All())
}

func (a *API) create(w http.ResponseWriter, r *http.Request) {
	u, ok := decodeUser(w, r)
	if !ok {
		return
	}
	if u.ID != 0 {
		http.Error(w, "id is assigned by the server", http.StatusBadRequest)
		return
	}
	u = a.users.Create(u)
	w.Header().Set("Location", "/api/users/"+strconv.Itoa(u.ID))
	a.notify(w, "CREATE", u.ID)
	writeJSON(w, http.StatusCreated, u)
}

func (a *API) item(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(mux.Vars(r)["id"])
	if err != nil || id <= 0 {
		http.Error(w, "expected a positive user id", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodGet:
		if user, ok := a.users.Get(id); ok {
			writeJSON(w, http.StatusOK, user)
			return
		}
	case http.MethodPut:
		u, ok := decodeUser(w, r)
		if !ok {
			return
		}
		if u.ID != 0 && u.ID != id {
			http.Error(w, "id conflicts with path", http.StatusBadRequest)
			return
		}
		u.ID = id
		if a.users.Update(u) {
			a.notify(w, "UPDATE", id)
			writeJSON(w, http.StatusOK, u)
			return
		}
	case http.MethodDelete:
		if a.users.Delete(id) {
			a.notify(w, "DELETE", id)
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	http.Error(w, "user not found", http.StatusNotFound)
}
