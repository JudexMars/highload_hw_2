package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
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
	users   *services.UserService
	mailbox *services.Mailbox
}

func NewRouter(users *services.UserService, mailbox *services.Mailbox, registry *prometheus.Registry) http.Handler {
	api := &API{users: users, mailbox: mailbox}
	r := mux.NewRouter().SkipClean(true)
	observe := metrics.Middleware(registry)
	limit := utils.RateLimit()
	protect := func(h http.Handler) http.Handler { return observe(limit(h)) }
	// Use one Mux route per path, including method mismatches, so the route
	// template is available for latency and error metrics on 405s as well.
	register := func(path string, methods map[string]http.HandlerFunc) {
		allowed := strings.Join(slices.Sorted(maps.Keys(methods)), ", ")
		fallback := protect(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Allow", allowed)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}))
		for method, handler := range methods {
			if path != "/metrics" || method != http.MethodGet {
				methods[method] = protect(handler).ServeHTTP
			}
		}
		r.HandleFunc(path, func(w http.ResponseWriter, req *http.Request) {
			if handler := methods[req.Method]; handler != nil {
				handler(w, req)
				return
			}
			fallback.ServeHTTP(w, req)
		})
	}
	for _, path := range []string{"/api/users", "/users"} {
		register(path, map[string]http.HandlerFunc{
			http.MethodGet:  api.list,
			http.MethodPost: api.create,
		})
		register(path+"/{id}", map[string]http.HandlerFunc{
			http.MethodGet:    withUserID(api.getUser),
			http.MethodPut:    withUserID(api.updateUser),
			http.MethodDelete: withUserID(api.deleteUser),
		})
	}
	register("/api/notifications/{event}", map[string]http.HandlerFunc{http.MethodGet: api.getNotification})
	scrape := promhttp.HandlerFor(registry, promhttp.HandlerOpts{})
	register("/metrics", map[string]http.HandlerFunc{http.MethodGet: scrape.ServeHTTP})
	r.NotFoundHandler = protect(http.NotFoundHandler())
	return r
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func decodeUser(w http.ResponseWriter, r *http.Request, id int) (models.User, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var input struct {
		ID    json.RawMessage `json:"id"`
		Name  string          `json:"name"`
		Email string          `json:"email"`
	}
	if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "expected a single user object up to 8 KiB", http.StatusBadRequest)
		return models.User{}, false
	}
	if input.ID != nil {
		var supplied int
		if id == 0 || json.Unmarshal(input.ID, &supplied) != nil || supplied != id {
			http.Error(w, "omit id on create or match the existing path id on update", http.StatusBadRequest)
			return models.User{}, false
		}
	}
	u := models.User{ID: id, Name: strings.TrimSpace(input.Name), Email: strings.TrimSpace(input.Email)}
	if !u.Valid() {
		http.Error(w, "expected a name (1-100 characters) and a valid email address", http.StatusBadRequest)
		return models.User{}, false
	}
	return u, true
}

func writeMutationResult(w http.ResponseWriter, eventID string, err error) bool {
	if errors.Is(err, services.ErrUserNotFound) {
		http.Error(w, "user not found", http.StatusNotFound)
		return false
	}
	if err != nil {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "notification queue unavailable", http.StatusServiceUnavailable)
		return false
	}
	w.Header().Set("X-Notification-URL", "/api/notifications/"+eventID)
	return true
}

func (a *API) list(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, a.users.All())
}

func (a *API) create(w http.ResponseWriter, r *http.Request) {
	u, ok := decodeUser(w, r, 0)
	if !ok {
		return
	}
	user, eventID, err := a.users.Create(u)
	if writeMutationResult(w, eventID, err) {
		w.Header().Set("Location", "/api/users/"+strconv.Itoa(user.ID))
		writeJSON(w, http.StatusCreated, user)
	}
}

func withUserID(next func(http.ResponseWriter, *http.Request, int)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(mux.Vars(r)["id"])
		if err != nil || id <= 0 {
			http.Error(w, "expected a positive user id", http.StatusBadRequest)
			return
		}
		next(w, r, id)
	}
}

func (a *API) getUser(w http.ResponseWriter, _ *http.Request, id int) {
	user, ok := a.users.Get(id)
	if !ok {
		http.Error(w, "user not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, user)
}

func (a *API) updateUser(w http.ResponseWriter, r *http.Request, id int) {
	u, ok := decodeUser(w, r, id)
	if !ok {
		return
	}
	eventID, err := a.users.Update(u)
	if writeMutationResult(w, eventID, err) {
		writeJSON(w, http.StatusOK, u)
	}
}

func (a *API) deleteUser(w http.ResponseWriter, _ *http.Request, id int) {
	eventID, err := a.users.Delete(id)
	if writeMutationResult(w, eventID, err) {
		w.WriteHeader(http.StatusNoContent)
	}
}
