// broker/internal/api/router.go
package api

import (
	"net/http"

	"broker/internal/auth"
	"broker/internal/session"

	"github.com/go-chi/chi/v5"
)

func NewRouter(mgr *session.Manager, authr auth.Authenticator, issuer *auth.StubAuthenticator) http.Handler {
	r := chi.NewRouter()

	r.Post("/auth/login", loginHandler(issuer))

	r.Group(func(r chi.Router) {
		r.Use(auth.Middleware(authr))
		r.Post("/sessions", createSessionHandler(mgr))
		r.Get("/sessions/{id}", getSessionHandler(mgr))
		r.Delete("/sessions/{id}", deleteSessionHandler(mgr))
	})

	return r
}
