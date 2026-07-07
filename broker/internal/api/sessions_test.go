// broker/internal/api/sessions_test.go
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"broker/internal/auth"
	"broker/internal/k8s"
	"broker/internal/session"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func newTestRouter(t *testing.T) (http.Handler, *auth.StubAuthenticator) {
	t.Helper()
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "neko-warm-1",
			Namespace: "zerotrust-rbi",
			Labels:    map[string]string{"app": "neko", "pool": "warm"},
		},
		Status: corev1.PodStatus{PodIP: "10.0.0.5"},
	}
	client := fake.NewSimpleClientset(pod)
	claimer := k8s.NewPodClaimer(client, "zerotrust-rbi", "app=neko,pool=warm")
	mgr := session.NewManager(claimer, 30*time.Minute, nil)
	authr := auth.NewStubAuthenticator([]byte("test-key"), 0)

	return NewRouter(mgr, authr, authr), authr
}

func TestLogin_IssuesToken(t *testing.T) {
	router, _ := newTestRouter(t)

	req := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"subject":"user-123"}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode error = %v", err)
	}
	if body.Token == "" {
		t.Error("expected non-empty token")
	}
}

func TestSessionLifecycle_CreateGetDelete(t *testing.T) {
	router, authr := newTestRouter(t)
	token, _ := authr.IssueToken("user-123")
	authHeader := "Bearer " + token

	// Create
	createReq := httptest.NewRequest(http.MethodPost, "/sessions", nil)
	createReq.Header.Set("Authorization", authHeader)
	createRec := httptest.NewRecorder()
	router.ServeHTTP(createRec, createReq)

	if createRec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201, body=%s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		ID        string    `json:"id"`
		WSPath    string    `json:"wsPath"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
	if err := json.NewDecoder(createRec.Body).Decode(&created); err != nil {
		t.Fatalf("decode error = %v", err)
	}
	if created.ID == "" || created.WSPath == "" {
		t.Fatalf("incomplete response: %+v", created)
	}

	// Get
	getReq := httptest.NewRequest(http.MethodGet, "/sessions/"+created.ID, nil)
	getReq.Header.Set("Authorization", authHeader)
	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("get status = %d, want 200", getRec.Code)
	}

	// Delete
	delReq := httptest.NewRequest(http.MethodDelete, "/sessions/"+created.ID, nil)
	delReq.Header.Set("Authorization", authHeader)
	delRec := httptest.NewRecorder()
	router.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", delRec.Code)
	}

	// Get after delete -> 404
	getReq2 := httptest.NewRequest(http.MethodGet, "/sessions/"+created.ID, nil)
	getReq2.Header.Set("Authorization", authHeader)
	getRec2 := httptest.NewRecorder()
	router.ServeHTTP(getRec2, getReq2)
	if getRec2.Code != http.StatusNotFound {
		t.Fatalf("get-after-delete status = %d, want 404", getRec2.Code)
	}
}

func TestSessions_RequireAuth(t *testing.T) {
	router, _ := newTestRouter(t)
	req := httptest.NewRequest(http.MethodPost, "/sessions", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	_ = context.Background()
}
