// broker/internal/session/manager.go
package session

import (
	"context"
	"log"
	"sync"
	"time"

	"broker/internal/browser"
	"broker/internal/k8s"

	"github.com/google/uuid"
)

type Manager struct {
	mu        sync.RWMutex
	byID      map[string]*Session
	claimer   *k8s.PodClaimer
	ttl       time.Duration
	navigator browser.Navigator
}

func NewManager(claimer *k8s.PodClaimer, ttl time.Duration, navigator browser.Navigator) *Manager {
	return &Manager{
		byID:      make(map[string]*Session),
		claimer:   claimer,
		ttl:       ttl,
		navigator: navigator,
	}
}

func (m *Manager) Create(ctx context.Context, userSubject, target string) (*Session, error) {
	id := uuid.NewString()

	pod, err := m.claimer.Claim(ctx, id)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	s := &Session{
		ID:          id,
		PodName:     pod.Name,
		PodIP:       pod.Status.PodIP,
		UserSubject: userSubject,
		Target:      target,
		CreatedAt:   now,
		ExpiresAt:   now.Add(m.ttl),
	}

	m.mu.Lock()
	m.byID[id] = s
	m.mu.Unlock()

	// Best-effort navigation: a blank browser is a degraded session, not a
	// failed one, so we never fail Create because of a navigation error.
	if target != "" && m.navigator != nil {
		if err := m.navigator.Navigate(ctx, pod.Name, target); err != nil {
			log.Printf("session: navigate pod %s (session %s) to %q failed: %v", pod.Name, id, target, err)
		}
	}

	return s, nil
}

func (m *Manager) Get(id string) (*Session, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.byID[id]
	return s, ok
}

func (m *Manager) Delete(ctx context.Context, id string) error {
	m.mu.Lock()
	s, ok := m.byID[id]
	if ok {
		delete(m.byID, id)
	}
	m.mu.Unlock()

	if !ok {
		return nil
	}
	return m.claimer.Release(ctx, s.PodName)
}

// StartReaper enforces the hard server-side TTL: it runs until ctx is
// cancelled, force-releasing any session past ExpiresAt regardless of
// client behavior.
func (m *Manager) StartReaper(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.reapExpired(ctx)
		}
	}
}

func (m *Manager) reapExpired(ctx context.Context) {
	now := time.Now()

	m.mu.RLock()
	var expired []*Session
	for _, s := range m.byID {
		if now.After(s.ExpiresAt) {
			expired = append(expired, s)
		}
	}
	m.mu.RUnlock()

	for _, s := range expired {
		_ = m.Delete(ctx, s.ID)
	}
}
