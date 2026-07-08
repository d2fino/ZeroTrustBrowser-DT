# Zero-Trust Remote Browser Isolation (RBI)

Render risky web pages inside a disposable, hardened browser running in
Kubernetes — never on the user's machine — and stream only pixels + input
back to a Chrome extension over WebRTC. A user's real browser never
executes untrusted page code; it only displays a video of a remote browser
that the **broker** (the single trusted control point) provisions, locks
down, navigates, and tears down on a hard timer.

This repository is a working reference implementation of that model: a Go
**session broker**, a Manifest V3 **Chrome extension**, and **Kustomize**
manifests for a hardened Kubernetes deployment. The isolated browser is
[m1k1o/neko](https://github.com/m1k1o/neko) (a WebRTC-streamed Chromium).

> **Status:** working end-to-end and verified live against a local `kind`
> cluster — including the video: navigating to a policy-matched site renders
> the isolated remote browser's screen (e.g. the live BBC homepage) streamed
> over WebRTC into the extension, with mouse/keyboard forwarded back. Media is
> relayed through a coturn TURN server (see
> [Running the live demo](#running-the-live-demo) and
> [Limitations](#limitations--known-follow-ups)).

---

## Table of contents

- [What it does](#what-it-does)
- [Key features](#key-features)
- [Architecture](#architecture)
- [How it works — request lifecycle](#how-it-works--request-lifecycle)
- [The zero-trust security model](#the-zero-trust-security-model)
- [Repository layout](#repository-layout)
- [Broker HTTP API](#broker-http-api)
- [Configuration](#configuration)
- [Quickstart (local dev via kind)](#quickstart-local-dev-via-kind)
- [Development & testing](#development--testing)
- [Limitations & known follow-ups](#limitations--known-follow-ups)

---

## What it does

1. A user navigates to a site that policy says should be isolated (e.g.
   anything on a configurable domain list).
2. The Chrome extension **intercepts** that navigation before it loads and
   redirects the tab to a bundled client page instead of the real site.
3. The client page asks the **broker** for a session. The broker **claims**
   a pre-warmed, hardened Chromium pod from a pool, stamps it with the
   session ID, and returns connection details.
4. The broker **navigates** that remote Chromium to the URL the user asked
   for (via Chrome DevTools Protocol, invoked over the Kubernetes
   `pods/exec` subresource — the CDP endpoint never leaves the pod).
5. The client page connects to the remote browser over **WebRTC** (with the
   broker relaying signaling), rendering the remote screen as video and
   forwarding mouse/keyboard input.
6. After a **hard, server-side TTL** (default 30 min) — or when the user is
   done — the broker deletes the pod. All session state lives server-side;
   the extension only ever holds a short-lived JWT in memory.

The result: untrusted page code executes in a gVisor-sandboxed,
non-root, read-only-rootfs pod with tightly restricted network egress —
isolated from the user's device, the cluster's internals, the cloud
metadata endpoint, and every other session's pod.

## Key features

- **Policy-based navigation interception** using Manifest V3
  `declarativeNetRequest` — matched navigations are redirected to the
  isolated client page; the domain policy is user-configurable and stored
  in `chrome.storage`.
- **Warm pool with instant claim** — the broker claims a running pod from a
  ready pool by flipping a label (`pool=warm` → `pool=claimed`) and
  detaching it from its ReplicaSet, so the ReplicaSet immediately spins up a
  replacement. No cold-start per session.
- **Broker-driven navigation** — the trusted broker (not the client)
  decides and performs what the isolated browser loads, via CDP over
  `pods/exec`. The target URL is validated to an `http`/`https` allow-list.
- **Pluggable authentication** — a clean `Authenticator` interface with a
  stub OIDC/JWT implementation you can swap for a real IdP without touching
  callers. HS256 with an algorithm-confusion guard; the extension stores the
  JWT only in `chrome.storage.session` (memory, never disk).
- **Hard server-side session TTL — enforced twice** — an in-broker reaper
  goroutine plus an independent Kubernetes `CronJob` backstop that deletes
  over-TTL pods even if the broker process has crashed and lost its
  in-memory session map.
- **Defense-in-depth pod hardening** — gVisor `runtimeClass`, `runAsNonRoot`,
  `readOnlyRootFilesystem`, `seccompProfile: RuntimeDefault`, all Linux
  capabilities dropped, no privilege escalation, `emptyDir` profile storage,
  and CPU/memory limits.
- **Zero-trust network policy** — neko pods can talk to *nothing* except DNS
  and an egress forward-proxy; the broker is the only pod allowed to reach
  them, and no pod can reach another session's pod or the cloud metadata IP.
- **WebSocket signaling relay** — the broker is the sole network path to the
  pod, so it brokers every WebRTC signaling frame between the extension and
  neko.

## Architecture

```mermaid
flowchart LR
    subgraph User["User's machine"]
        EXT["Chrome extension<br/>(MV3)"]
        CP["Bundled client page<br/>WebRTC + input"]
        EXT -- "redirect matched<br/>navigation" --> CP
    end

    subgraph K8s["Kubernetes cluster (namespace: zerotrust-rbi)"]
        BR["Broker (Go)<br/>REST + WS relay<br/>+ CDP-over-exec"]
        subgraph POOL["Warm pool (Deployment, N replicas)"]
            P1["neko pod<br/>Chromium + WebRTC<br/>gVisor, non-root, RO-rootfs"]
            P2["neko pod (warm)"]
        end
        FP["forward-proxy<br/>(egress path)"]
        CRON["TTL cleanup<br/>CronJob"]
    end

    CP -- "POST /auth/login<br/>POST /sessions {target}" --> BR
    CP -- "WSS /ws/signal/{id}<br/>(signaling)" --> BR
    BR -- "claim pod (label flip)<br/>navigate via pods/exec→CDP<br/>relay signaling" --> P1
    P1 -. "WebRTC media<br/>(needs TURN)" .-> CP
    P1 -- "egress only via proxy" --> FP
    CRON -- "delete over-TTL pods" --> POOL
```

**Trust boundary:** everything in `User's machine` is untrusted with respect
to the isolated page's code. The **broker** is the only component that can
reach the neko pods; the extension never talks to a pod directly except
through the broker-relayed WebRTC signaling channel.

## How it works — request lifecycle

| Step | Component | What happens |
|------|-----------|--------------|
| 1 | Extension `background` | `declarativeNetRequest` rule matches a policy domain and redirects the main-frame navigation to `chrome-extension://<id>/client.html?target=<url>`. A `webNavigation` listener logs the isolation for audit. |
| 2 | Extension `client` | Reads `?target=`, fetches a JWT from the broker (`POST /auth/login`, cached in `chrome.storage.session`), then `POST /sessions {target}` with the bearer token. |
| 3 | Broker `api` → `session` | Validates the JWT (auth middleware), then `Manager.Create` claims a pod via the `k8s.PodClaimer`. |
| 4 | Broker `k8s.PodClaimer` | Lists `app=neko,pool=warm` pods, JSON-patches one to remove its `ownerReferences` (so the ReplicaSet replenishes), and strategic-merge-patches its labels to `pool=claimed,session=<id>` plus a `claimed-at` timestamp annotation. |
| 5 | Broker `browser.Navigator` | Runs `curl -X PUT http://127.0.0.1:9223/json/new?<url>` **inside** the pod via `pods/exec`, driving Chromium's loopback-only CDP endpoint to the target. Target is scheme-validated; the command is argv (no shell) with a URL-escaped argument. Best-effort — a nav failure logs but never fails the session. |
| 6 | Broker `api` | Returns `201 {id, wsPath, target, expiresAt}`. `wsPath` is `/ws/signal/{id}`. |
| 7 | Extension `client` → `neko-client` | Opens `WSS <broker>/ws/signal/{id}`. The broker `signaling.RelayHandler` logs into neko's HTTP API, dials neko's WebSocket, and byte-relays frames both directions. The client runs the neko protocol: on `system/init` it sends `control/request` (to become input host) and `signal/request` (to trigger the SDP offer), answers the offer, and renders the video track; mouse/keyboard events are sent as `control/*` messages with pointer coordinates. |
| 8 | Broker `session` reaper **and** `ttl-cleanup` CronJob | Independently delete the pod once it passes its TTL; `DELETE /sessions/{id}` releases it early. |

## The zero-trust security model

The design assumes the isolated page is actively hostile and that the user's
device must be protected from it. Concretely:

- **The browser runs remotely, in a sandbox.** Untrusted JS never touches
  the user's machine. The pod uses gVisor (`runtimeClassName: gvisor`) for
  kernel-level syscall isolation, runs as a non-root user with a read-only
  root filesystem, drops all capabilities, forbids privilege escalation, and
  applies the `RuntimeDefault` seccomp profile. (gVisor is applied in the
  `prod` overlay; nodes must have the `runsc` runtime installed.)
- **The broker is the only trusted reachability path.** A `NetworkPolicy`
  (`deploy/base/networkpolicy-neko.yaml`) default-denies all ingress to neko
  pods except from `app=broker` on `:8080`, and default-denies all egress
  except DNS and the `forward-proxy` pod. By omission this blocks
  pod-to-pod traffic between sessions, blocks the cloud metadata IP
  (`169.254.169.254`), and blocks reaching cluster-internal services. This
  was verified live against a Calico-enabled cluster with positive and
  negative controls.
- **Navigation control lives in the broker, not the client.** The client
  requests a target; the broker validates it (`http`/`https` only — no
  `file://`, `chrome://`, `javascript:`, `data:`) and performs the
  navigation itself. Chromium's CDP endpoint is bound to loopback and is
  only reachable via the API-server-mediated `pods/exec`, never over the pod
  network — so the NetworkPolicy never has to open a CDP port.
- **Session state is server-side; the client is nearly stateless.** The
  extension holds only a short-lived JWT, in `chrome.storage.session`
  (cleared on browser restart, never written to disk). Everything else —
  which pod, which session, when it expires — lives in the broker.
- **TTL is a hard server-side limit, enforced redundantly.** The broker's
  reaper enforces it in-process; the `CronJob` backstop enforces it even if
  the broker is down, reading a `claimed-at` annotation off the pod itself.
  A pod cannot outlive its TTL by relying on client behavior.
- **Least-privilege RBAC.** The broker's `ServiceAccount` gets only
  `pods` get/list/watch/patch/delete + `pods/exec` create + `get` on the one
  named neko-credentials `Secret`, all namespace-scoped. The cleanup job gets
  only `pods` get/list/delete. No `ClusterRole`s.

## Repository layout

```
broker/                     Go session broker
  cmd/broker/main.go         wiring: config -> k8s client -> manager -> HTTP server
  internal/
    config/                  env-based configuration
    auth/                    Authenticator interface, stub OIDC/JWT, HTTP middleware
    k8s/                     PodClaimer (warm-pool claim/release), Secret reader
    session/                 Session type + Manager with hard-TTL reaper
    api/                     chi router, /auth/login + /sessions handlers
    signaling/              WebSocket signaling relay (client <-> neko pod)
    browser/                 CDP-over-pods/exec navigator + target validation
  Dockerfile                 distroless, non-root broker image

extension/                  Manifest V3 Chrome extension (TypeScript, esbuild)
  src/
    background/              declarativeNetRequest rules + webNavigation audit
    shared/                  domain policy storage, session-only JWT
    client/                  neko WebRTC client protocol + client page
    options/                 policy editor UI
  manifest.json, esbuild.config.mjs, tsconfig.json

deploy/                     Kustomize manifests
  base/                      warm pool, broker, RBAC, NetworkPolicy,
                             forward-proxy, TTL CronJob, Ingress, TURN Service
  overlays/kind/             local dev (hardening minus gVisor)
  overlays/prod/             gVisor runtimeClass + full pod hardening
  kind-config.yaml           local cluster definition

scripts/
  smoke.sh                   end-to-end control-plane smoke test
  probe-neko.sh              neko login/protocol probe
docs/
  neko-protocol.md           empirically-verified neko login + WS protocol
  extension-manual-smoke-test.md   manual browser verification steps
Makefile                    kind setup, image build, deploy, smoke test
```

## Broker HTTP API

All `/sessions*` routes and the signaling WebSocket require an
`Authorization: Bearer <jwt>` header.

| Method | Path | Auth | Body | Response |
|--------|------|------|------|----------|
| `POST` | `/auth/login` | none | `{"subject":"<user>"}` | `200 {"token":"<jwt>"}` |
| `POST` | `/sessions` | yes | `{"target":"https://…"}` | `201 {"id","wsPath","target","expiresAt"}` / `503` if pool empty |
| `GET` | `/sessions/{id}` | yes | — | `200 {session}` / `404` |
| `DELETE` | `/sessions/{id}` | yes | — | `204` / `404` |
| `GET` | `/ws/signal/{id}` | yes | — | WebSocket upgrade → signaling relay |

## Configuration

The broker reads configuration from environment variables:

| Variable | Default | Purpose |
|----------|---------|---------|
| `JWT_SIGNING_KEY` | *(required)* | HS256 signing key for session JWTs |
| `LISTEN_ADDR` | `:8090` | HTTP listen address |
| `NAMESPACE` | `zerotrust-rbi` | namespace the broker operates in |
| `WARM_LABEL_SELECTOR` | `app=neko,pool=warm` | selector for claimable pods |
| `SESSION_TTL_SECONDS` | `1800` | hard session TTL (30 min) |
| `NEKO_HTTP_PORT` | `8080` | neko HTTP/WS API port on the pod |

In-cluster, `JWT_SIGNING_KEY` is sourced from a Kubernetes `Secret`, and
neko credentials from the `neko-credentials` `Secret`. The committed secret
values are clearly-marked dev placeholders (`dev-signing-key-REPLACE-IN-PROD`,
`changeme-*`) — replace them (ideally with sealed/external secrets) for any
real deployment.

## Quickstart (local dev via kind)

Prerequisites: Docker, [`kind`](https://kind.sigs.k8s.io/), `kubectl`, Go
1.26+, Node 18+.

```bash
make kind-up          # create the local kind cluster
make deploy-kind      # build the broker image, load images, apply the kind overlay
make build-extension  # bundle the extension into extension/dist/
make smoke            # run the end-to-end control-plane smoke test
```

Then load the extension in Chrome:

1. Open `chrome://extensions`, enable **Developer mode**, click **Load unpacked**.
2. Select `extension/dist/`.
3. Open the extension's **options** page, add a domain (e.g. `example.com`),
   Save.
4. `kubectl -n zerotrust-rbi port-forward svc/broker 8090:8090` (the client
   page reaches the broker at `localhost:8090`).
5. Navigate to `http://example.com` — the tab redirects to the isolated
   client page, a pod is claimed (`kubectl -n zerotrust-rbi get pods -l pool=claimed`),
   and the broker drives that pod's Chromium to the target.

See `docs/extension-manual-smoke-test.md` for the full manual procedure and
`docs/neko-protocol.md` for the verified neko protocol details.

## Running the live demo

To actually *see* the isolated browser render (video + input), the WebRTC
media has to reach your browser. Locally that goes through the in-cluster
coturn TURN server: your browser reaches coturn over TCP (via a port-forward),
and coturn relays to the neko pod over in-cluster UDP. After
`make kind-up && make deploy-kind && make build-extension`:

```bash
# 1. Broker API + signaling relay
kubectl -n zerotrust-rbi port-forward svc/broker 8090:8090 &
# 2. WebRTC media relay (coturn) — the browser reaches it at 127.0.0.1:3478
kubectl -n zerotrust-rbi port-forward svc/turn 3478:3478 &
```

Then in Chrome: load `extension/dist/` unpacked, add a domain (e.g.
`bbc.co.uk`) on the options page, and navigate to it. The tab redirects to the
isolated client page, the broker claims a pod and drives its Chromium to the
site, and the remote screen streams in over WebRTC — you can click and type
into it. (One active session at a time in local dev; the coturn `turn` Service
and neko's ICE config are wired in `deploy/base/coturn.yaml` and
`deploy/base/neko-warm-pool-deployment.yaml`.)

## Development & testing

```bash
# Broker unit tests (fake Kubernetes clientset, no cluster needed)
cd broker && go test ./...

# Extension unit tests
cd extension && npm install && npx vitest run

# Full control-plane smoke test against a live kind cluster
make smoke
```

`make smoke` verifies the entire control plane live: login → session
creation → warm-pool pod claim → the pod carrying the session label →
`GET`/`DELETE` lifecycle → warm-pool replenishment to *Ready* → and pod
hardening assertions (`runAsNonRoot`, `readOnlyRootFilesystem`) on the
claimed pod.

## Limitations & known follow-ups

**WebRTC media requires a TURN relay (works locally via coturn).** Video is
relayed through the in-cluster coturn TURN server (`deploy/base/coturn.yaml`):
both the browser and the neko pod connect *out* to coturn, which bridges the
media. Locally the browser reaches coturn over **TCP** (`kubectl port-forward
svc/turn 3478:3478`), because Docker Desktop's userspace networking on macOS
does not carry WebRTC media over **UDP** (its NAT doesn't preserve the
symmetric mapping ICE needs) and `kubectl port-forward` can't carry WebRTC
over TCP directly either — TURN-over-TCP is the reliable path. In production
you'd instead expose coturn on a routable address (public IP / LoadBalancer)
so browsers reach it directly. This is an infrastructure detail of the media
plane, not a code gap.

**Browser internet egress.** The isolated browser reaches the internet only
through the in-cluster `forward-proxy` (the NetworkPolicy default-denies
everything else), and Chromium is configured with `--proxy-server` to route
through it. For pages to actually load, that proxy needs working upstream
egress — which local/sandboxed environments often block at the network
layer. Navigation is still correctly *issued* by the broker regardless.

**Intentional, tracked follow-ups (not blocking this milestone):**

- **Per-user session authorization.** Any authenticated caller can
  `GET`/`DELETE`/relay any session by id. Ids are unguessable UUIDv4s
  (mitigating enumeration), but per-user ownership scoping should be added
  before multi-tenant use.
- **`web_accessible_resources` scope.** Currently `<all_urls>`; should be
  narrowed to the origins that actually need the bundled client page.
- **Signaling `CheckOrigin`.** The relay's WebSocket accepts any origin
  (mitigated by JWT auth); tighten to a known-origin allowlist.

---

Built as a phased, reviewed reference implementation. The isolated browser
is [m1k1o/neko](https://github.com/m1k1o/neko); the broker uses
[client-go](https://github.com/kubernetes/client-go),
[chi](https://github.com/go-chi/chi), and
[gorilla/websocket](https://github.com/gorilla/websocket).
