// broker/internal/session/session.go
package session

import "time"

type Session struct {
	ID          string
	PodName     string
	PodIP       string
	UserSubject string
	Target      string
	CreatedAt   time.Time
	ExpiresAt   time.Time
}
