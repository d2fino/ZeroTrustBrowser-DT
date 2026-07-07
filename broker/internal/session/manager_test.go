// broker/internal/session/manager_test.go
package session

import (
	"context"
	"testing"
	"time"

	"broker/internal/k8s"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func newTestManager(t *testing.T, ttl time.Duration) *Manager {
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
	return NewManager(claimer, ttl, nil)
}

func TestCreate_ClaimsPodAndSetsExpiry(t *testing.T) {
	mgr := newTestManager(t, 30*time.Minute)

	s, err := mgr.Create(context.Background(), "user-123", "")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if s.PodName != "neko-warm-1" {
		t.Errorf("PodName = %q, want neko-warm-1", s.PodName)
	}
	if s.PodIP != "10.0.0.5" {
		t.Errorf("PodIP = %q, want 10.0.0.5", s.PodIP)
	}
	if !s.ExpiresAt.After(time.Now()) {
		t.Error("ExpiresAt should be in the future")
	}

	got, ok := mgr.Get(s.ID)
	if !ok || got.ID != s.ID {
		t.Fatal("Get() did not return the created session")
	}
}

func TestDelete_ReleasesPodAndForgetsSession(t *testing.T) {
	mgr := newTestManager(t, 30*time.Minute)
	s, err := mgr.Create(context.Background(), "user-123", "")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if err := mgr.Delete(context.Background(), s.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	if _, ok := mgr.Get(s.ID); ok {
		t.Error("Get() should not find a deleted session")
	}
}

func TestReaper_ExpiresSessionsPastTTL(t *testing.T) {
	mgr := newTestManager(t, 10*time.Millisecond)
	s, err := mgr.Create(context.Background(), "user-123", "")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go mgr.StartReaper(ctx, 5*time.Millisecond)

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if _, ok := mgr.Get(s.ID); !ok {
			return // reaped, test passes
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("session was not reaped after TTL expiry within 500ms")
}
