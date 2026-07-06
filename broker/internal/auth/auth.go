package auth

import "context"

type Claims struct {
	Subject string
}

type Authenticator interface {
	Authenticate(ctx context.Context, token string) (*Claims, error)
}

type contextKey string

const ClaimsContextKey contextKey = "auth.claims"
