package auth

import (
	"context"
	"net/http"
	"strings"
)

func Middleware(a Authenticator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			header := r.Header.Get("Authorization")
			token, ok := strings.CutPrefix(header, "Bearer ")
			if !ok || token == "" {
				http.Error(w, "missing bearer token", http.StatusUnauthorized)
				return
			}

			claims, err := a.Authenticate(r.Context(), token)
			if err != nil {
				http.Error(w, "invalid token", http.StatusUnauthorized)
				return
			}

			ctx := context.WithValue(r.Context(), ClaimsContextKey, claims)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// WSMiddleware authenticates from a "token" query parameter instead of the
// Authorization header. Browsers cannot set custom headers on a WebSocket
// handshake, so the signaling WebSocket must carry its JWT in the URL query
// (e.g. /ws/signal/{id}?token=<jwt>). Falls back to the Authorization header
// so non-browser clients (tests, CLIs) still work.
func WSMiddleware(a Authenticator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token := r.URL.Query().Get("token")
			if token == "" {
				if h := r.Header.Get("Authorization"); h != "" {
					token, _ = strings.CutPrefix(h, "Bearer ")
				}
			}
			if token == "" {
				http.Error(w, "missing token query parameter", http.StatusUnauthorized)
				return
			}

			claims, err := a.Authenticate(r.Context(), token)
			if err != nil {
				http.Error(w, "invalid token", http.StatusUnauthorized)
				return
			}

			ctx := context.WithValue(r.Context(), ClaimsContextKey, claims)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
