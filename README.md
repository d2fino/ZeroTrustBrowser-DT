# Zero-Trust Remote Browser Isolation

A session broker (`/broker`, Go), Manifest V3 Chrome extension (`/extension`),
and Kustomize manifests (`/deploy`) implementing remote browser isolation:
risky navigations are redirected into an isolated, hardened neko-chromium
pod streamed back over WebRTC, with the broker as the only trusted party
that can reach the pod. The broker also drives the isolated browser to the
client's requested target URL itself, over the Kubernetes `pods/exec`
subresource against chromium's loopback-only Chrome DevTools Protocol
endpoint inside the pod — the extension's navigation target is not merely
cosmetic, it is the URL the broker actually loads on the user's behalf.

## Quickstart (local dev via kind)

```bash
make kind-up
make deploy-kind
make build-extension
make smoke
```

Then load `extension/dist/` as an unpacked extension in Chrome — see
`docs/extension-manual-smoke-test.md` for the manual verification steps
(loading a real extension and rendering WebRTC video can't be scripted).

## Layout

- `broker/` — Go session broker: REST API, OIDC-pluggable auth (stubbed),
  client-go pod claiming from a warm pool, WebSocket signaling relay,
  hard server-side session TTL, and CDP-over-`pods/exec` navigation of the
  claimed pod to the session's target URL.
- `extension/` — Manifest V3 extension: declarativeNetRequest-based
  interception of policy-matched navigations, a bundled client page
  implementing the neko WebRTC client protocol, and the redirect target
  passed through to the broker as the session's navigation URL.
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
5. Broker-driven navigation: the broker execs into the claimed pod and
   drives chromium's CDP endpoint to the session's target URL, so the
   isolated browser actually loads what the user asked for.

## Local limitations

`make smoke` exercises the full control plane end-to-end against a live
kind cluster — login, session creation, warm-pool pod claim, WebSocket
signaling relay, broker-driven CDP navigation, hard TTL expiry/cleanup, and
pod hardening (`runAsNonRoot`, `readOnlyRootFilesystem`) — and this has been
verified live, not just asserted in code.

What it does **not** exercise locally is the actual WebRTC **video**
stream. Rendering that in a browser requires a TURN server (coturn)
reachable from both the host browser and the neko pod. This plan
provisions the traffic path for that — an Ingress for the broker API and a
`turn` `LoadBalancer` Service for TURN/STUN traffic — but intentionally
does not deploy coturn itself, and kind's local port mappings don't expose
the `ingress-nginx` hostPorts either. So live video streaming needs a real
coturn deployment plus a reachable ingress in front of it; it isn't
exercisable on local kind out of the box. This is an infrastructure
boundary of local dev, not a gap in the broker/extension/deploy code.

See `docs/extension-manual-smoke-test.md` for how far manual verification
can go locally (session creation, pod claiming, and the client page
reaching the signaling relay) without a real TURN deployment.
