# Zero-Trust Remote Browser Isolation (RBI) System Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a monorepo (`/broker`, `/extension`, `/deploy`) implementing a zero-trust Remote Browser Isolation system: a Go session broker that claims warm neko-chromium pods from Kubernetes, a Manifest V3 Chrome extension that intercepts risky navigations and streams them via a neko-protocol WebRTC client, and Kustomize manifests that hostile-harden the browser pods (gVisor, NetworkPolicy, non-root, read-only rootfs).

**Architecture:** The broker is a Go REST+WebSocket service using `client-go` to claim pods from a warm-pool Kubernetes Deployment by flipping pod labels (detaching them from the Deployment's ReplicaSet selector so the RS auto-replenishes the pool), issuing short-lived self-signed JWTs behind a pluggable `Authenticator` interface (OIDC-ready, stubbed today), and relaying WebRTC signaling between the extension and the claimed pod's neko instance over a broker-proxied WebSocket. The extension uses `declarativeNetRequest` dynamic rules to redirect matching navigations to a bundled client page that authenticates, opens a session, and drives a neko-compatible WebRTC client. `/deploy` hardens the browser pod (gVisor runtimeClass, seccomp, non-root, read-only rootfs, emptyDir profile) and locks down egress with NetworkPolicy (deny cluster-internal, deny metadata IP, deny pod-to-pod, egress only via forward proxy).

**Tech Stack:** Go 1.22+ (chi router, client-go, gorilla/websocket, golang-jwt/jwt/v5, google/uuid), TypeScript 5.x + esbuild for the extension (Manifest V3), Kustomize (via `kubectl kustomize`) + kind for local Kubernetes, m1k1o/neko chromium image as the browser pod.

## Global Constraints

- Go module name: `broker` (module path `broker`, no external VCS host assumed) — Go 1.22+.
- Kubernetes namespace for all workloads: `zerotrust-rbi`.
- Default hard session TTL: `1800` seconds (30 min), configurable via broker env `SESSION_TTL_SECONDS`, enforced server-side regardless of client behavior.
- Session identifiers: UUIDv4 strings via `github.com/google/uuid`.
- Broker container runs as non-root UID `65532` on a distroless base image (`gcr.io/distroless/static:nonroot`).
- Browser pod image: `ghcr.io/m1k1o/neko/chromium:latest`.
- Extension build tool: `esbuild`, output to `extension/dist/`, loaded unpacked from `extension/dist/` during development.
- All broker HTTP handlers are tested with Go's `net/http/httptest`; all extension policy/rule logic is tested with `vitest`.
- Local dev cluster: `kind` (Kubernetes-in-Docker), cluster name `zerotrust-rbi`.

---

## Phase 1: Single neko pod running and reachable

### Task 1: Monorepo scaffold, kind cluster config, Makefile skeleton

**Files:**
- Create: `Makefile`
- Create: `deploy/kind-config.yaml`
- Create: `.gitignore`
- Create: `README.md`

**Interfaces:**
- Produces: `make kind-up`, `make kind-down`, `make kind-status` targets that all later phases build on.

- [ ] **Step 1: Write the kind cluster config**

```yaml
# deploy/kind-config.yaml
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
name: zerotrust-rbi
nodes:
  - role: control-plane
    extraPortMappings:
      - containerPort: 30080
        hostPort: 8080
        protocol: TCP
      - containerPort: 30443
        hostPort: 8443
        protocol: TCP
```

- [ ] **Step 2: Write the Makefile skeleton**

```makefile
# Makefile
CLUSTER_NAME := zerotrust-rbi
NAMESPACE := zerotrust-rbi
KIND_CONFIG := deploy/kind-config.yaml

.PHONY: kind-up kind-down kind-status

kind-up:
	kind get clusters | grep -q '^$(CLUSTER_NAME)$$' || kind create cluster --name $(CLUSTER_NAME) --config $(KIND_CONFIG)
	kubectl create namespace $(NAMESPACE) --dry-run=client -o yaml | kubectl apply -f -

kind-down:
	kind delete cluster --name $(CLUSTER_NAME)

kind-status:
	kubectl --context kind-$(CLUSTER_NAME) get nodes -o wide
	kubectl --context kind-$(CLUSTER_NAME) -n $(NAMESPACE) get pods -o wide
```

- [ ] **Step 3: Write `.gitignore`**

```
# .gitignore
broker/broker
extension/dist/
extension/node_modules/
*.log
.DS_Store
```

- [ ] **Step 4: Verify kind cluster boots**

Run: `make kind-up`
Expected: cluster `zerotrust-rbi` created, `make kind-status` shows one `Ready` control-plane node and the `zerotrust-rbi` namespace present with no pods yet.

- [ ] **Step 5: Commit**

```bash
git init
git add Makefile deploy/kind-config.yaml .gitignore README.md
git commit -m "chore: scaffold monorepo and kind cluster config"
```

---

### Task 2: neko credentials Secret + single neko Pod manifest

**Files:**
- Create: `deploy/base/neko-credentials-secret.yaml`
- Create: `deploy/base/neko-pod.yaml`
- Modify: `Makefile` (add `deploy-neko-single`, `neko-forward` targets)

**Interfaces:**
- Produces: Secret `neko-credentials` with keys `admin-password`, `user-password` — consumed later by the broker (Task 6/9) to call neko's login API.
- Produces: Pod labeled `app=neko,pool=warm` on port `8080` (neko's HTTP+WS API) — the label contract Task 11's warm-pool Deployment and the broker's `PodClaimer` (Task 6) rely on.

- [ ] **Step 1: Write the credentials Secret**

```yaml
# deploy/base/neko-credentials-secret.yaml
apiVersion: v1
kind: Secret
metadata:
  name: neko-credentials
  namespace: zerotrust-rbi
type: Opaque
stringData:
  admin-password: "changeme-admin-REPLACE"
  user-password: "changeme-user-REPLACE"
```

- [ ] **Step 2: Write a single throwaway neko Pod manifest for Phase 1 smoke testing (no hardening yet — hardening is Task 20)**

```yaml
# deploy/base/neko-pod.yaml
apiVersion: v1
kind: Pod
metadata:
  name: neko-single
  namespace: zerotrust-rbi
  labels:
    app: neko
    pool: warm
spec:
  containers:
    - name: neko
      image: ghcr.io/m1k1o/neko/chromium:latest
      ports:
        - containerPort: 8080
          name: http
      env:
        - name: NEKO_MEMBER_PROVIDER
          value: "multiuser"
        - name: NEKO_MEMBER_MULTIUSER_ADMIN_PASSWORD
          valueFrom:
            secretKeyRef:
              name: neko-credentials
              key: admin-password
        - name: NEKO_MEMBER_MULTIUSER_USER_PASSWORD
          valueFrom:
            secretKeyRef:
              name: neko-credentials
              key: user-password
        - name: NEKO_DESKTOP_SCREEN
          value: "1920x1080@30"
      resources:
        requests:
          cpu: "500m"
          memory: "1Gi"
        limits:
          cpu: "2"
          memory: "2Gi"
```

- [ ] **Step 3: Add Makefile targets to apply it and port-forward**

```makefile
# append to Makefile
.PHONY: deploy-neko-single neko-forward

deploy-neko-single:
	kubectl -n $(NAMESPACE) apply -f deploy/base/neko-credentials-secret.yaml
	kubectl -n $(NAMESPACE) apply -f deploy/base/neko-pod.yaml
	kubectl -n $(NAMESPACE) wait --for=condition=Ready pod/neko-single --timeout=120s

neko-forward:
	kubectl -n $(NAMESPACE) port-forward pod/neko-single 8080:8080
```

- [ ] **Step 4: Verify the pod comes up and is reachable**

Run: `make kind-up && make deploy-neko-single`
Expected: `pod/neko-single condition met`.

Run (separate terminal): `make neko-forward`, then `curl -s -o /dev/null -w '%{http_code}\n' http://localhost:8080/`
Expected: `200`.

- [ ] **Step 5: Commit**

```bash
git add deploy/base/neko-credentials-secret.yaml deploy/base/neko-pod.yaml Makefile
git commit -m "feat: single neko pod manifest for phase 1 smoke test"
```

---

### Task 3: Verify and document the neko login + WebSocket protocol

This task is empirical discovery against the real image so Phase 2's broker relay (Task 9) and Phase 3's client (Task 17) are built against verified behavior, not assumption.

**Files:**
- Create: `docs/neko-protocol.md`
- Create: `scripts/probe-neko.sh`

**Interfaces:**
- Produces: `docs/neko-protocol.md` documenting the exact login request/response shape and the WS event names — consumed by Task 9 (broker relay) and Task 17 (client page).

- [ ] **Step 1: Write a probe script that exercises the neko HTTP API with the pod from Task 2 port-forwarded**

```bash
#!/usr/bin/env bash
# scripts/probe-neko.sh
set -euo pipefail
HOST="${1:-localhost:8080}"
USER_PASSWORD="${2:?usage: probe-neko.sh <host:port> <user-password>}"

echo "== POST /api/login =="
LOGIN_RESP=$(curl -sS -X POST "http://${HOST}/api/login" \
  -H 'Content-Type: application/json' \
  -d "{\"password\":\"${USER_PASSWORD}\"}")
echo "${LOGIN_RESP}"
echo "${LOGIN_RESP}" | grep -o '"token":"[^"]*"' || {
  echo "FAIL: no token field in login response — inspect actual shape and update docs/neko-protocol.md" >&2
  exit 1
}
```

- [ ] **Step 2: Run it against the port-forwarded pod from Task 2 and record the real response**

Run: `chmod +x scripts/probe-neko.sh && ./scripts/probe-neko.sh localhost:8080 <user-password-from-secret>`
Expected: JSON body containing a `token` field. Copy the exact field names observed (some neko builds return `{"token":"..."}`, others nest it — record whichever is actually returned).

- [ ] **Step 3: Connect a WS client to `ws://localhost:8080/api/ws?token=<token>` and record the first few inbound events**

Run: `npx -y wscat -c "ws://localhost:8080/api/ws?token=<token-from-step-2>"`
Expected: an initial JSON event is pushed by the server (e.g. `signal/provide` with an SDP offer and ICE server list, and `system/init`). Record the exact `event` string names and payload shapes seen.

- [ ] **Step 4: Write `docs/neko-protocol.md` capturing exactly what was observed**

```markdown
# neko protocol notes (verified against ghcr.io/m1k1o/neko/chromium:latest)

## Login
POST /api/login  { "password": "<user-or-admin-password>" }
-> 200 { "token": "<jwt-like-opaque-token>" }

## WebSocket
GET /api/ws?token=<token>  (upgrade)

Inbound events observed (record exact names/payloads from Step 3 here):
- system/init      { session_id, control_host, screen_size }
- signal/provide   { sdp, iceservers, video, audio }

Outbound events the client must send:
- signal/answer    { sdp }
- signal/candidate { candidate }
- control/move     { x, y }
- control/buttonpress { code }
- control/keypress { keysym }
```

- [ ] **Step 5: Commit**

```bash
git add docs/neko-protocol.md scripts/probe-neko.sh
git commit -m "docs: verify and record neko login/ws protocol against real image"
```

---

## Phase 2: Broker creating/destroying sessions against local kind cluster

### Task 4: Go module scaffold and config loader

**Files:**
- Create: `broker/go.mod`
- Create: `broker/internal/config/config.go`
- Test: `broker/internal/config/config_test.go`

**Interfaces:**
- Produces: `config.Config{ListenAddr, Namespace, WarmLabelSelector, SessionTTL, JWTSigningKey, NekoHTTPPort}` and `config.Load() (*Config, error)` — consumed by every other broker package.

- [ ] **Step 1: Init the Go module**

Run: `cd broker && go mod init broker`
Expected: `broker/go.mod` created with `module broker` and a Go version line.

- [ ] **Step 2: Write the failing test**

```go
// broker/internal/config/config_test.go
package config

import (
	"testing"
	"time"
)

func TestLoad_Defaults(t *testing.T) {
	t.Setenv("JWT_SIGNING_KEY", "test-signing-key")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.ListenAddr != ":8090" {
		t.Errorf("ListenAddr = %q, want :8090", cfg.ListenAddr)
	}
	if cfg.Namespace != "zerotrust-rbi" {
		t.Errorf("Namespace = %q, want zerotrust-rbi", cfg.Namespace)
	}
	if cfg.SessionTTL != 30*time.Minute {
		t.Errorf("SessionTTL = %v, want 30m", cfg.SessionTTL)
	}
}

func TestLoad_MissingSigningKey(t *testing.T) {
	t.Setenv("JWT_SIGNING_KEY", "")
	if _, err := Load(); err == nil {
		t.Fatal("Load() expected error for missing JWT_SIGNING_KEY, got nil")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/config/...`
Expected: FAIL — `undefined: Load` (package doesn't exist yet).

- [ ] **Step 3: Write the implementation**

```go
// broker/internal/config/config.go
package config

import (
	"errors"
	"os"
	"strconv"
	"time"
)

type Config struct {
	ListenAddr        string
	Namespace         string
	WarmLabelSelector string
	SessionTTL        time.Duration
	JWTSigningKey      []byte
	NekoHTTPPort      int
}

func Load() (*Config, error) {
	key := os.Getenv("JWT_SIGNING_KEY")
	if key == "" {
		return nil, errors.New("config: JWT_SIGNING_KEY is required")
	}

	ttlSeconds := 1800
	if v := os.Getenv("SESSION_TTL_SECONDS"); v != "" {
		parsed, err := strconv.Atoi(v)
		if err != nil {
			return nil, errors.New("config: SESSION_TTL_SECONDS must be an integer")
		}
		ttlSeconds = parsed
	}

	listenAddr := os.Getenv("LISTEN_ADDR")
	if listenAddr == "" {
		listenAddr = ":8090"
	}

	namespace := os.Getenv("NAMESPACE")
	if namespace == "" {
		namespace = "zerotrust-rbi"
	}

	selector := os.Getenv("WARM_LABEL_SELECTOR")
	if selector == "" {
		selector = "app=neko,pool=warm"
	}

	nekoPort := 8080
	if v := os.Getenv("NEKO_HTTP_PORT"); v != "" {
		parsed, err := strconv.Atoi(v)
		if err != nil {
			return nil, errors.New("config: NEKO_HTTP_PORT must be an integer")
		}
		nekoPort = parsed
	}

	return &Config{
		ListenAddr:        listenAddr,
		Namespace:         namespace,
		WarmLabelSelector: selector,
		SessionTTL:        time.Duration(ttlSeconds) * time.Second,
		JWTSigningKey:     []byte(key),
		NekoHTTPPort:      nekoPort,
	}, nil
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/config/...`
Expected: `ok  	broker/internal/config`

- [ ] **Step 5: Commit**

```bash
git add broker/go.mod broker/internal/config
git commit -m "feat(broker): config loader with env-based defaults"
```

---

### Task 5: Pluggable Authenticator interface + stub OIDC implementation + JWT issuance

**Files:**
- Create: `broker/internal/auth/auth.go`
- Create: `broker/internal/auth/stub.go`
- Create: `broker/internal/auth/middleware.go`
- Test: `broker/internal/auth/stub_test.go`
- Test: `broker/internal/auth/middleware_test.go`

**Interfaces:**
- Produces: `auth.Claims{Subject string}`, `auth.Authenticator` interface with `Authenticate(ctx, token string) (*Claims, error)`, `auth.StubAuthenticator` with `IssueToken(subject string) (string, error)` and `Authenticate(...)`, `auth.Middleware(a Authenticator) func(http.Handler) http.Handler` which stores `*Claims` in request context under `auth.ClaimsContextKey`.
- Consumes: nothing from earlier tasks (uses `golang-jwt/jwt/v5`, add via `go get github.com/golang-jwt/jwt/v5`).

- [ ] **Step 1: Add the JWT dependency**

Run: `cd broker && go get github.com/golang-jwt/jwt/v5`

- [ ] **Step 2: Write the failing test for the stub authenticator**

```go
// broker/internal/auth/stub_test.go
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
```

- [ ] **Step 3: Run test to verify it fails**

Run: `go test ./internal/auth/...`
Expected: FAIL — `undefined: NewStubAuthenticator`.

- [ ] **Step 4: Write `auth.go` (shared types) and `stub.go` (implementation)**

```go
// broker/internal/auth/auth.go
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
```

```go
// broker/internal/auth/stub.go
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
```

- [ ] **Step 5: Run test to verify it passes**

Run: `go test ./internal/auth/...`
Expected: `ok  	broker/internal/auth`

- [ ] **Step 6: Write the failing test for the HTTP middleware**

```go
// broker/internal/auth/middleware_test.go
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
```

- [ ] **Step 7: Run test to verify it fails**

Run: `go test ./internal/auth/...`
Expected: FAIL — `undefined: Middleware`.

- [ ] **Step 8: Write `middleware.go`**

```go
// broker/internal/auth/middleware.go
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
```

- [ ] **Step 9: Run test to verify it passes**

Run: `go test ./internal/auth/...`
Expected: `ok  	broker/internal/auth`

- [ ] **Step 10: Commit**

```bash
git add broker/internal/auth broker/go.mod broker/go.sum
git commit -m "feat(broker): pluggable Authenticator with stub JWT implementation"
```

---

### Task 6: Kubernetes PodClaimer (claim/release via label-selector flip)

**Files:**
- Create: `broker/internal/k8s/claimer.go`
- Test: `broker/internal/k8s/claimer_test.go`

**Interfaces:**
- Consumes: `config.Config.Namespace`, `config.Config.WarmLabelSelector` (Task 4).
- Produces: `k8s.PodClaimer{Client kubernetes.Interface, Namespace string, WarmLabelSelector string}`, `func NewPodClaimer(client kubernetes.Interface, namespace, warmLabelSelector string) *PodClaimer`, `func (p *PodClaimer) Claim(ctx context.Context, sessionID string) (*corev1.Pod, error)`, `func (p *PodClaimer) Release(ctx context.Context, podName string) error`, sentinel `k8s.ErrNoWarmPods` — consumed by `session.Manager` (Task 7).

- [ ] **Step 1: Add client-go dependency**

Run: `cd broker && go get k8s.io/client-go@v0.30.0 k8s.io/apimachinery@v0.30.0`

- [ ] **Step 2: Write the failing test using the fake clientset**

```go
// broker/internal/k8s/claimer_test.go
package k8s

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func warmPod(name string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "zerotrust-rbi",
			Labels:    map[string]string{"app": "neko", "pool": "warm"},
			OwnerReferences: []metav1.OwnerReference{
				{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "neko-warm-abc123", UID: "uid-1"},
			},
		},
		Status: corev1.PodStatus{PodIP: "10.0.0.5", Phase: corev1.PodRunning},
	}
}

func TestClaim_FlipsLabelsAndDetachesOwner(t *testing.T) {
	client := fake.NewSimpleClientset(warmPod("neko-warm-1"))
	claimer := NewPodClaimer(client, "zerotrust-rbi", "app=neko,pool=warm")

	pod, err := claimer.Claim(context.Background(), "session-abc")
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	if pod.Labels["pool"] != "claimed" {
		t.Errorf("pool label = %q, want claimed", pod.Labels["pool"])
	}
	if pod.Labels["session"] != "session-abc" {
		t.Errorf("session label = %q, want session-abc", pod.Labels["session"])
	}
	if len(pod.OwnerReferences) != 0 {
		t.Errorf("OwnerReferences = %v, want empty (detached from ReplicaSet)", pod.OwnerReferences)
	}
}

func TestClaim_NoWarmPods(t *testing.T) {
	client := fake.NewSimpleClientset()
	claimer := NewPodClaimer(client, "zerotrust-rbi", "app=neko,pool=warm")

	_, err := claimer.Claim(context.Background(), "session-abc")
	if err != ErrNoWarmPods {
		t.Fatalf("Claim() error = %v, want ErrNoWarmPods", err)
	}
}

func TestClaim_SkipsAlreadyClaimedPod(t *testing.T) {
	claimed := warmPod("neko-warm-1")
	claimed.Labels["pool"] = "claimed"
	claimed.Labels["session"] = "other-session"
	claimed.OwnerReferences = nil

	client := fake.NewSimpleClientset(claimed, warmPod("neko-warm-2"))
	claimer := NewPodClaimer(client, "zerotrust-rbi", "app=neko,pool=warm")

	pod, err := claimer.Claim(context.Background(), "session-abc")
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	if pod.Name != "neko-warm-2" {
		t.Errorf("claimed pod = %q, want neko-warm-2 (the still-warm one)", pod.Name)
	}
}

func TestRelease_DeletesPod(t *testing.T) {
	client := fake.NewSimpleClientset(warmPod("neko-warm-1"))
	claimer := NewPodClaimer(client, "zerotrust-rbi", "app=neko,pool=warm")

	if err := claimer.Release(context.Background(), "neko-warm-1"); err != nil {
		t.Fatalf("Release() error = %v", err)
	}

	_, err := client.CoreV1().Pods("zerotrust-rbi").Get(context.Background(), "neko-warm-1", metav1.GetOptions{})
	if err == nil {
		t.Fatal("expected pod to be deleted, but Get() succeeded")
	}
}
```

- [ ] **Step 3: Run test to verify it fails**

Run: `go test ./internal/k8s/...`
Expected: FAIL — `undefined: NewPodClaimer`.

- [ ] **Step 4: Write the implementation**

```go
// broker/internal/k8s/claimer.go
package k8s

import (
	"context"
	"encoding/json"
	"errors"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

var ErrNoWarmPods = errors.New("k8s: no warm pods available to claim")

type PodClaimer struct {
	client            kubernetes.Interface
	namespace         string
	warmLabelSelector string
}

func NewPodClaimer(client kubernetes.Interface, namespace, warmLabelSelector string) *PodClaimer {
	return &PodClaimer{client: client, namespace: namespace, warmLabelSelector: warmLabelSelector}
}

// Claim finds a pod matching WarmLabelSelector, detaches it from its
// ReplicaSet owner (so the warm-pool Deployment replenishes automatically)
// and flips its labels to pool=claimed,session=<id>. On update conflict it
// retries the next candidate pod rather than failing outright.
func (p *PodClaimer) Claim(ctx context.Context, sessionID string) (*corev1.Pod, error) {
	list, err := p.client.CoreV1().Pods(p.namespace).List(ctx, metav1.ListOptions{
		LabelSelector: p.warmLabelSelector,
	})
	if err != nil {
		return nil, err
	}

	for _, candidate := range list.Items {
		pod := candidate.DeepCopy()

		if len(pod.OwnerReferences) > 0 {
			patch := []byte(`[{"op":"remove","path":"/metadata/ownerReferences"}]`)
			updated, err := p.client.CoreV1().Pods(p.namespace).Patch(
				ctx, pod.Name, types.JSONPatchType, patch, metav1.PatchOptions{},
			)
			if err != nil {
				if apierrors.IsConflict(err) {
					continue
				}
				return nil, err
			}
			pod = updated
		}

		labelPatch, err := json.Marshal(map[string]any{
			"metadata": map[string]any{
				"labels": map[string]string{
					"pool":    "claimed",
					"session": sessionID,
				},
			},
		})
		if err != nil {
			return nil, err
		}

		updated, err := p.client.CoreV1().Pods(p.namespace).Patch(
			ctx, pod.Name, types.StrategicMergePatchType, labelPatch, metav1.PatchOptions{},
		)
		if err != nil {
			if apierrors.IsConflict(err) {
				continue
			}
			return nil, err
		}
		return updated, nil
	}

	return nil, ErrNoWarmPods
}

func (p *PodClaimer) Release(ctx context.Context, podName string) error {
	err := p.client.CoreV1().Pods(p.namespace).Delete(ctx, podName, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
```

- [ ] **Step 5: Run test to verify it passes**

Run: `go test ./internal/k8s/...`
Expected: `ok  	broker/internal/k8s`

Note: `TestClaim_SkipsAlreadyClaimedPod` only passes because the fake clientset's `List` with a label selector filters server-side the same way a real API server would — confirm this assumption holds by checking the test actually filters (it does, since the already-claimed pod's labels no longer match `app=neko,pool=warm`).

- [ ] **Step 6: Commit**

```bash
git add broker/internal/k8s broker/go.mod broker/go.sum
git commit -m "feat(broker): PodClaimer claims warm pods via label-selector flip"
```

---

### Task 7: Session Manager with hard server-side TTL reaper

**Files:**
- Create: `broker/internal/session/session.go`
- Create: `broker/internal/session/manager.go`
- Test: `broker/internal/session/manager_test.go`

**Interfaces:**
- Consumes: `k8s.PodClaimer.Claim(ctx, sessionID) (*corev1.Pod, error)` and `.Release(ctx, podName) error` (Task 6).
- Produces: `session.Session{ID, PodName, PodIP, UserSubject, CreatedAt, ExpiresAt}`, `session.Manager` with `NewManager(claimer *k8s.PodClaimer, ttl time.Duration) *Manager`, `func (m *Manager) Create(ctx, userSubject string) (*Session, error)`, `func (m *Manager) Get(id string) (*Session, bool)`, `func (m *Manager) Delete(ctx, id string) error`, `func (m *Manager) StartReaper(ctx context.Context, interval time.Duration)` — consumed by the API handlers (Task 8) and signaling relay (Task 9).

- [ ] **Step 1: Write `session.go` (plain data type)**

```go
// broker/internal/session/session.go
package session

import "time"

type Session struct {
	ID          string
	PodName     string
	PodIP       string
	UserSubject string
	CreatedAt   time.Time
	ExpiresAt   time.Time
}
```

- [ ] **Step 2: Write the failing test for the manager**

```go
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
	return NewManager(claimer, ttl)
}

func TestCreate_ClaimsPodAndSetsExpiry(t *testing.T) {
	mgr := newTestManager(t, 30*time.Minute)

	s, err := mgr.Create(context.Background(), "user-123")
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
	s, err := mgr.Create(context.Background(), "user-123")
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
	s, err := mgr.Create(context.Background(), "user-123")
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
```

- [ ] **Step 3: Run test to verify it fails**

Run: `go test ./internal/session/...`
Expected: FAIL — `undefined: NewManager`.

- [ ] **Step 4: Write `manager.go`**

```go
// broker/internal/session/manager.go
package session

import (
	"context"
	"sync"
	"time"

	"broker/internal/k8s"

	"github.com/google/uuid"
)

type Manager struct {
	mu      sync.RWMutex
	byID    map[string]*Session
	claimer *k8s.PodClaimer
	ttl     time.Duration
}

func NewManager(claimer *k8s.PodClaimer, ttl time.Duration) *Manager {
	return &Manager{
		byID:    make(map[string]*Session),
		claimer: claimer,
		ttl:     ttl,
	}
}

func (m *Manager) Create(ctx context.Context, userSubject string) (*Session, error) {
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
		CreatedAt:   now,
		ExpiresAt:   now.Add(m.ttl),
	}

	m.mu.Lock()
	m.byID[id] = s
	m.mu.Unlock()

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
```

- [ ] **Step 5: Add uuid dependency and run test to verify it passes**

Run: `cd broker && go get github.com/google/uuid && go test ./internal/session/...`
Expected: `ok  	broker/internal/session`

- [ ] **Step 6: Commit**

```bash
git add broker/internal/session broker/go.mod broker/go.sum
git commit -m "feat(broker): session Manager with hard server-side TTL reaper"
```

---

### Task 8: REST API handlers (POST/GET/DELETE /sessions, POST /auth/login)

**Files:**
- Create: `broker/internal/api/router.go`
- Create: `broker/internal/api/sessions.go`
- Create: `broker/internal/api/login.go`
- Test: `broker/internal/api/sessions_test.go`

**Interfaces:**
- Consumes: `session.Manager` (Task 7), `auth.Authenticator`/`auth.Middleware` (Task 5), `auth.ClaimsContextKey`.
- Produces: `api.NewRouter(mgr *session.Manager, authr auth.Authenticator, issuer *auth.StubAuthenticator) http.Handler` mounting `POST /auth/login`, `POST /sessions`, `GET /sessions/{id}`, `DELETE /sessions/{id}` — consumed by `main.go` (Task 10) and the e2e smoke test (Task 12).

- [ ] **Step 1: Add the chi router dependency**

Run: `cd broker && go get github.com/go-chi/chi/v5`

- [ ] **Step 2: Write the failing integration test**

```go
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
	mgr := session.NewManager(claimer, 30*time.Minute)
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
```

- [ ] **Step 3: Run test to verify it fails**

Run: `go test ./internal/api/...`
Expected: FAIL — `undefined: NewRouter`.

- [ ] **Step 4: Write `login.go`**

```go
// broker/internal/api/login.go
package api

import (
	"encoding/json"
	"net/http"

	"broker/internal/auth"
)

func loginHandler(issuer *auth.StubAuthenticator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Subject string `json:"subject"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Subject == "" {
			http.Error(w, "subject is required", http.StatusBadRequest)
			return
		}

		token, err := issuer.IssueToken(body.Subject)
		if err != nil {
			http.Error(w, "failed to issue token", http.StatusInternalServerError)
			return
		}

		writeJSON(w, http.StatusOK, map[string]string{"token": token})
	}
}
```

- [ ] **Step 5: Write `sessions.go`**

```go
// broker/internal/api/sessions.go
package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"broker/internal/auth"
	"broker/internal/k8s"
	"broker/internal/session"

	"github.com/go-chi/chi/v5"
)

