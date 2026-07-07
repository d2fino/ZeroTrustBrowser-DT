// broker/internal/api/sessions.go
package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"broker/internal/auth"
	"broker/internal/k8s"
	"broker/internal/session"

	"github.com/go-chi/chi/v5"
)

type sessionResponse struct {
	ID        string    `json:"id"`
	WSPath    string    `json:"wsPath"`
	Target    string    `json:"target"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func toResponse(s *session.Session) sessionResponse {
	return sessionResponse{
		ID:        s.ID,
		WSPath:    "/ws/signal/" + s.ID,
		Target:    s.Target,
		ExpiresAt: s.ExpiresAt,
	}
}

func createSessionHandler(mgr *session.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, _ := r.Context().Value(auth.ClaimsContextKey).(*auth.Claims)

		var body struct {
			Target string `json:"target"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && err != io.EOF {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}

		s, err := mgr.Create(r.Context(), claims.Subject, body.Target)
		if err != nil {
			if errors.Is(err, k8s.ErrNoWarmPods) {
				http.Error(w, "no warm browser pods available, try again shortly", http.StatusServiceUnavailable)
				return
			}
			http.Error(w, "failed to create session", http.StatusInternalServerError)
			return
		}

		writeJSON(w, http.StatusCreated, toResponse(s))
	}
}

func getSessionHandler(mgr *session.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		s, ok := mgr.Get(id)
		if !ok {
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, toResponse(s))
	}
}

func deleteSessionHandler(mgr *session.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if _, ok := mgr.Get(id); !ok {
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}
		if err := mgr.Delete(r.Context(), id); err != nil {
			http.Error(w, "failed to delete session", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
