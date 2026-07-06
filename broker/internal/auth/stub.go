package auth

import (
	"context"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// StubAuthenticator issues and validates broker-signed JWTs directly. It
// stands in for a real OIDC IdP: swap it for an implementation that
// validates IdP-issued tokens against a JWKS (e.g. via coreos/go-oidc)
// without touching any caller of the Authenticator interface.
type StubAuthenticator struct {
	signingKey []byte
	ttl        time.Duration
}

func NewStubAuthenticator(signingKey []byte, ttl time.Duration) *StubAuthenticator {
	if ttl == 0 {
		ttl = 15 * time.Minute
	}
	return &StubAuthenticator{signingKey: signingKey, ttl: ttl}
}

func (s *StubAuthenticator) IssueToken(subject string) (string, error) {
	claims := jwt.RegisteredClaims{
		Subject:   subject,
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(s.ttl)),
		IssuedAt:  jwt.NewNumericDate(time.Now()),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(s.signingKey)
}

func (s *StubAuthenticator) Authenticate(ctx context.Context, tokenString string) (*Claims, error) {
	claims := &jwt.RegisteredClaims{}
	_, err := jwt.ParseWithClaims(tokenString, claims, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return s.signingKey, nil
	})
	if err != nil {
		return nil, err
	}
	if claims.Subject == "" {
		return nil, errors.New("token missing subject")
	}
	return &Claims{Subject: claims.Subject}, nil
}
