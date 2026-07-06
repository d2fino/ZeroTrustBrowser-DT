package auth

import "testing"

func TestStubAuthenticator_IssueAndAuthenticate(t *testing.T) {
	a := NewStubAuthenticator([]byte("test-key"), 0)

	token, err := a.IssueToken("user-123")
	if err != nil {
		t.Fatalf("IssueToken() error = %v", err)
	}

	claims, err := a.Authenticate(nil, token)
	if err != nil {
		t.Fatalf("Authenticate() error = %v", err)
	}
	if claims.Subject != "user-123" {
		t.Errorf("Subject = %q, want user-123", claims.Subject)
	}
}

func TestStubAuthenticator_RejectsGarbage(t *testing.T) {
	a := NewStubAuthenticator([]byte("test-key"), 0)
	if _, err := a.Authenticate(nil, "not-a-jwt"); err == nil {
		t.Fatal("Authenticate() expected error for garbage token, got nil")
	}
}

func TestStubAuthenticator_RejectsWrongKey(t *testing.T) {
	issuer := NewStubAuthenticator([]byte("key-a"), 0)
	verifier := NewStubAuthenticator([]byte("key-b"), 0)

	token, err := issuer.IssueToken("user-123")
	if err != nil {
		t.Fatalf("IssueToken() error = %v", err)
	}
	if _, err := verifier.Authenticate(nil, token); err == nil {
		t.Fatal("Authenticate() expected error for token signed with different key, got nil")
	}
}
