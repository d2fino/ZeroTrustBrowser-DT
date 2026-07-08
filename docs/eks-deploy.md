# Deploying to AWS EKS

This is a runbook for running the RBI backend (broker + neko warm pool +
coturn) on an **existing** AWS EKS cluster, with the Chrome extension's
client page reaching it from the outside. It gets you to the same working
state as the [kind quickstart](../README.md#quickstart-local-dev-via-kind)
and [live demo](../README.md#running-the-live-demo) — including WebRTC
video — but reachable over the public internet instead of a local
`kubectl port-forward`.

**Scope of this pass: "prove it works."** It keeps the stub OIDC
authenticator, the committed dev secrets (`dev-signing-key-REPLACE-IN-PROD`,
neko's `changeme-*` passwords, coturn's `neko:nekopass`), and coturn exactly
as architected on kind — just reachable publicly instead of via
port-forward. It drops gVisor, since EKS has no managed gVisor runtime,
while keeping every other hardening control (non-root, read-only rootfs,
seccomp `RuntimeDefault`, dropped capabilities, NetworkPolicy, RBAC, hard
TTL). See [Security follow-ups before real use](#security-follow-ups-before-real-use)
for what's still required before trusting this with real traffic.

**All commands below are for you to run against your own cluster.** Nothing
in this repository or its Makefile targets runs `aws`/`eksctl` cluster-admin
commands or touches your AWS account automatically.

---

## Prerequisites

- An existing EKS cluster, with your `kubectl` context already pointed at it
  (`kubectl config current-context` shows the EKS cluster).
- An ECR repository for the broker image (or permission to create one).
- The [AWS Load Balancer Controller](https://kubernetes-sigs.github.io/aws-load-balancer-controller/)
  installed in the cluster — required for the `service.beta.kubernetes.io/aws-load-balancer-*`
  annotations used by `deploy/overlays/eks/broker-service-patch.yaml` and
  `turn-service-patch.yaml` to actually provision NLBs. Without it, those
  Services fall back to the default in-tree ELB provisioner (may still work,
  but untested here).
- **CRITICAL SECURITY CALLOUT — NetworkPolicy enforcement.** EKS's default
  VPC CNI does **not** enforce `NetworkPolicy` objects unless you explicitly
  enable it:
  - VPC CNI addon v1.14+: set `ENABLE_NETWORK_POLICY=true` (either via the
    addon's configuration values, or `kubectl set env` on the
    `aws-node` DaemonSet), **or**
  - install [Calico](https://docs.tigera.io/calico/latest/getting-started/kubernetes/managed-public-cloud/eks)
    (or another NetworkPolicy-capable CNI add-on) in the cluster.

  **Without one of these, `deploy/base/networkpolicy-neko.yaml` is silently
  a no-op.** The neko pods' egress isolation — deny cluster-internal
  services, deny the `169.254.169.254` cloud metadata endpoint, deny
  pod-to-pod traffic to other sessions' pods — depends entirely on the CNI
  enforcing it. `kubectl apply` will succeed either way; the manifest gives
  no error or warning if enforcement is absent. **Verify enforcement is on
  before trusting the security model** (e.g. exec into a neko pod and
  confirm `curl http://169.254.169.254` and cluster-internal Service IPs
  time out, the same live positive/negative-control test already run
  against the kind+Calico setup for this repo).

---

## Step 1 — build and push the broker image, wire up the overlay

```bash
# Create the ECR repo (skip if it already exists)
aws ecr create-repository --repository-name zerotrust-rbi-broker --region <REGION>

# Build and push (Makefile target — see Makefile for the exact commands)
make push-broker-ecr \
  ECR_REPO=<ACCOUNT>.dkr.ecr.<REGION>.amazonaws.com/zerotrust-rbi-broker \
  AWS_REGION=<REGION>

# Point the eks overlay at the real image (replaces the ACCOUNT/REGION
# placeholders baked into deploy/overlays/eks/kustomization.yaml)
cd deploy/overlays/eks
kustomize edit set image \
  zerotrust-rbi/broker:dev=<ACCOUNT>.dkr.ecr.<REGION>.amazonaws.com/zerotrust-rbi-broker:latest
cd -
```

(`kustomize edit` requires the standalone `kustomize` binary; if you don't
have it, hand-edit the `images:` block in `deploy/overlays/eks/kustomization.yaml`
instead — same effect.)

The neko/coturn/tinyproxy/ttl-cleanup images are all pulled from public
registries (`ghcr.io`, Docker Hub, etc.) unchanged — no ECR needed for those.

---

## Step 2 — deploy, then wire up the public addresses

```bash
make deploy-eks
```

This applies `deploy/overlays/eks/` and waits for the broker, coturn, and
neko-warm-pool rollouts. At this point coturn's `--external-ip` and neko's
frontend ICE server still say the literal placeholder `TURN_PUBLIC_ADDR` —
fix that next.

```bash
# Broker's public address (NLB hostname or IP, once provisioned — can take
# a couple of minutes on first creation)
kubectl -n zerotrust-rbi get svc broker -o jsonpath='{.status.loadBalancer.ingress[0].hostname}{.status.loadBalancer.ingress[0].ip}'; echo

# coturn's public address
kubectl -n zerotrust-rbi get svc turn -o jsonpath='{.status.loadBalancer.ingress[0].hostname}{.status.loadBalancer.ingress[0].ip}'; echo
```

Once you have the coturn public address (call it `TURN_ADDR`), patch both
places that reference it and restart the two Deployments:

```bash
# coturn's --external-ip is a CLI arg (not an env var), so patch the
# container's args array directly. Index 10 is --external-ip=... in
# deploy/base/coturn.yaml's args list (deploy/overlays/eks/coturn-eks-patch.yaml
# sets it to the TURN_PUBLIC_ADDR placeholder) -- adjust the index if you've
# reordered the args.
kubectl -n zerotrust-rbi patch deployment coturn --type=json -p='[
  {"op":"replace","path":"/spec/template/spec/containers/0/args/10","value":"--external-ip='"$TURN_ADDR"'"}
]'

kubectl -n zerotrust-rbi set env deployment/neko-warm-pool \
  NEKO_WEBRTC_ICESERVERS_FRONTEND="[{\"urls\":[\"turn:${TURN_ADDR}:3478?transport=tcp\"],\"username\":\"neko\",\"credential\":\"nekopass\"}]"

kubectl -n zerotrust-rbi rollout status deployment/coturn --timeout=120s
kubectl -n zerotrust-rbi rollout status deployment/neko-warm-pool --timeout=180s
```

(Note: `neko-warm-pool`'s `BACKEND` ICE server is untouched — it stays the
in-cluster `turn.zerotrust-rbi.svc.cluster.local` DNS name from base, since
the pod reaches coturn in-cluster regardless of how the browser reaches it.)

### coturn media — the genuinely tricky part

coturn behind a plain cloud load balancer is the piece most likely to need
live iteration, exactly as the TCP-vs-UDP wrinkle did on kind. Two options:

**Recommended primary: `hostNetwork: true` on a public-subnet node.** Run
the coturn pod with `hostNetwork: true`, scheduled (via `nodeSelector` /
taint+toleration) onto a node that sits in a public subnet with a public
IP, open the node's security group for UDP+TCP `3478` and the relay range
`49160-49200`, and set `--external-ip=<node's public IP>`. This is the
standard, reliable way to deploy a TURN server anywhere (not EKS-specific)
because it sidesteps the load-balancer relay-port problem entirely: coturn
binds directly to the host's real, routable IP and there's no NAT/LB layer
in front of it re-mapping the dynamic relay ports it allocates per session.
This repo's `deploy/overlays/eks/turn-service-patch.yaml` does *not*
implement this — it's a manifest change you'll make live once you've
picked/labeled the node, matching how the coturn TCP-vs-UDP path on kind
also needed live iteration rather than being fully solved in a manifest
up front.

**Alternative (what's in this overlay): NLB via `turn-service-patch.yaml`.**
Simpler to apply (already wired up), but only forwards the ports it's
explicitly given (`3478`). It does **not** solve the relay-port range
(`49160`–`49200`, allocated dynamically per session) — an NLB's listener
set is static, so you'd need ~40 additional listeners (one per relay port)
fanned out to the coturn pod, which is brittle and doesn't scale with
concurrent sessions. Treat the NLB path as a starting point for reaching
the TURN *control* port only; expect to need the hostNetwork approach (or
a purpose-built TURN ingress solution) for reliable concurrent-session
media.

Either way: after changing the public address, re-run the `--external-ip`
patch above.

---

## Step 3 — build the extension against the public broker

```bash
BROKER_BASE_URL=http://<broker-nlb-addr>:8090 make build-extension
```

This bakes `<broker-nlb-addr>` into `extension/dist/client.js` at build time
(see `extension/esbuild.config.mjs`'s `define` and the
`declare const __BROKER_BASE_URL__` in `extension/src/client/index.ts`).

> For a real deployment, put TLS in front of the broker (ACM certificate on
> the NLB, terminating `https`/`wss`) rather than plaintext `http`/`ws` —
> this is flagged as a hardening follow-up below, matching this pass's
> "prove it works, keep dev secrets" scope.

Then load it in Chrome:

1. Open `chrome://extensions`, enable **Developer mode**, click **Load unpacked**.
2. Select `extension/dist/`.
3. Open the extension's **options** page, add a policy domain (e.g. `bbc.co.uk`), Save.

---

## Step 4 — verify

Navigate to the policy-matched domain in Chrome. The tab should redirect to
the isolated client page, and:

**Via `kubectl`:**

```bash
# A session was created and a pod claimed
kubectl -n zerotrust-rbi get pods -l pool=claimed

# WebRTC actually connected inside the claimed pod
kubectl -n zerotrust-rbi logs <claimed-pod-name> -c neko | grep -i "webrtc connected"
# expect a line like: ... set webrtc connected=true ...
```

**Visually:** the remote page (e.g. the live BBC homepage) renders inside
the `<video>` element on the client page, and mouse/keyboard forwarded to
it work.

**Multi-session note:** unlike the kind quickstart (limited to one active
session at a time, an artifact of `kubectl port-forward` only carrying one
local listener), EKS has no such constraint — the NLBs and public coturn
address serve all concurrent sessions, so multiple users/tabs can hold
independent sessions simultaneously.

---

## Security follow-ups before real use

This pass proves the flow works end-to-end on EKS; it does **not** make it
production-ready. Before trusting this with real (non-toy) traffic:

- **Enable NetworkPolicy enforcement** (VPC CNI `ENABLE_NETWORK_POLICY=true`
  or Calico) — see the prerequisites callout above. Without it the neko
  egress isolation is a no-op regardless of what the manifest says.
- **Rotate all dev secrets**: the broker's `JWT_SIGNING_KEY`
  (`dev-signing-key-REPLACE-IN-PROD`), neko's `NEKO_MEMBER_MULTIUSER_*`
  passwords (`changeme-*` in `deploy/base/neko-credentials-secret.yaml`),
  and coturn's static TURN credential (`neko:nekopass`). Ideally move these
  to sealed-secrets / External Secrets Operator / AWS Secrets Manager
  instead of plain `Secret` manifests.
- **Add TLS**: ACM certificate on the broker NLB (https + wss) and,
  ideally, on coturn (`--cert`/`--pkey`, dropping `--no-tls`/`--no-dtls`) or
  cert-manager for in-cluster certs.
- **Swap the stub OIDC authenticator for a real IdP.** The broker's
  `Authenticator` interface (`broker/internal/auth/`) is designed to be
  pluggable without touching callers — this is the natural place to wire in
  Cognito/Okta/Auth0/etc.
- **Add per-user session authorization** — currently any authenticated
  caller can `GET`/`DELETE`/relay any session by id (mitigated somewhat by
  unguessable UUIDv4 ids, but not a substitute for real ownership scoping).
  Tracked in the README's [Limitations & known follow-ups](../README.md#limitations--known-follow-ups).
- Narrow the extension's `web_accessible_resources` scope and the
  signaling WebSocket's `CheckOrigin` (both already tracked in the README).

These mirror the README's existing "Limitations & known follow-ups" section
— nothing here is new scope, just restated in the context of a cloud
deployment where the stakes of skipping them are higher (public NLBs vs. a
local port-forward).