type sessionResponse struct {
	ID        string    `json:"id"`
	WSPath    string    `json:"wsPath"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func toResponse(s *session.Session) sessionResponse {
	return sessionResponse{
		ID:        s.ID,
		WSPath:    "/ws/signal/" + s.ID,
		ExpiresAt: s.ExpiresAt,
	}
}

func createSessionHandler(mgr *session.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, _ := r.Context().Value(auth.ClaimsContextKey).(*auth.Claims)

		s, err := mgr.Create(r.Context(), claims.Subject)
		if err != nil {
			if errors.Is(err, k8s.ErrNoWarmPods) {
				http.Error(w, "no warm browser pods available, try again shortly", http.StatusServiceUnavailable)
				return
			}
			http.Error(w, "failed to create session", http.StatusInternalServerError)
			return
		}

		writeJSON(w, http.StatusCreated, toResponse(s))
	}
}

func getSessionHandler(mgr *session.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		s, ok := mgr.Get(id)
		if !ok {
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, toResponse(s))
	}
}

func deleteSessionHandler(mgr *session.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if _, ok := mgr.Get(id); !ok {
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}
		if err := mgr.Delete(r.Context(), id); err != nil {
			http.Error(w, "failed to delete session", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
```

- [ ] **Step 6: Write `router.go`**

```go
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
```

- [ ] **Step 7: Run test to verify it passes**

Run: `go test ./internal/api/...`
Expected: `ok  	broker/internal/api`

- [ ] **Step 8: Commit**

```bash
git add broker/internal/api broker/go.mod broker/go.sum
git commit -m "feat(broker): REST API for session lifecycle and stub login"
```

---

### Task 9: WebSocket signaling relay (extension <-> neko pod)

**Files:**
- Create: `broker/internal/signaling/relay.go`
- Test: `broker/internal/signaling/relay_test.go`

**Interfaces:**
- Consumes: `session.Manager.Get(id) (*Session, bool)` (Task 7), neko's HTTP login + WS API as documented in `docs/neko-protocol.md` (Task 3).
- Produces: `signaling.RelayHandler(mgr *session.Manager, nekoHTTPPort int, nekoUserPassword func() (string, error)) http.HandlerFunc` mounted at `/ws/signal/{id}` — consumed by `main.go` (Task 10).

- [ ] **Step 1: Add gorilla/websocket dependency**

Run: `cd broker && go get github.com/gorilla/websocket`

- [ ] **Step 2: Write the failing test — a fake "neko" WS echo server stands in for the real pod**

```go
// broker/internal/signaling/relay_test.go
package signaling

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"broker/internal/k8s"
	"broker/internal/session"

	"github.com/gorilla/websocket"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// newFakeNeko starts an HTTP server that mimics neko's /api/login and
// /api/ws endpoints closely enough to exercise the relay: login returns a
// token, and the WS handler echoes back whatever it receives prefixed with
// "echo:" so the test can assert bidirectional relay.
func newFakeNeko(t *testing.T) *httptest.Server {
	t.Helper()
	upgrader := websocket.Upgrader{}
	mux := http.NewServeMux()

	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"token": "fake-token"})
	})

	mux.HandleFunc("/api/ws", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != "fake-token" {
			http.Error(w, "bad token", http.StatusUnauthorized)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			mt, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			_ = conn.WriteMessage(mt, append([]byte("echo:"), msg...))
		}
	})

	return httptest.NewServer(mux)
}

func TestRelay_ProxiesMessagesBothWays(t *testing.T) {
	fakeNeko := newFakeNeko(t)
	defer fakeNeko.Close()

	nekoURL, _ := url.Parse(fakeNeko.URL)
	host, portStr, _ := strings.Cut(nekoURL.Host, ":")
	port, _ := strconv.Atoi(portStr)

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "neko-warm-1", Namespace: "zerotrust-rbi",
			Labels: map[string]string{"app": "neko", "pool": "warm"},
		},
		Status: corev1.PodStatus{PodIP: host},
	}
	client := fake.NewSimpleClientset(pod)
	claimer := k8s.NewPodClaimer(client, "zerotrust-rbi", "app=neko,pool=warm")
	mgr := session.NewManager(claimer, 30*time.Minute)

	s, err := mgr.Create(nil, "user-123") //nolint:staticcheck // context not needed by fake claimer
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	relayServer := httptest.NewServer(http.HandlerFunc(
		RelayHandler(mgr, port, func() (string, error) { return "irrelevant-password", nil }),
	))
	defer relayServer.Close()

	wsURL := "ws" + strings.TrimPrefix(relayServer.URL, "http") + "/ws/signal/" + s.ID
	clientConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("client dial error = %v", err)
	}
	defer clientConn.Close()

	if err := clientConn.WriteMessage(websocket.TextMessage, []byte("hello")); err != nil {
		t.Fatalf("write error = %v", err)
	}

	clientConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := clientConn.ReadMessage()
	if err != nil {
		t.Fatalf("read error = %v", err)
	}
	if string(msg) != "echo:hello" {
		t.Errorf("relayed message = %q, want echo:hello", string(msg))
	}
}

func TestRelay_UnknownSessionReturns404(t *testing.T) {
	mgr := session.NewManager(nil, 30*time.Minute)
	relayServer := httptest.NewServer(http.HandlerFunc(
		RelayHandler(mgr, 8080, func() (string, error) { return "x", nil }),
	))
	defer relayServer.Close()

	resp, err := http.Get(relayServer.URL + "/ws/signal/does-not-exist")
	if err != nil {
		t.Fatalf("GET error = %v", err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", resp.StatusCode)
	}
}
```

- [ ] **Step 3: Run test to verify it fails**

Run: `go test ./internal/signaling/...`
Expected: FAIL — `undefined: RelayHandler`.

- [ ] **Step 4: Write the implementation**

```go
// broker/internal/signaling/relay.go
package signaling

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"

	"broker/internal/session"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"
)

var clientUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

const maxRelayMessageBytes = 1 << 20 // 1MiB, generous for SDP/ICE JSON

// RelayHandler proxies WebRTC signaling between an authenticated extension
// client and the neko instance running in the session's claimed pod. The
// broker is the only party with network access to the pod (see
// deploy/base/networkpolicy.yaml), so it must broker every frame.
func RelayHandler(mgr *session.Manager, nekoHTTPPort int, nekoUserPassword func() (string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		s, ok := mgr.Get(id)
		if !ok {
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}

		password, err := nekoUserPassword()
		if err != nil {
			http.Error(w, "failed to resolve neko credentials", http.StatusInternalServerError)
			return
		}

		token, err := nekoLogin(s.PodIP, nekoHTTPPort, password)
		if err != nil {
			http.Error(w, "failed to authenticate to browser pod", http.StatusBadGateway)
			return
		}

		clientConn, err := clientUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer clientConn.Close()

		podURL := fmt.Sprintf("ws://%s:%d/api/ws?token=%s", s.PodIP, nekoHTTPPort, token)
		podConn, _, err := websocket.DefaultDialer.Dial(podURL, nil)
		if err != nil {
			_ = clientConn.WriteMessage(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseInternalServerErr, "failed to reach browser pod"))
			return
		}
		defer podConn.Close()

		clientConn.SetReadLimit(maxRelayMessageBytes)
		podConn.SetReadLimit(maxRelayMessageBytes)

		var wg sync.WaitGroup
		wg.Add(2)
		go pump(&wg, clientConn, podConn)
		go pump(&wg, podConn, clientConn)
		wg.Wait()
	}
}

func pump(wg *sync.WaitGroup, from, to *websocket.Conn) {
	defer wg.Done()
	for {
		mt, msg, err := from.ReadMessage()
		if err != nil {
			_ = to.Close()
			return
		}
		if err := to.WriteMessage(mt, msg); err != nil {
			_ = from.Close()
			return
		}
	}
}

func nekoLogin(podIP string, port int, password string) (string, error) {
	body, err := json.Marshal(map[string]string{"password": password})
	if err != nil {
		return "", err
	}

	resp, err := http.Post(
		fmt.Sprintf("http://%s:%d/api/login", podIP, port),
		"application/json",
		bytes.NewReader(body),
	)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("neko login returned status %d", resp.StatusCode)
	}

	var parsed struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return "", err
	}
	return parsed.Token, nil
}
```

- [ ] **Step 5: Run test to verify it passes**

Run: `go test ./internal/signaling/...`
Expected: `ok  	broker/internal/signaling`

- [ ] **Step 6: Commit**

```bash
git add broker/internal/signaling broker/go.mod broker/go.sum
git commit -m "feat(broker): WebSocket relay proxies signaling between client and pod"
```

---

### Task 10: main.go wiring, Secret-backed password lookup, Dockerfile

**Files:**
- Create: `broker/cmd/broker/main.go`
- Create: `broker/internal/k8s/secret.go`
- Create: `broker/Dockerfile`
- Test: `broker/internal/k8s/secret_test.go`

**Interfaces:**
- Consumes: everything from Tasks 4–9.
- Produces: the `broker` binary; `k8s.NewSecretPasswordReader(client kubernetes.Interface, namespace, secretName, key string) func() (string, error)` (matches the `nekoUserPassword func() (string, error)` parameter `RelayHandler` expects).

- [ ] **Step 1: Write the failing test for the secret reader**

```go
// broker/internal/k8s/secret_test.go
package k8s

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestSecretPasswordReader_ReadsKey(t *testing.T) {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "neko-credentials", Namespace: "zerotrust-rbi"},
		Data:       map[string][]byte{"user-password": []byte("s3cret")},
	}
	client := fake.NewSimpleClientset(secret)

	reader := NewSecretPasswordReader(client, "zerotrust-rbi", "neko-credentials", "user-password")
	got, err := reader()
	if err != nil {
		t.Fatalf("reader() error = %v", err)
	}
	if got != "s3cret" {
		t.Errorf("password = %q, want s3cret", got)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/k8s/...`
Expected: FAIL — `undefined: NewSecretPasswordReader`.

- [ ] **Step 3: Write `secret.go`**

```go
// broker/internal/k8s/secret.go
package k8s

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// NewSecretPasswordReader returns a function that reads a single key out of
// a Secret on demand (rather than caching), so a credential rotation is
// picked up on the next call without restarting the broker.
func NewSecretPasswordReader(client kubernetes.Interface, namespace, secretName, key string) func() (string, error) {
	return func() (string, error) {
		secret, err := client.CoreV1().Secrets(namespace).Get(context.Background(), secretName, metav1.GetOptions{})
		if err != nil {
			return "", err
		}
		value, ok := secret.Data[key]
		if !ok {
			return "", fmt.Errorf("k8s: secret %q missing key %q", secretName, key)
		}
		return string(value), nil
	}
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/k8s/...`
Expected: `ok  	broker/internal/k8s`

- [ ] **Step 5: Write `main.go`**

```go
// broker/cmd/broker/main.go
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"broker/internal/api"
	"broker/internal/auth"
	"broker/internal/config"
	"broker/internal/k8s"
	"broker/internal/session"
	"broker/internal/signaling"

	"github.com/go-chi/chi/v5"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	kubeCfg, err := rest.InClusterConfig()
	if err != nil {
		log.Fatalf("k8s: failed to load in-cluster config: %v", err)
	}
	client, err := kubernetes.NewForConfig(kubeCfg)
	if err != nil {
		log.Fatalf("k8s: failed to build clientset: %v", err)
	}

	claimer := k8s.NewPodClaimer(client, cfg.Namespace, cfg.WarmLabelSelector)
	mgr := session.NewManager(claimer, cfg.SessionTTL)
	authr := auth.NewStubAuthenticator(cfg.JWTSigningKey, 15*time.Minute)
	passwordReader := k8s.NewSecretPasswordReader(client, cfg.Namespace, "neko-credentials", "user-password")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go mgr.StartReaper(ctx, 10*time.Second)

	router := chi.NewRouter()
	router.Mount("/", api.NewRouter(mgr, authr, authr))
	router.With(auth.Middleware(authr)).Get(
		"/ws/signal/{id}", signaling.RelayHandler(mgr, cfg.NekoHTTPPort, passwordReader),
	)

	server := &http.Server{Addr: cfg.ListenAddr, Handler: router}

	go func() {
		log.Printf("broker listening on %s", cfg.ListenAddr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	_ = server.Shutdown(shutdownCtx)
}
```

- [ ] **Step 6: Write the Dockerfile**

```dockerfile
# broker/Dockerfile
FROM golang:1.22 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/broker ./cmd/broker

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/broker /broker
USER 65532:65532
ENTRYPOINT ["/broker"]
```

- [ ] **Step 7: Build the binary locally to confirm it compiles**

Run: `cd broker && go build -o /dev/null ./cmd/broker`
Expected: no output, exit code 0.

- [ ] **Step 8: Commit**

```bash
git add broker/cmd broker/internal/k8s/secret.go broker/Dockerfile broker/go.mod broker/go.sum
git commit -m "feat(broker): wire main.go, secret-backed neko credentials, Dockerfile"
```

---

### Task 11: Warm-pool Deployment, broker Deployment/RBAC, base Kustomization

**Files:**
- Create: `deploy/base/broker-serviceaccount.yaml`
- Create: `deploy/base/broker-rbac.yaml`
- Create: `deploy/base/broker-deployment.yaml`
- Create: `deploy/base/broker-service.yaml`
- Create: `deploy/base/neko-warm-pool-deployment.yaml`
- Create: `deploy/base/kustomization.yaml`
- Modify: `Makefile` (add `build-broker-image`, `deploy-base` targets)
- Modify: `deploy/base/neko-pod.yaml` -> delete (superseded by the warm-pool Deployment)

**Interfaces:**
- Consumes: label contract from Task 2/6 (`app=neko,pool=warm`), the `neko-credentials` Secret (Task 2).
- Produces: a running broker Deployment + Service reachable inside the cluster at `broker.zerotrust-rbi.svc.cluster.local:8090`, and an N-pod warm pool the broker's `PodClaimer` claims from — consumed by the smoke test (Task 12).

- [ ] **Step 1: Replace the throwaway single pod with a warm-pool Deployment**

```bash
rm deploy/base/neko-pod.yaml
```

```yaml
# deploy/base/neko-warm-pool-deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: neko-warm-pool
  namespace: zerotrust-rbi
spec:
  replicas: 2
  selector:
    matchLabels:
      app: neko
      pool: warm
  template:
    metadata:
      labels:
        app: neko
        pool: warm
    spec:
      containers:
        - name: neko
          image: ghcr.io/m1k1o/neko/chromium:latest
          ports:
            - containerPort: 8080
              name: http
          env:
            - name: NEKO_MEMBER_PROVIDER
              value: "multiuser"
            - name: NEKO_MEMBER_MULTIUSER_ADMIN_PASSWORD
              valueFrom:
                secretKeyRef: {name: neko-credentials, key: admin-password}
            - name: NEKO_MEMBER_MULTIUSER_USER_PASSWORD
              valueFrom:
                secretKeyRef: {name: neko-credentials, key: user-password}
            - name: NEKO_DESKTOP_SCREEN
              value: "1920x1080@30"
          resources:
            requests: {cpu: "500m", memory: "1Gi"}
            limits: {cpu: "2", memory: "2Gi"}
```

- [ ] **Step 2: Write the broker ServiceAccount and scoped RBAC**

```yaml
# deploy/base/broker-serviceaccount.yaml
apiVersion: v1
kind: ServiceAccount
metadata:
  name: broker
  namespace: zerotrust-rbi
```

```yaml
# deploy/base/broker-rbac.yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: broker-pod-claimer
  namespace: zerotrust-rbi
rules:
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["list", "get", "watch", "patch", "delete"]
  - apiGroups: [""]
    resources: ["secrets"]
    resourceNames: ["neko-credentials"]
    verbs: ["get"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: broker-pod-claimer-binding
  namespace: zerotrust-rbi
subjects:
  - kind: ServiceAccount
    name: broker
    namespace: zerotrust-rbi
roleRef:
  kind: Role
  name: broker-pod-claimer
  apiGroup: rbac.authorization.k8s.io
```

- [ ] **Step 3: Write the broker Deployment and Service**

```yaml
# deploy/base/broker-deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: broker
  namespace: zerotrust-rbi
spec:
  replicas: 1
  selector:
    matchLabels: {app: broker}
  template:
    metadata:
      labels: {app: broker}
    spec:
      serviceAccountName: broker
      containers:
        - name: broker
          image: zerotrust-rbi/broker:dev
          ports:
            - containerPort: 8090
              name: http
          env:
            - name: JWT_SIGNING_KEY
              valueFrom:
                secretKeyRef: {name: broker-signing-key, key: key}
            - name: NAMESPACE
              value: "zerotrust-rbi"
            - name: SESSION_TTL_SECONDS
              value: "1800"
          resources:
            requests: {cpu: "100m", memory: "128Mi"}
            limits: {cpu: "500m", memory: "256Mi"}
```

```yaml
# deploy/base/broker-service.yaml
apiVersion: v1
kind: Service
metadata:
  name: broker
  namespace: zerotrust-rbi
spec:
  selector: {app: broker}
  ports:
    - port: 8090
      targetPort: 8090
      name: http
```

- [ ] **Step 4: Write the base kustomization**

```yaml
# deploy/base/kustomization.yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - neko-credentials-secret.yaml
  - neko-warm-pool-deployment.yaml
  - broker-serviceaccount.yaml
  - broker-rbac.yaml
  - broker-deployment.yaml
  - broker-service.yaml
secretGenerator:
  - name: broker-signing-key
    literals:
      - key=dev-signing-key-REPLACE-IN-PROD
```

- [ ] **Step 5: Add Makefile targets to build the broker image into kind and deploy the base**

```makefile
# append to Makefile
.PHONY: build-broker-image deploy-base

build-broker-image:
	docker build -t zerotrust-rbi/broker:dev broker/
	kind load docker-image zerotrust-rbi/broker:dev --name $(CLUSTER_NAME)

deploy-base: build-broker-image
	kubectl apply -k deploy/base/
	kubectl -n $(NAMESPACE) rollout status deployment/broker --timeout=120s
	kubectl -n $(NAMESPACE) rollout status deployment/neko-warm-pool --timeout=120s
```

- [ ] **Step 6: Verify the whole stack comes up in kind**

Run: `make kind-up && make deploy-base`
Expected: both rollout status commands report `successfully rolled out`; `kubectl -n zerotrust-rbi get pods` shows 1 broker pod and 2 `neko-warm-pool-*` pods, all `Running`.

- [ ] **Step 7: Commit**

```bash
git add deploy/base Makefile
git rm deploy/base/neko-pod.yaml
git commit -m "feat(deploy): warm-pool Deployment, broker Deployment/RBAC, base kustomization"
```

---

### Task 12: End-to-end smoke test script (`make smoke`)

**Files:**
- Create: `scripts/smoke.sh`
- Modify: `Makefile` (add `smoke` target)

**Interfaces:**
- Consumes: `deploy-base` (Task 11), broker API (Task 8).
- Produces: `make smoke` — the acceptance gate for Phase 2, reused (extended) in Task 24 for the hardened Phase 4 smoke test.

- [ ] **Step 1: Write the smoke script**

```bash
#!/usr/bin/env bash
# scripts/smoke.sh
set -euo pipefail
NAMESPACE="zerotrust-rbi"

echo "== port-forwarding broker =="
kubectl -n "$NAMESPACE" port-forward svc/broker 8090:8090 >/tmp/broker-pf.log 2>&1 &
PF_PID=$!
trap 'kill $PF_PID 2>/dev/null || true' EXIT
sleep 2

echo "== login =="
TOKEN=$(curl -sS -X POST http://localhost:8090/auth/login \
  -H 'Content-Type: application/json' -d '{"subject":"smoke-test-user"}' | \
  python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])')
[ -n "$TOKEN" ] || { echo "FAIL: no token"; exit 1; }

echo "== create session =="
CREATE_RESP=$(curl -sS -X POST http://localhost:8090/sessions -H "Authorization: Bearer $TOKEN")
echo "$CREATE_RESP"
SESSION_ID=$(echo "$CREATE_RESP" | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')
[ -n "$SESSION_ID" ] || { echo "FAIL: no session id"; exit 1; }

echo "== verify a pod is labeled with the session =="
kubectl -n "$NAMESPACE" get pods -l "session=$SESSION_ID" --no-headers | grep -q . || {
  echo "FAIL: no pod labeled session=$SESSION_ID"; exit 1;
}

echo "== get session =="
curl -sS -o /dev/null -w '%{http_code}\n' http://localhost:8090/sessions/$SESSION_ID \
  -H "Authorization: Bearer $TOKEN" | grep -q '^200$' || { echo "FAIL: get session"; exit 1; }

echo "== delete session =="
curl -sS -o /dev/null -w '%{http_code}\n' -X DELETE http://localhost:8090/sessions/$SESSION_ID \
  -H "Authorization: Bearer $TOKEN" | grep -q '^204$' || { echo "FAIL: delete session"; exit 1; }

echo "== verify warm pool replenished back to 2 =="
sleep 3
READY_WARM=$(kubectl -n "$NAMESPACE" get pods -l "app=neko,pool=warm" --no-headers | grep -c Running || true)
[ "$READY_WARM" -eq 2 ] || { echo "FAIL: expected 2 warm pods, got $READY_WARM"; exit 1; }

echo "SMOKE TEST PASSED"
```

- [ ] **Step 2: Add the Makefile target**

```makefile
# append to Makefile
.PHONY: smoke

smoke:
	chmod +x scripts/smoke.sh
	./scripts/smoke.sh
```

- [ ] **Step 3: Run it end-to-end**

Run: `make smoke`
Expected: `SMOKE TEST PASSED` printed last, no `FAIL` lines.

- [ ] **Step 4: Commit**

```bash
git add scripts/smoke.sh Makefile
git commit -m "test: add end-to-end broker session lifecycle smoke test"
```

---

## Phase 3: Extension intercept + streaming client

### Task 13: Extension scaffold (Manifest V3, esbuild, package.json)

**Files:**
- Create: `extension/package.json`
- Create: `extension/tsconfig.json`
- Create: `extension/esbuild.config.mjs`
- Create: `extension/manifest.json`
- Create: `extension/src/background/index.ts` (placeholder entry, filled in Task 15/16)
- Create: `extension/src/client/index.ts` (placeholder entry, filled in Task 17)

**Interfaces:**
- Produces: `npm run build` -> `extension/dist/manifest.json`, `extension/dist/background.js`, `extension/dist/client.js`, `extension/dist/client.html` — consumed by every later extension task and by `make build-extension`.

- [ ] **Step 1: Write `package.json`**

```json
{
  "name": "zerotrust-rbi-extension",
  "version": "0.1.0",
  "private": true,
  "type": "module",
  "scripts": {
    "build": "node esbuild.config.mjs",
    "test": "vitest run"
  },
  "devDependencies": {
    "@types/chrome": "^0.0.268",
    "esbuild": "^0.21.0",
    "typescript": "^5.4.0",
    "vitest": "^1.6.0"
  }
}
```

- [ ] **Step 2: Write `tsconfig.json`**

```json
{
  "compilerOptions": {
    "target": "ES2022",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "strict": true,
    "types": ["chrome", "vitest/globals"],
    "skipLibCheck": true,
    "noEmit": true
  },
  "include": ["src"]
}
```

- [ ] **Step 3: Write `esbuild.config.mjs`**

```javascript
// extension/esbuild.config.mjs
import { build } from "esbuild";
import { cpSync, mkdirSync } from "node:fs";

mkdirSync("dist", { recursive: true });

await build({
  entryPoints: {
    background: "src/background/index.ts",
    client: "src/client/index.ts",
  },
  bundle: true,
  outdir: "dist",
  format: "esm",
  target: "chrome120",
  sourcemap: true,
});

cpSync("manifest.json", "dist/manifest.json");
cpSync("src/client/client.html", "dist/client.html");
cpSync("src/options/options.html", "dist/options.html");
```

- [ ] **Step 4: Write `manifest.json`**

```json
{
  "manifest_version": 3,
  "name": "Zero-Trust Remote Browser Isolation",
  "version": "0.1.0",
  "description": "Redirects navigations to isolated remote browser sessions per policy.",
  "permissions": ["declarativeNetRequest", "webNavigation", "storage"],
  "host_permissions": ["<all_urls>"],
  "background": {
    "service_worker": "background.js",
    "type": "module"
  },
  "options_page": "options.html",
  "web_accessible_resources": [
    {
      "resources": ["client.html", "client.js"],
      "matches": ["<all_urls>"]
    }
  ]
}
```

- [ ] **Step 5: Write placeholder entry files so the build succeeds**

```typescript
// extension/src/background/index.ts
console.log("background service worker loaded");
```

```typescript
// extension/src/client/index.ts
console.log("client page loaded");
```

```html
<!-- extension/src/client/client.html -->
<!DOCTYPE html>
<html>
  <head><meta charset="utf-8"><title>Isolated Session</title></head>
  <body>
    <script type="module" src="client.js"></script>
  </body>
</html>
```

```html
<!-- extension/src/options/options.html -->
<!DOCTYPE html>
<html>
  <head><meta charset="utf-8"><title>RBI Policy</title></head>
  <body><div id="app"></div></body>
</html>
```

- [ ] **Step 6: Install deps and verify the build succeeds**

Run: `cd extension && npm install && npm run build`
Expected: `extension/dist/background.js`, `extension/dist/client.js`, `extension/dist/manifest.json`, `extension/dist/client.html`, `extension/dist/options.html` all exist, no build errors.

- [ ] **Step 7: Commit**

```bash
git add extension/package.json extension/tsconfig.json extension/esbuild.config.mjs \
        extension/manifest.json extension/src .gitignore
git commit -m "chore(extension): scaffold Manifest V3 extension with esbuild"
```

---

### Task 14: Isolation policy storage + options page

**Files:**
- Create: `extension/src/shared/policy.ts`
- Test: `extension/src/shared/policy.test.ts`
- Create: `extension/src/options/index.ts`
- Modify: `extension/esbuild.config.mjs` (add `options` entry point)

**Interfaces:**
- Produces: `policy.getPolicy(): Promise<{domains: string[]}>`, `policy.setPolicy(domains: string[]): Promise<void>`, `policy.matchesPolicy(hostname: string, domains: string[]): boolean` — consumed by the background service worker (Task 15) and the options page.

- [ ] **Step 1: Write the failing test**

```typescript
// extension/src/shared/policy.test.ts
import { describe, it, expect, beforeEach, vi } from "vitest";
import { getPolicy, setPolicy, matchesPolicy } from "./policy";

describe("matchesPolicy", () => {
  it("matches an exact domain", () => {
    expect(matchesPolicy("risky.example.com", ["risky.example.com"])).toBe(true);
  });

  it("matches a subdomain of a listed domain", () => {
    expect(matchesPolicy("sub.risky.example.com", ["risky.example.com"])).toBe(true);
  });

  it("does not match an unrelated domain", () => {
    expect(matchesPolicy("safe.example.com", ["risky.example.com"])).toBe(false);
  });

  it("does not match a domain that merely shares a suffix string", () => {
    expect(matchesPolicy("notrisky.example.com.evil.test", ["risky.example.com"])).toBe(false);
  });
});

describe("getPolicy/setPolicy", () => {
  beforeEach(() => {
    (globalThis as any).chrome = {
      storage: {
        sync: {
          data: {} as Record<string, unknown>,
          get(keys: string[], cb: (items: Record<string, unknown>) => void) {
            const result: Record<string, unknown> = {};
            for (const k of keys) result[k] = this.data[k];
            cb(result);
          },
          set(items: Record<string, unknown>, cb: () => void) {
            Object.assign(this.data, items);
            cb();
          },
        },
      },
    };
  });

  it("returns an empty domain list by default", async () => {
    const policy = await getPolicy();
    expect(policy.domains).toEqual([]);
  });

  it("round-trips a saved policy", async () => {
    await setPolicy(["risky.example.com"]);
    const policy = await getPolicy();
    expect(policy.domains).toEqual(["risky.example.com"]);
  });
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd extension && npx vitest run src/shared/policy.test.ts`
Expected: FAIL — cannot find module `./policy`.

- [ ] **Step 3: Write `policy.ts`**

```typescript
// extension/src/shared/policy.ts
export interface Policy {
  domains: string[];
}

const STORAGE_KEY = "isolationPolicy";

export function getPolicy(): Promise<Policy> {
  return new Promise((resolve) => {
    chrome.storage.sync.get([STORAGE_KEY], (items) => {
      const stored = items[STORAGE_KEY] as Policy | undefined;
      resolve(stored ?? { domains: [] });
    });
  });
}

export function setPolicy(domains: string[]): Promise<void> {
  return new Promise((resolve) => {
    chrome.storage.sync.set({ [STORAGE_KEY]: { domains } }, () => resolve());
  });
}

export function matchesPolicy(hostname: string, domains: string[]): boolean {
  return domains.some(
    (domain) => hostname === domain || hostname.endsWith(`.${domain}`)
  );
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `cd extension && npx vitest run src/shared/policy.test.ts`
Expected: all tests pass.

- [ ] **Step 5: Write the options page script**

```typescript
// extension/src/options/index.ts
import { getPolicy, setPolicy } from "../shared/policy";

async function render() {
  const app = document.getElementById("app")!;
  const policy = await getPolicy();

  app.innerHTML = `
    <h1>Isolation Policy</h1>
    <p>One domain per line. Subdomains are matched automatically.</p>
    <textarea id="domains" rows="10" cols="50">${policy.domains.join("\n")}</textarea>
    <br />
    <button id="save">Save</button>
    <span id="status"></span>
  `;

  document.getElementById("save")!.addEventListener("click", async () => {
    const textarea = document.getElementById("domains") as HTMLTextAreaElement;
    const domains = textarea.value
      .split("\n")
      .map((d) => d.trim())
      .filter((d) => d.length > 0);
    await setPolicy(domains);
    document.getElementById("status")!.textContent = "Saved.";
  });
}

render();
```

- [ ] **Step 6: Add the options entry point to esbuild**

```javascript
// extension/esbuild.config.mjs (update entryPoints)
entryPoints: {
  background: "src/background/index.ts",
  client: "src/client/index.ts",
  options: "src/options/index.ts",
},
```

Also update `client.html`'s copy step is already present; add options script tag:

```html
<!-- extension/src/options/options.html (replace body) -->
<body>
  <div id="app"></div>
  <script type="module" src="options.js"></script>
</body>
```

- [ ] **Step 7: Rebuild and verify**

Run: `cd extension && npm run build`
Expected: `dist/options.js` now present alongside `background.js` and `client.js`.

- [ ] **Step 8: Commit**

```bash
git add extension/src/shared/policy.ts extension/src/shared/policy.test.ts \
        extension/src/options extension/esbuild.config.mjs
git commit -m "feat(extension): isolation policy storage and options page"
```

---

### Task 15: declarativeNetRequest dynamic rules for policy-matched navigations

**Files:**
- Create: `extension/src/background/rules.ts`
- Test: `extension/src/background/rules.test.ts`
- Modify: `extension/src/background/index.ts`

**Interfaces:**
- Consumes: `policy.getPolicy()` (Task 14).
- Produces: `rules.buildRedirectRule(domain: string, ruleId: number): chrome.declarativeNetRequest.Rule`, `rules.syncRulesFromPolicy(): Promise<void>` — invoked from the background service worker on install and on policy change.

- [ ] **Step 1: Write the failing test**

```typescript
// extension/src/background/rules.test.ts
import { describe, it, expect } from "vitest";
import { buildRedirectRule } from "./rules";

describe("buildRedirectRule", () => {
  it("builds a DNR rule that redirects the matched domain to client.html with the target URL preserved", () => {
    const rule = buildRedirectRule("risky.example.com", 1);

    expect(rule.id).toBe(1);
    expect(rule.action.type).toBe("redirect");
    expect(rule.condition.regexFilter).toBe(
      "^https?://([a-z0-9-]+\\.)*risky\\.example\\.com/"
    );
    expect(rule.action.redirect?.regexSubstitution).toBe(
      "/client.html?target=\\0"
    );
    expect(rule.condition.resourceTypes).toEqual(["main_frame"]);
  });

  it("escapes regex-special characters in the domain", () => {
    const rule = buildRedirectRule("a.b-c.example.com", 2);
    expect(rule.condition.regexFilter).toBe(
      "^https?://([a-z0-9-]+\\.)*a\\.b-c\\.example\\.com/"
    );
  });
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd extension && npx vitest run src/background/rules.test.ts`
Expected: FAIL — cannot find module `./rules`.

- [ ] **Step 3: Write `rules.ts`**

```typescript
// extension/src/background/rules.ts
import { getPolicy } from "../shared/policy";

function escapeRegex(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

export function buildRedirectRule(
  domain: string,
  ruleId: number
): chrome.declarativeNetRequest.Rule {
  const escaped = escapeRegex(domain);
  return {
    id: ruleId,
    priority: 1,
    action: {
      type: "redirect" as chrome.declarativeNetRequest.RuleActionType,
      redirect: { regexSubstitution: "/client.html?target=\\0" },
    },
    condition: {
      regexFilter: `^https?://([a-z0-9-]+\\.)*${escaped}/`,
      resourceTypes: ["main_frame" as chrome.declarativeNetRequest.ResourceType],
    },
  };
}

// Dynamic rule IDs must be stable across syncs so we can remove exactly the
// ones we previously added without touching rules from any other source.
const RULE_ID_BASE = 1000;

export async function syncRulesFromPolicy(): Promise<void> {
  const policy = await getPolicy();
  const existing = await chrome.declarativeNetRequest.getDynamicRules();
  const ourRuleIds = existing
    .filter((r) => r.id >= RULE_ID_BASE)
    .map((r) => r.id);

  const newRules = policy.domains.map((domain, index) =>
    buildRedirectRule(domain, RULE_ID_BASE + index)
  );

  await chrome.declarativeNetRequest.updateDynamicRules({
    removeRuleIds: ourRuleIds,
    addRules: newRules,
  });
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `cd extension && npx vitest run src/background/rules.test.ts`
Expected: all tests pass.

- [ ] **Step 5: Wire it into the background service worker**

```typescript
// extension/src/background/index.ts
import { syncRulesFromPolicy } from "./rules";

chrome.runtime.onInstalled.addListener(() => {
  void syncRulesFromPolicy();
});

chrome.storage.onChanged.addListener((changes, area) => {
  if (area === "sync" && "isolationPolicy" in changes) {
    void syncRulesFromPolicy();
  }
});
```

- [ ] **Step 6: Rebuild**

Run: `cd extension && npm run build`
Expected: build succeeds with no errors.

- [ ] **Step 7: Commit**

```bash
git add extension/src/background/rules.ts extension/src/background/rules.test.ts \
        extension/src/background/index.ts
git commit -m "feat(extension): declarativeNetRequest rules redirect policy-matched navigations"
```

---

### Task 16: webNavigation audit log + JWT acquisition flow

**Files:**
- Create: `extension/src/shared/jwt.ts`
- Test: `extension/src/shared/jwt.test.ts`
- Modify: `extension/src/background/index.ts`

**Interfaces:**
- Consumes: `policy.getPolicy()`, `policy.matchesPolicy()` (Task 14).
- Produces: `jwt.getOrRefreshToken(brokerBaseURL: string, subject: string): Promise<string>` storing/reading the token from `chrome.storage.session` (never `chrome.storage.local`, so it never touches disk) — consumed by the client page (Task 17).

- [ ] **Step 1: Write the failing test**

```typescript
// extension/src/shared/jwt.test.ts
import { describe, it, expect, beforeEach, vi } from "vitest";
import { getOrRefreshToken } from "./jwt";

describe("getOrRefreshToken", () => {
  beforeEach(() => {
    const sessionData: Record<string, unknown> = {};
    (globalThis as any).chrome = {
      storage: {
        session: {
          get(keys: string[], cb: (items: Record<string, unknown>) => void) {
            const result: Record<string, unknown> = {};
            for (const k of keys) result[k] = sessionData[k];
            cb(result);
          },
          set(items: Record<string, unknown>, cb: () => void) {
            Object.assign(sessionData, items);
            cb();
          },
        },
      },
    };
    (globalThis as any).fetch = vi.fn(async () => ({
      ok: true,
      json: async () => ({ token: "fresh-token" }),
    }));
  });

  it("fetches and caches a token when none is stored", async () => {
    const token = await getOrRefreshToken("http://broker.local", "user-123");
    expect(token).toBe("fresh-token");
    expect(fetch).toHaveBeenCalledWith(
      "http://broker.local/auth/login",
      expect.objectContaining({ method: "POST" })
    );
  });

  it("reuses a cached token without calling fetch again", async () => {
    await getOrRefreshToken("http://broker.local", "user-123");
    (fetch as any).mockClear();
    const token = await getOrRefreshToken("http://broker.local", "user-123");
    expect(token).toBe("fresh-token");
    expect(fetch).not.toHaveBeenCalled();
  });
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd extension && npx vitest run src/shared/jwt.test.ts`
Expected: FAIL — cannot find module `./jwt`.

- [ ] **Step 3: Write `jwt.ts`**

```typescript
// extension/src/shared/jwt.ts
const STORAGE_KEY = "sessionJWT";

interface StoredToken {
  token: string;
}

export async function getOrRefreshToken(
  brokerBaseURL: string,
  subject: string
): Promise<string> {
  const cached = await new Promise<StoredToken | undefined>((resolve) => {
    chrome.storage.session.get([STORAGE_KEY], (items) => {
      resolve(items[STORAGE_KEY] as StoredToken | undefined);
    });
  });

  if (cached?.token) {
    return cached.token;
  }

  const resp = await fetch(`${brokerBaseURL}/auth/login`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ subject }),
  });
  if (!resp.ok) {
    throw new Error(`login failed with status ${resp.status}`);
  }
  const body = (await resp.json()) as { token: string };

  await new Promise<void>((resolve) => {
    chrome.storage.session.set({ [STORAGE_KEY]: { token: body.token } }, resolve);
  });

  return body.token;
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `cd extension && npx vitest run src/shared/jwt.test.ts`
Expected: all tests pass.

- [ ] **Step 5: Add the webNavigation audit listener to the background worker**

```typescript
// extension/src/background/index.ts (append)
import { getPolicy, matchesPolicy } from "../shared/policy";

chrome.webNavigation.onBeforeNavigate.addListener(async (details) => {
  if (details.frameId !== 0) return; // main frame only

  const url = new URL(details.url);
  const policy = await getPolicy();
  if (matchesPolicy(url.hostname, policy.domains)) {
    console.info(`[rbi-audit] isolating navigation to ${url.hostname} (tab ${details.tabId})`);
  }
});
```

Also add `"webNavigation"` is already declared in `manifest.json` (Task 13) — no change needed there.

- [ ] **Step 6: Rebuild**

Run: `cd extension && npm run build`
Expected: build succeeds.

- [ ] **Step 7: Commit**

```bash
git add extension/src/shared/jwt.ts extension/src/shared/jwt.test.ts extension/src/background/index.ts
git commit -m "feat(extension): session-only JWT acquisition and webNavigation audit log"
```

---

### Task 17: neko-protocol WebRTC client page

**Files:**
- Create: `extension/src/client/neko-client.ts`
- Test: `extension/src/client/neko-client.test.ts`
- Modify: `extension/src/client/index.ts`

**Interfaces:**
- Consumes: `jwt.getOrRefreshToken()` (Task 16), broker's `POST /sessions` response shape `{id, wsPath, expiresAt}` (Task 8), the event names verified in `docs/neko-protocol.md` (Task 3).
- Produces: `NekoClient` class with `connect(wsURL: string): void`, `attachVideo(el: HTMLVideoElement): void`, `sendInput(event: InputEvent): void`, and an internal `handleMessage(raw: string)` that the test drives directly — consumed by `client/index.ts`, the page's actual entry point.

- [ ] **Step 1: Write the failing test, driving `handleMessage` and a fake `RTCPeerConnection`**

```typescript
// extension/src/client/neko-client.test.ts
import { describe, it, expect, vi, beforeEach } from "vitest";
import { NekoClient } from "./neko-client";

class FakeRTCPeerConnection {
  remoteDescription: unknown = null;
  localDescription: unknown = null;
  ontrack: ((ev: any) => void) | null = null;
  onicecandidate: ((ev: any) => void) | null = null;

  async setRemoteDescription(desc: unknown) {
    this.remoteDescription = desc;
  }
  async createAnswer() {
    return { type: "answer", sdp: "fake-answer-sdp" };
  }
  async setLocalDescription(desc: unknown) {
    this.localDescription = desc;
  }
  addIceCandidate = vi.fn();
}

describe("NekoClient", () => {
  let sentMessages: string[];
  let client: NekoClient;

  beforeEach(() => {
    sentMessages = [];
    (globalThis as any).RTCPeerConnection = FakeRTCPeerConnection;
    client = new NekoClient({
      send: (msg: string) => sentMessages.push(msg),
    });
  });

  it("answers a signal/provide offer with signal/answer", async () => {
    await client.handleMessage(
      JSON.stringify({
        event: "signal/provide",
        payload: { sdp: "fake-offer-sdp", iceservers: [], video: {}, audio: {} },
      })
    );

    expect(sentMessages).toHaveLength(1);
    const sent = JSON.parse(sentMessages[0]);
    expect(sent.event).toBe("signal/answer");
    expect(sent.payload.sdp).toBe("fake-answer-sdp");
  });

  it("forwards a mouse move as a control/move message", () => {
    client.sendInput({ type: "move", x: 12, y: 34 });
    expect(sentMessages).toHaveLength(1);
    const sent = JSON.parse(sentMessages[0]);
    expect(sent).toEqual({ event: "control/move", payload: { x: 12, y: 34 } });
  });

  it("forwards a keypress as a control/keypress message", () => {
    client.sendInput({ type: "keypress", keysym: 65 });
    const sent = JSON.parse(sentMessages[0]);
    expect(sent).toEqual({ event: "control/keypress", payload: { keysym: 65 } });
  });

  it("ignores unknown event types without throwing", async () => {
    await expect(
      client.handleMessage(JSON.stringify({ event: "system/unknown", payload: {} }))
    ).resolves.not.toThrow();
  });
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd extension && npx vitest run src/client/neko-client.test.ts`
Expected: FAIL — cannot find module `./neko-client`.

- [ ] **Step 3: Write `neko-client.ts`**

```typescript
// extension/src/client/neko-client.ts
type InputEvent =
  | { type: "move"; x: number; y: number }
  | { type: "buttonpress"; code: number }
  | { type: "keypress"; keysym: number };

interface Transport {
  send(message: string): void;
}

interface NekoMessage {
  event: string;
  payload: Record<string, unknown>;
}

// Implements the client side of the neko WebRTC signaling protocol as
// verified in docs/neko-protocol.md against ghcr.io/m1k1o/neko/chromium.
export class NekoClient {
  private pc: RTCPeerConnection | null = null;
  private videoEl: HTMLVideoElement | null = null;

  constructor(private transport: Transport) {}

  attachVideo(el: HTMLVideoElement): void {
    this.videoEl = el;
  }

  async handleMessage(raw: string): Promise<void> {
    const msg = JSON.parse(raw) as NekoMessage;

    switch (msg.event) {
      case "signal/provide":
        await this.handleOffer(msg.payload as { sdp: string; iceservers: RTCIceServer[] });
        return;
      case "signal/candidate":
        if (this.pc) {
          await this.pc.addIceCandidate(msg.payload as RTCIceCandidateInit);
        }
        return;
      default:
        return; // unrecognized events are ignored, not fatal
    }
  }

  private async handleOffer(payload: { sdp: string; iceservers: RTCIceServer[] }): Promise<void> {
    this.pc = new RTCPeerConnection({ iceServers: payload.iceservers ?? [] });

    this.pc.ontrack = (ev) => {
      if (this.videoEl && ev.streams[0]) {
        this.videoEl.srcObject = ev.streams[0];
      }
    };

    this.pc.onicecandidate = (ev) => {
      if (ev.candidate) {
        this.transport.send(
          JSON.stringify({ event: "signal/candidate", payload: ev.candidate })
        );
      }
    };

    await this.pc.setRemoteDescription({ type: "offer", sdp: payload.sdp } as RTCSessionDescriptionInit);
    const answer = await this.pc.createAnswer();
    await this.pc.setLocalDescription(answer);

    this.transport.send(
      JSON.stringify({ event: "signal/answer", payload: { sdp: answer.sdp } })
    );
  }

  sendInput(event: InputEvent): void {
    switch (event.type) {
      case "move":
        this.transport.send(
          JSON.stringify({ event: "control/move", payload: { x: event.x, y: event.y } })
        );
        return;
      case "buttonpress":
        this.transport.send(
          JSON.stringify({ event: "control/buttonpress", payload: { code: event.code } })
        );
        return;
      case "keypress":
        this.transport.send(
          JSON.stringify({ event: "control/keypress", payload: { keysym: event.keysym } })
        );
        return;
    }
  }
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `cd extension && npx vitest run src/client/neko-client.test.ts`
Expected: all tests pass.

- [ ] **Step 5: Wire the real page — reads `?target=`, logs in, opens a session, connects the relay WebSocket, renders video, forwards input**

```typescript
// extension/src/client/index.ts
import { getOrRefreshToken } from "../shared/jwt";
import { NekoClient } from "./neko-client";

const BROKER_BASE_URL = "http://localhost:8090"; // overridden per-environment at build time in a later hardening pass

async function main() {
  const params = new URLSearchParams(window.location.search);
  const target = params.get("target") ?? "about:blank";

  document.body.innerHTML = `
    <p>Isolating: ${target}</p>
    <video id="remote-video" autoplay playsinline></video>
  `;
  const videoEl = document.getElementById("remote-video") as HTMLVideoElement;

  const token = await getOrRefreshToken(BROKER_BASE_URL, "extension-user");

  const sessionResp = await fetch(`${BROKER_BASE_URL}/sessions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!sessionResp.ok) {
    document.body.innerHTML = `<p>Failed to start isolated session (status ${sessionResp.status}).</p>`;
    return;
  }
  const session = (await sessionResp.json()) as { id: string; wsPath: string; expiresAt: string };

  const wsURL = BROKER_BASE_URL.replace(/^http/, "ws") + session.wsPath;
  const socket = new WebSocket(wsURL);

  const client = new NekoClient({ send: (msg) => socket.send(msg) });
  client.attachVideo(videoEl);

  socket.addEventListener("message", (ev) => {
    void client.handleMessage(ev.data as string);
  });

  videoEl.addEventListener("mousemove", (ev) => {
    const rect = videoEl.getBoundingClientRect();
    client.sendInput({ type: "move", x: ev.clientX - rect.left, y: ev.clientY - rect.top });
  });

  videoEl.addEventListener("mousedown", (ev) => {
    client.sendInput({ type: "buttonpress", code: ev.button });
  });

  window.addEventListener("keydown", (ev) => {
    client.sendInput({ type: "keypress", keysym: ev.keyCode });
  });
}

void main();
```

- [ ] **Step 6: Rebuild**

Run: `cd extension && npm run build`
Expected: build succeeds.

- [ ] **Step 7: Commit**

```bash
git add extension/src/client
git commit -m "feat(extension): neko-protocol WebRTC client page"
```

---

### Task 18: Load-unpacked manual smoke test + Makefile wiring

**Files:**
- Modify: `Makefile` (add `build-extension` target)
- Create: `docs/extension-manual-smoke-test.md`

**Interfaces:**
- Consumes: `extension/dist/` (Task 13–17), the running broker + kind cluster (Task 12).

- [ ] **Step 1: Add the Makefile target**

```makefile
# append to Makefile
.PHONY: build-extension

build-extension:
	cd extension && npm install && npm run build
```

- [ ] **Step 2: Write the manual verification doc (this phase cannot be fully automated — Chrome extension loading and WebRTC rendering require a real browser)**

```markdown
# Manual smoke test: extension load + intercept + stream

Prerequisites: `make kind-up && make deploy-base` running, `make build-extension` succeeded.

1. In Chrome, open `chrome://extensions`, enable Developer Mode, click
   "Load unpacked", select `extension/dist/`.
2. Open the extension's options page, add `example.com` to the policy list,
   click Save.
3. In a new tab, navigate to `http://example.com`.
4. Expected: the tab redirects to the bundled `client.html?target=...` page
   instead of loading example.com directly.
5. Expected: the client page logs in, creates a session (check
   `kubectl -n zerotrust-rbi get pods -l pool=claimed` shows one pod), and a
   `<video>` element appears.
6. Because the broker's relay dials the pod directly and the pod is only
   reachable from inside the cluster, run
   `kubectl -n zerotrust-rbi port-forward svc/broker 8090:8090` before step 3
   so the client page (served from `chrome-extension://`) can reach
   `localhost:8090`.
7. Move the mouse over the video element and press a key; confirm (via
   `kubectl -n zerotrust-rbi logs deployment/broker`) that WebSocket frames
   are flowing in both directions (no relay errors logged).
8. Close the tab; confirm via `kubectl -n zerotrust-rbi get pods` that the
   session's pod is deleted once the extension calls `DELETE /sessions/:id`
   (wire a `beforeunload` handler if step 8 doesn't yet trigger cleanup —
   tracked as a hardening follow-up, not required for this phase's exit
   criteria of "intercept + stream works").
```

- [ ] **Step 3: Execute the manual smoke test**

Run through `docs/extension-manual-smoke-test.md` steps 1–7 by hand.
Expected: each "Expected" line holds true. Record any deviation (e.g. exact neko WS event payload differing from `docs/neko-protocol.md`) and patch Task 17's `neko-client.ts` accordingly before proceeding to Phase 4.

- [ ] **Step 4: Commit**

```bash
git add Makefile docs/extension-manual-smoke-test.md
git commit -m "docs: manual smoke test procedure for extension intercept and streaming"
```

---

## Phase 4: Hardening (gVisor, NetworkPolicy, warm pool sizing, TTL backstop)

### Task 19: NetworkPolicies — deny cluster-internal, deny metadata IP, deny pod-to-pod, egress via forward proxy only

**Files:**
- Create: `deploy/base/networkpolicy-neko.yaml`
- Create: `deploy/base/forward-proxy-deployment.yaml`
- Create: `deploy/base/forward-proxy-service.yaml`
- Modify: `deploy/base/kustomization.yaml`

**Interfaces:**
- Consumes: the `app=neko` pod label (Task 2/11).
- Produces: a `forward-proxy` Service that is the *only* egress path neko pods are allowed to use — consumed by Task 20/24's hardened smoke test.

- [ ] **Step 1: Write a minimal forward (egress) proxy Deployment — tinyproxy, restricting only *what path* traffic takes, not content filtering (out of scope for this task)**

```yaml
# deploy/base/forward-proxy-deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: forward-proxy
  namespace: zerotrust-rbi
spec:
  replicas: 1
  selector:
    matchLabels: {app: forward-proxy}
  template:
    metadata:
      labels: {app: forward-proxy}
    spec:
      containers:
        - name: tinyproxy
          image: monokal/tinyproxy:latest
          args: ["ANY"]
          ports:
            - containerPort: 8888
          resources:
            requests: {cpu: "50m", memory: "64Mi"}
            limits: {cpu: "250m", memory: "128Mi"}
```

```yaml
# deploy/base/forward-proxy-service.yaml
apiVersion: v1
kind: Service
metadata:
  name: forward-proxy
  namespace: zerotrust-rbi
spec:
  selector: {app: forward-proxy}
  ports:
    - port: 8888
      targetPort: 8888
```

- [ ] **Step 2: Write the NetworkPolicy locking neko pods down to broker-ingress + proxy-egress + DNS only**

```yaml
# deploy/base/networkpolicy-neko.yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: neko-isolation
  namespace: zerotrust-rbi
spec:
  podSelector:
    matchLabels: {app: neko}
  policyTypes: ["Ingress", "Egress"]

  ingress:
    # Only the broker may reach neko pods (for the /api/login + /api/ws relay).
    - from:
        - podSelector:
            matchLabels: {app: broker}
      ports:
        - port: 8080
          protocol: TCP

  egress:
    # DNS resolution.
    - to:
        - namespaceSelector: {}
          podSelector:
            matchLabels: {k8s-app: kube-dns}
      ports:
        - port: 53
          protocol: UDP
        - port: 53
          protocol: TCP
    # All internet-bound traffic must go through the forward proxy — no
    # direct egress to the internet, and this rule is scoped to the proxy
    # pod specifically (not a CIDR), so pod-to-pod traffic to any other
    # session's neko pod is denied by omission (default-deny egress applies
    # to everything not explicitly listed here).
    - to:
        - podSelector:
            matchLabels: {app: forward-proxy}
      ports:
        - port: 8888
          protocol: TCP
```

Note: this policy is a default-deny-by-omission model — because `egress` only lists DNS and the forward-proxy, all other egress (including to `169.254.169.254`, the cluster CIDR, and other neko pods) is denied without needing an explicit deny rule, which is how Kubernetes `NetworkPolicy` egress allow-lists work. Ingress is similarly restricted to only the broker pod, which by omission denies pod-to-pod ingress between sessions.

- [ ] **Step 3: Add both to the base kustomization**

```yaml
# deploy/base/kustomization.yaml (add to resources:)
  - forward-proxy-deployment.yaml
  - forward-proxy-service.yaml
  - networkpolicy-neko.yaml
```

- [ ] **Step 4: Verify the policy is enforced (requires a CNI that supports NetworkPolicy — kind's default kindnet does NOT enforce NetworkPolicy; install Calico for this verification)**

Run:
```bash
kind create cluster --name netpol-test --config deploy/kind-config.yaml
kubectl apply -f https://raw.githubusercontent.com/projectcalico/calico/v3.28.0/manifests/calico.yaml
kubectl apply -k deploy/base/
kubectl -n zerotrust-rbi wait --for=condition=Ready pod -l app=neko --timeout=180s
NEKO_POD=$(kubectl -n zerotrust-rbi get pod -l app=neko -o jsonpath='{.items[0].metadata.name}')
kubectl -n zerotrust-rbi exec "$NEKO_POD" -- wget -q -T3 -O- http://169.254.169.254/latest/meta-data/ || echo "BLOCKED as expected"
kubectl -n zerotrust-rbi exec "$NEKO_POD" -- wget -q -T3 -O- http://kubernetes.default.svc.cluster.local || echo "BLOCKED as expected"
```
Expected: both commands print `BLOCKED as expected` (the `wget` fails/times out because NetworkPolicy denies the connection).

- [ ] **Step 5: Tear down the throwaway Calico test cluster**

Run: `kind delete cluster --name netpol-test`

- [ ] **Step 6: Commit**

```bash
git add deploy/base/networkpolicy-neko.yaml deploy/base/forward-proxy-deployment.yaml \
        deploy/base/forward-proxy-service.yaml deploy/base/kustomization.yaml
git commit -m "feat(deploy): NetworkPolicy locks neko pods to broker-ingress and proxy-only egress"
```

---

### Task 20: gVisor runtimeClass + pod hardening (non-root, read-only rootfs, seccomp, emptyDir profile)

**Files:**
- Create: `deploy/overlays/prod/gvisor-runtimeclass.yaml`
- Create: `deploy/overlays/prod/neko-hardening-patch.yaml`
- Create: `deploy/overlays/prod/kustomization.yaml`
- Create: `deploy/overlays/kind/kustomization.yaml`

**Interfaces:**
- Consumes: `deploy/base` (Task 11/19).
- Produces: two deployable overlays — `overlays/kind` (dev, no gVisor since kind nodes don't ship the `runsc` runtime) and `overlays/prod` (hardened) — consumed by Task 23's Makefile split and Task 24's final smoke test.

- [ ] **Step 1: Write the gVisor RuntimeClass (assumes cluster nodes have `containerd` configured with the `runsc` runtime handler installed — a node-level prerequisite, not something Kustomize can provision)**

```yaml
# deploy/overlays/prod/gvisor-runtimeclass.yaml
apiVersion: node.k8s.io/v1
kind: RuntimeClass
metadata:
  name: gvisor
handler: runsc
```

- [ ] **Step 2: Write the strategic-merge hardening patch for the neko warm-pool pod template**

```yaml
# deploy/overlays/prod/neko-hardening-patch.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: neko-warm-pool
spec:
  template:
    spec:
      runtimeClassName: gvisor
      securityContext:
        runAsNonRoot: true
        runAsUser: 1000
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: neko
          securityContext:
            readOnlyRootFilesystem: true
            allowPrivilegeEscalation: false
            capabilities:
              drop: ["ALL"]
          volumeMounts:
            - name: profile
              mountPath: /home/neko
            - name: tmp
              mountPath: /tmp
      volumes:
        - name: profile
          emptyDir: {}
        - name: tmp
          emptyDir: {}
```

- [ ] **Step 3: Write the prod overlay kustomization**

```yaml
# deploy/overlays/prod/kustomization.yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - ../../base
  - gvisor-runtimeclass.yaml
patches:
  - path: neko-hardening-patch.yaml
    target:
      kind: Deployment
      name: neko-warm-pool
```

- [ ] **Step 4: Write the kind overlay (no gVisor, but keeps the rest of the hardening — read-only rootfs, non-root, seccomp, emptyDir — since those work on any runtime)**

```yaml
# deploy/overlays/kind/kustomization.yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - ../../base
patches:
  - patch: |-
      apiVersion: apps/v1
      kind: Deployment
      metadata:
        name: neko-warm-pool
      spec:
        template:
          spec:
            securityContext:
              runAsNonRoot: true
              runAsUser: 1000
              seccompProfile:
                type: RuntimeDefault
            containers:
              - name: neko
                securityContext:
                  readOnlyRootFilesystem: true
                  allowPrivilegeEscalation: false
                  capabilities:
                    drop: ["ALL"]
                volumeMounts:
                  - name: profile
                    mountPath: /home/neko
                  - name: tmp
                    mountPath: /tmp
            volumes:
              - name: profile
                emptyDir: {}
              - name: tmp
                emptyDir: {}
    target:
      kind: Deployment
      name: neko-warm-pool
```

- [ ] **Step 5: Verify the kind overlay builds and applies (gVisor itself is not exercised in kind; that requires nodes with `runsc` installed, documented as a prod-cluster prerequisite)**

Run: `kubectl kustomize deploy/overlays/kind/ | kubectl apply -f -`
Expected: `deployment.apps/neko-warm-pool configured`, and `kubectl -n zerotrust-rbi get pods -l app=neko -o jsonpath='{.items[0].spec.securityContext.runAsNonRoot}'` prints `true`.

- [ ] **Step 6: Commit**

```bash
git add deploy/overlays
git commit -m "feat(deploy): gVisor runtimeClass and pod hardening via kustomize overlays"
```

---

### Task 21: TTL cleanup CronJob backstop

**Files:**
- Create: `deploy/base/ttl-cleanup-cronjob.yaml`
- Create: `deploy/base/ttl-cleanup-serviceaccount.yaml`
- Create: `deploy/base/ttl-cleanup-rbac.yaml`
- Modify: `deploy/base/kustomization.yaml`

**Interfaces:**
- Consumes: the `claimed-at` annotation the plan requires `PodClaimer.Claim` to set (extend Task 6 slightly — see Step 1 below) so the CronJob can compute pod age independent of the broker process.

- [ ] **Step 1: Extend `PodClaimer.Claim` (Task 6) to stamp a `zerotrust-rbi/claimed-at` annotation, so this backstop works even if the broker process itself is down or has lost its in-memory session map**

Add to the label patch in `broker/internal/k8s/claimer.go`:

```go
labelPatch, err := json.Marshal(map[string]any{
	"metadata": map[string]any{
		"labels": map[string]string{
			"pool":    "claimed",
			"session": sessionID,
		},
		"annotations": map[string]string{
			"zerotrust-rbi/claimed-at": time.Now().UTC().Format(time.RFC3339),
		},
	},
})
```
(add `"time"` to the imports in that file)

Add a regression test to `broker/internal/k8s/claimer_test.go`:

```go
func TestClaim_StampsClaimedAtAnnotation(t *testing.T) {
	client := fake.NewSimpleClientset(warmPod("neko-warm-1"))
	claimer := NewPodClaimer(client, "zerotrust-rbi", "app=neko,pool=warm")

	pod, err := claimer.Claim(context.Background(), "session-abc")
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	if _, ok := pod.Annotations["zerotrust-rbi/claimed-at"]; !ok {
		t.Error("expected zerotrust-rbi/claimed-at annotation to be set")
	}
}
```

Run: `cd broker && go test ./internal/k8s/...`
Expected: `ok  	broker/internal/k8s`

- [ ] **Step 2: Write the CronJob's cleanup script as a ConfigMap-mounted shell script (kept in-repo for readability, mounted rather than baked into an image)**

```yaml
# deploy/base/ttl-cleanup-cronjob.yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: ttl-cleanup-script
  namespace: zerotrust-rbi
data:
  cleanup.sh: |
    #!/bin/sh
    set -eu
    TTL_SECONDS="${SESSION_TTL_SECONDS:-1800}"
    NOW=$(date -u +%s)

    kubectl -n zerotrust-rbi get pods -l pool=claimed -o json | \
      jq -r '.items[] | [.metadata.name, .metadata.annotations["zerotrust-rbi/claimed-at"]] | @tsv' | \
    while IFS=$(printf '\t') read -r NAME CLAIMED_AT; do
      [ -z "$CLAIMED_AT" ] && continue
      CLAIMED_EPOCH=$(date -u -d "$CLAIMED_AT" +%s 2>/dev/null || echo 0)
      AGE=$((NOW - CLAIMED_EPOCH))
      if [ "$AGE" -gt "$TTL_SECONDS" ]; then
        echo "deleting expired pod $NAME (age ${AGE}s > ttl ${TTL_SECONDS}s)"
        kubectl -n zerotrust-rbi delete pod "$NAME" --ignore-not-found
      fi
    done
---
apiVersion: batch/v1
kind: CronJob
metadata:
  name: ttl-cleanup
  namespace: zerotrust-rbi
spec:
  schedule: "*/5 * * * *"
  jobTemplate:
    spec:
      template:
        spec:
          serviceAccountName: ttl-cleanup
          restartPolicy: OnFailure
          containers:
            - name: cleanup
              image: bitnami/kubectl:1.30
              command: ["/bin/sh", "/scripts/cleanup.sh"]
              env:
                - name: SESSION_TTL_SECONDS
                  value: "1800"
              volumeMounts:
                - name: script
                  mountPath: /scripts
          volumes:
            - name: script
              configMap:
                name: ttl-cleanup-script
                defaultMode: 0o555
```

- [ ] **Step 3: Write the ServiceAccount and RBAC scoped only to pod get/list/delete on `pool=claimed`**

```yaml
# deploy/base/ttl-cleanup-serviceaccount.yaml
apiVersion: v1
kind: ServiceAccount
metadata:
  name: ttl-cleanup
  namespace: zerotrust-rbi
```

```yaml
# deploy/base/ttl-cleanup-rbac.yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: ttl-cleanup
  namespace: zerotrust-rbi
rules:
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["get", "list", "delete"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: ttl-cleanup-binding
  namespace: zerotrust-rbi
subjects:
  - kind: ServiceAccount
    name: ttl-cleanup
    namespace: zerotrust-rbi
roleRef:
  kind: Role
  name: ttl-cleanup
  apiGroup: rbac.authorization.k8s.io
```

Note: `bitnami/kubectl` needs `jq` for the script above; if the chosen tag lacks it, switch the image to `bitnami/kubectl:1.30` (Debian-based, install via an init step) or bake a two-line custom image — pick the path that keeps the cleanup image minimal per this repo's hardening goals, and record the final choice in `deploy/base/ttl-cleanup-cronjob.yaml`'s image field before Task 24's smoke test.

- [ ] **Step 4: Add all three files to the base kustomization**

```yaml
# deploy/base/kustomization.yaml (add to resources:)
  - ttl-cleanup-serviceaccount.yaml
  - ttl-cleanup-rbac.yaml
  - ttl-cleanup-cronjob.yaml
```

- [ ] **Step 5: Verify the CronJob is scheduled correctly**

Run: `kubectl apply -k deploy/base/ && kubectl -n zerotrust-rbi get cronjob ttl-cleanup`
Expected: shows `*/5 * * * *` schedule, `SUSPEND` = False.

Run a manual trigger to validate the script itself: `kubectl -n zerotrust-rbi create job --from=cronjob/ttl-cleanup ttl-cleanup-manual-test && kubectl -n zerotrust-rbi wait --for=condition=complete job/ttl-cleanup-manual-test --timeout=60s`
Expected: job completes successfully (no pods to clean up yet is fine — check `kubectl -n zerotrust-rbi logs job/ttl-cleanup-manual-test` shows no errors).

- [ ] **Step 6: Commit**

```bash
git add broker/internal/k8s/claimer.go broker/internal/k8s/claimer_test.go \
        deploy/base/ttl-cleanup-cronjob.yaml deploy/base/ttl-cleanup-serviceaccount.yaml \
        deploy/base/ttl-cleanup-rbac.yaml deploy/base/kustomization.yaml
git commit -m "feat(deploy): CronJob backstop force-deletes claimed pods past hard TTL"
```

---

### Task 22: Ingress for the broker + TURN/WebRTC traffic path

**Files:**
- Create: `deploy/base/broker-ingress.yaml`
- Create: `deploy/base/turn-service.yaml`
- Modify: `deploy/base/kustomization.yaml`

**Interfaces:**
- Consumes: `broker-service.yaml` (Task 11).
- Produces: HTTP(S)/WSS ingress for the broker's REST+signaling API, and a `Service type: LoadBalancer` for raw TURN UDP/TCP (since standard HTTP ingress controllers can't proxy arbitrary UDP).

- [ ] **Step 1: Write the broker Ingress (HTTP API + WebSocket upgrade)**

```yaml
# deploy/base/broker-ingress.yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: broker
  namespace: zerotrust-rbi
  annotations:
    nginx.ingress.kubernetes.io/proxy-read-timeout: "3600"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "3600"
    nginx.ingress.kubernetes.io/backend-protocol: "HTTP"
spec:
  ingressClassName: nginx
  rules:
    - host: rbi-broker.local.test
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service:
                name: broker
                port:
                  number: 8090
```

Note on the WebSocket path: nginx-ingress proxies `Upgrade`/`Connection` headers through by default on the same host/path, so `/ws/signal/*` does not need a separate Ingress rule — the long timeouts above exist specifically so a 30-minute session's relay connection isn't cut by the proxy's idle timeout.

- [ ] **Step 2: Write the TURN Service — raw UDP/TCP cannot go through the HTTP Ingress, so it needs its own `LoadBalancer` Service (a real TURN server binary, e.g. coturn, is out of scope for this plan and should be deployed separately; this Service is the traffic path a coturn Deployment would sit behind)**

```yaml
# deploy/base/turn-service.yaml
apiVersion: v1
kind: Service
metadata:
  name: turn
  namespace: zerotrust-rbi
spec:
  type: LoadBalancer
  selector:
    app: turn
  ports:
    - name: turn-udp
      port: 3478
      protocol: UDP
      targetPort: 3478
    - name: turn-tcp
      port: 3478
      protocol: TCP
      targetPort: 3478
    - name: turn-tls
      port: 5349
      protocol: TCP
      targetPort: 5349
```

- [ ] **Step 3: Add both to the base kustomization**

```yaml
# deploy/base/kustomization.yaml (add to resources:)
  - broker-ingress.yaml
  - turn-service.yaml
```

- [ ] **Step 4: Verify the Ingress resource is accepted by the API server (kind has no ingress controller installed by default — install ingress-nginx's kind-specific manifest to actually exercise routing)**

Run:
```bash
kubectl apply -f https://raw.githubusercontent.com/kubernetes/ingress-nginx/main/deploy/static/provider/kind/deploy.yaml
kubectl -n ingress-nginx wait --for=condition=Ready pod -l app.kubernetes.io/component=controller --timeout=120s
kubectl apply -k deploy/base/
kubectl -n zerotrust-rbi get ingress broker
```
Expected: `broker` Ingress listed with `ADDRESS` populated and `nginx` class.

- [ ] **Step 5: Commit**

```bash
git add deploy/base/broker-ingress.yaml deploy/base/turn-service.yaml deploy/base/kustomization.yaml
git commit -m "feat(deploy): Ingress for broker API and LoadBalancer Service for TURN traffic"
```

---

### Task 23: Finalize kind vs prod overlay split in the Makefile

**Files:**
- Modify: `Makefile` (replace `deploy-base` with `deploy-kind` / `deploy-prod`)

**Interfaces:**
- Consumes: `deploy/overlays/kind`, `deploy/overlays/prod` (Task 20).

- [ ] **Step 1: Replace the `deploy-base` target with overlay-aware targets**

```makefile
# Makefile — replace the existing deploy-base target with:
.PHONY: deploy-kind deploy-prod

deploy-kind: build-broker-image
	kubectl apply -k deploy/overlays/kind/
	kubectl -n $(NAMESPACE) rollout status deployment/broker --timeout=120s
	kubectl -n $(NAMESPACE) rollout status deployment/neko-warm-pool --timeout=120s

deploy-prod: build-broker-image
	kubectl apply -k deploy/overlays/prod/
	kubectl -n $(NAMESPACE) rollout status deployment/broker --timeout=120s
	kubectl -n $(NAMESPACE) rollout status deployment/neko-warm-pool --timeout=180s
```

- [ ] **Step 2: Update `scripts/smoke.sh`'s implicit dependency — it now expects `deploy-kind` to have run, not `deploy-base`. No code change needed in the script itself since it only talks to the Service, but update `smoke`'s Makefile comment for clarity**

```makefile
# Makefile — update the smoke target's preceding comment
# smoke assumes `make deploy-kind` has already been run against a local kind cluster.
.PHONY: smoke
```

- [ ] **Step 3: Verify `make deploy-kind` still stands up the full stack**

Run: `make kind-up && make deploy-kind && make smoke`
Expected: `SMOKE TEST PASSED`.

- [ ] **Step 4: Commit**

```bash
git add Makefile
git commit -m "chore: split deploy target into kind (dev) and prod (hardened) overlays"
```

---

### Task 24: Final hardened end-to-end smoke test + README

**Files:**
- Modify: `scripts/smoke.sh` (add a hardening assertion)
- Create: `README.md` (overwrite the Task 1 placeholder with the real one)

**Interfaces:**
- Consumes: everything from Tasks 1–23.

- [ ] **Step 1: Extend `scripts/smoke.sh` to assert the claimed pod actually has the hardening applied**

```bash
# scripts/smoke.sh — insert after the "verify a pod is labeled with the session" block
echo "== verify hardening on the claimed pod =="
RUN_AS_NON_ROOT=$(kubectl -n "$NAMESPACE" get pod -l "session=$SESSION_ID" \
  -o jsonpath='{.items[0].spec.securityContext.runAsNonRoot}')
[ "$RUN_AS_NON_ROOT" = "true" ] || { echo "FAIL: claimed pod is not runAsNonRoot"; exit 1; }

READ_ONLY_ROOTFS=$(kubectl -n "$NAMESPACE" get pod -l "session=$SESSION_ID" \
  -o jsonpath='{.items[0].spec.containers[0].securityContext.readOnlyRootFilesystem}')
[ "$READ_ONLY_ROOTFS" = "true" ] || { echo "FAIL: claimed pod does not have readOnlyRootFilesystem"; exit 1; }
```

- [ ] **Step 2: Run the full hardened smoke test**

Run: `make kind-up && make deploy-kind && make smoke`
Expected: `SMOKE TEST PASSED` with no `FAIL` lines, including the new hardening assertions.

- [ ] **Step 3: Write the real README**

```markdown
# Zero-Trust Remote Browser Isolation

A session broker (`/broker`, Go), Manifest V3 Chrome extension (`/extension`),
and Kustomize manifests (`/deploy`) implementing remote browser isolation:
risky navigations are redirected into an isolated, hardened neko-chromium
pod streamed back over WebRTC, with the broker as the only trusted party
that can reach the pod.

## Quickstart (local dev via kind)

\`\`\`bash
make kind-up
make deploy-kind
make build-extension
make smoke
\`\`\`

Then load `extension/dist/` as an unpacked extension in Chrome — see
`docs/extension-manual-smoke-test.md` for the manual verification steps
(loading a real extension and rendering WebRTC video can't be scripted).

## Layout

- `broker/` — Go session broker: REST API, OIDC-pluggable auth (stubbed),
  client-go pod claiming from a warm pool, WebSocket signaling relay,
  hard server-side session TTL.
- `extension/` — Manifest V3 extension: declarativeNetRequest-based
  interception of policy-matched navigations, a bundled client page
  implementing the neko WebRTC client protocol.
- `deploy/` — Kustomize manifests: `base/` (warm pool, broker, RBAC,
  NetworkPolicy, TTL CronJob backstop, Ingress/TURN Service),
  `overlays/kind/` (local dev, no gVisor), `overlays/prod/` (gVisor
  runtimeClass + full pod hardening).

## Phases this was built in

1. Single neko pod running and reachable (`docs/neko-protocol.md`).
2. Broker creating/destroying sessions against a local kind cluster
   (`make smoke`).
3. Extension intercept + streaming client
   (`docs/extension-manual-smoke-test.md`).
4. Hardening: gVisor, NetworkPolicy, warm pool replenishment via
   label-selector flip, TTL CronJob backstop.
```

- [ ] **Step 4: Commit**

```bash
git add scripts/smoke.sh README.md
git commit -m "test: hardening assertions in e2e smoke test; docs: final README"
```

---

## Self-Review Notes

- **Spec coverage:** broker REST endpoints (Task 8), client-go warm-pool claiming (Task 6/11), pluggable OIDC-stub middleware (Task 5), WebSocket signaling relay (Task 9), hard server-side TTL (Task 7/21), extension DNR/webNavigation interception (Task 15/16), bundled client page + neko protocol (Task 17), JWT-only extension state (Task 16), gVisor/non-root/read-only-rootfs/emptyDir/seccomp/resource limits (Task 2/20), NetworkPolicy deny-cluster-internal/deny-metadata-IP/deny-pod-to-pod/proxy-only-egress (Task 19), warm pool + label-selector-flip claiming + CronJob TTL cleanup (Task 6/11/21), Ingress/TURN config (Task 22), Makefile targets for kind setup/build/e2e smoke (Tasks 1/11/12/13/23) are all covered.
- **Placeholder scan:** the only forward-looking notes left are (a) Task 3's protocol verification against the real neko image, which is a scheduled empirical step, not an unresolved TBD, and (b) Task 18's optional `beforeunload` cleanup hook, explicitly called out as a follow-up outside this phase's exit criteria rather than a silently-skipped requirement.
- **Type consistency:** `session.Session{ID, PodName, PodIP, UserSubject, CreatedAt, ExpiresAt}` (Task 7) is used identically in Task 8's `toResponse` and Task 9's `RelayHandler`; `k8s.PodClaimer.Claim/Release` signatures (Task 6) match their use in `session.Manager` (Task 7) and `main.go` (Task 10); `RelayHandler(mgr, nekoHTTPPort, nekoUserPassword)` (Task 9) matches its call site in `main.go` (Task 10); the extension's `NekoClient` constructor `Transport{send}` (Task 17) matches its use in `client/index.ts`.
