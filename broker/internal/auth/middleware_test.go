package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMiddleware_ValidToken(t *testing.T) {
	a := NewStubAuthenticator([]byte("test-key"), 0)
	token, _ := a.IssueToken("user-123")

	var gotSubject string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims, _ := r.Context().Value(ClaimsContextKey).(*Claims)
		gotSubject = claims.Subject
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()

	Middleware(a)(next).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if gotSubject != "user-123" {
		t.Errorf("subject = %q, want user-123", gotSubject)
	}
}

func TestMiddleware_MissingHeader(t *testing.T) {
	a := NewStubAuthenticator([]byte("test-key"), 0)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("next handler should not be called")
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()

	Middleware(a)(next).ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestWSMiddleware_TokenInQueryParam(t *testing.T) {
	a := NewStubAuthenticator([]byte("test-key"), 0)
	token, _ := a.IssueToken("ws-user")

	var gotSubject string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims, _ := r.Context().Value(ClaimsContextKey).(*Claims)
		gotSubject = claims.Subject
		w.WriteHeader(http.StatusOK)
	})

	// A browser WebSocket handshake carries the JWT only in the query string.
	req := httptest.NewRequest(http.MethodGet, "/ws/signal/abc?token="+token, nil)
	rec := httptest.NewRecorder()
	WSMiddleware(a)(next).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if gotSubject != "ws-user" {
		t.Errorf("subject = %q, want ws-user", gotSubject)
	}
}

func TestWSMiddleware_MissingToken(t *testing.T) {
	a := NewStubAuthenticator([]byte("test-key"), 0)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("next handler should not be called")
	})

	req := httptest.NewRequest(http.MethodGet, "/ws/signal/abc", nil)
	rec := httptest.NewRecorder()
	WSMiddleware(a)(next).ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
