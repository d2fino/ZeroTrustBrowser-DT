# Task 26 — AWS EKS deployment path

## Scope

Add an EKS deployment path to the existing zero-trust RBI system (Go broker
+ MV3 extension + Kustomize manifests), currently running on local `kind`.
"Prove it works" pass: keep stub OIDC + dev secrets + coturn, get the full
flow (incl. WebRTC video) running on EKS, drop gVisor (no managed gVisor on
EKS), keep all other hardening. Produce artifacts only — no AWS/EKS access
was available or used; no live EKS verification is claimed anywhere.

---

## Deliverable 1 — extension build-time broker URL

**Files changed:**
- `extension/esbuild.config.mjs` — added an esbuild `define` mapping
  `__BROKER_BASE_URL__` to `JSON.stringify(process.env.BROKER_BASE_URL || "http://localhost:8090")`.
- `extension/src/client/index.ts` — replaced the hardcoded
  `const BROKER_BASE_URL = "http://localhost:8090"` with
  `declare const __BROKER_BASE_URL__: string;` + `const BROKER_BASE_URL = __BROKER_BASE_URL__;`.

**Proof the URL bakes in at build time:**

```
$ npm run build && grep -o 'localhost:8090' dist/client.js
localhost:8090                                    # default preserved, backwards-compatible

$ BROKER_BASE_URL=https://broker.example.test npm run build
$ grep -o 'https://broker.example.test' dist/client.js
https://broker.example.test                       # custom URL baked in
$ grep -c 'localhost:8090' dist/client.js
0                                                  # no leftover default
```

**Validated:** `npx tsc --noEmit` (no errors), `npx vitest run` (18/18
pass), `npm run build` (both default and `BROKER_BASE_URL=...` override) —
all pass.

---

## Deliverable 2 — `deploy/overlays/eks/`

New directory, 9 files:

| File | Role |
|---|---|
| `kustomization.yaml` | Ties it together: base + 2 configmaps + `images:` transformer (ECR placeholder) + 7 patches. |
| `neko-supervisord-configmap.yaml` | Copy of `overlays/kind`'s (byte-identical to `overlays/prod`'s too — confirmed via `diff`, gVisor-independent). |
| `neko-chromium-configmap.yaml` | Same — copy, confirmed identical across kind/prod. |
| `neko-hardening-patch-extra.yaml` | Same — copy, confirmed identical across kind/prod (supervisord user=root / socket-chown / writable-path fixes). |
| `neko-hardening-patch.yaml` | **New** (EKS-specific): same container hardening as `overlays/prod`'s file (`runAsNonRoot`, `runAsUser: 1000`, `readOnlyRootFilesystem`, `seccompProfile: RuntimeDefault`, dropped caps, emptyDirs) but with `runtimeClassName: gvisor` **removed** — this is the one substantive difference from `overlays/prod`, and is what makes the overlay EKS-appropriate. |
| `broker-service-patch.yaml` | Patches `broker` Service to `type: LoadBalancer` + AWS NLB annotations (`aws-load-balancer-type: external`, `nlb-target-type: ip`, `scheme: internet-facing`), port 8090 unchanged. |
| `turn-service-patch.yaml` | Same NLB annotations on the already-`LoadBalancer` `turn` Service. Comment documents the relay-port-range caveat (an NLB only forwards `3478`, not the dynamic `49160-49200` relay range). |
| `coturn-eks-patch.yaml` | Patches coturn's Deployment args, setting `--external-ip=TURN_PUBLIC_ADDR` (**placeholder** — chicken-and-egg, address unknown until the Service exists). |
| `neko-eks-patch.yaml` | Patches only `NEKO_WEBRTC_ICESERVERS_FRONTEND` to `turn:TURN_PUBLIC_ADDR:3478?transport=tcp` (**placeholder**); `BACKEND` iceserver is untouched (stays in-cluster `turn.zerotrust-rbi.svc.cluster.local` DNS from base). |

**Fixed vs. placeholder, at a glance:**
- **Fixed by this overlay:** all pod-level hardening (non-root, RO-rootfs,
  seccomp, dropped caps, emptyDirs, supervisord/chromium ConfigMap fixes),
  NetworkPolicy/RBAC/TTL-reaper (all inherited unchanged from `../../base`),
  Service `type: LoadBalancer` + NLB annotations.
- **Placeholder, user must fill at deploy time:**
  1. Broker image: `<ACCOUNT>.dkr.ecr.<REGION>.amazonaws.com/zerotrust-rbi-broker:latest` in the `images:` transformer.
  2. `TURN_PUBLIC_ADDR` in `coturn-eks-patch.yaml` and `neko-eks-patch.yaml` (coturn's real public address, known only after first deploy).

**No gVisor:** confirmed no `runtimeClassName` field anywhere in the
rendered output (`grep -n runtimeClassName` on the rendered manifest —
zero hits; only comment mentions in source explaining *why* it's absent).
`overlays/prod/gvisor-runtimeclass.yaml` is not referenced.

**Local validation:**
```
$ kubectl kustomize deploy/overlays/eks/ > /tmp/eks-rendered.yaml
$ echo $?
0
```
Manually inspected the rendered output: broker/turn Services carry the NLB
annotations and correct selectors/ports; coturn Deployment's args end in
`--external-ip=TURN_PUBLIC_ADDR`; neko-warm-pool Deployment has
`runAsNonRoot`/`runAsUser: 1000`/`seccompProfile`/dropped caps/RO-rootfs,
all ConfigMap mounts and emptyDirs from the `-extra` patch, and
`NEKO_WEBRTC_ICESERVERS_FRONTEND` set to the placeholder while `_BACKEND`
is untouched; broker Deployment's image is the ECR placeholder string.
Re-ran `kubectl kustomize` on `overlays/kind` and `overlays/prod` as a
regression check — both still render (`exit 0`).

---

## Deliverable 3 — Makefile targets

Added, guarded by placeholder-default variables (`ECR_REPO`, `TAG`,
`AWS_REGION`):

- `push-broker-ecr` — `aws ecr get-login-password | docker login`, `docker
  build`, `docker push`. (One fix during validation: the ECR-repo-to-registry-host
  extraction had to move from a `$(shell ...)` — evaluated eagerly by make,
  breaking on the literal `<ACCOUNT>`/`<REGION>` placeholder text — into a
  quoted `"$$(...)"` inside the recipe, deferred to actual shell execution.)
- `deploy-eks` — `kubectl apply -k deploy/overlays/eks/` + rollout status
  for `broker`, `coturn`, `neko-warm-pool` (180s timeout for neko, matching
  `deploy-prod`'s longer timeout). Comment notes it assumes the kubectl
  context points at EKS and the ECR image is already set in the overlay.

**Validated:** `make -n <target>` for all of `kind-up`, `deploy-kind`,
`deploy-prod`, `smoke`, `build-extension` (unchanged, still render
correctly) plus the two new targets (`push-broker-ecr`, `deploy-eks`) — all
produce the expected shell commands with no make-syntax errors.

---

## Deliverable 4 — `docs/eks-deploy.md`

Ordered runbook covering: prerequisites (existing cluster, ECR repo, AWS
Load Balancer Controller, and the **critical NetworkPolicy-enforcement
callout** — EKS's default VPC CNI does not enforce `NetworkPolicy` without
`ENABLE_NETWORK_POLICY=true` on VPC CNI v1.14+ or Calico, stated plainly as
a must-do before trusting the neko egress-isolation model); Step 1
(ECR + `make push-broker-ecr` + `kustomize edit set image`); Step 2 (deploy,
fetch broker/coturn public addresses, patch coturn `--external-ip` via a
JSON-patch on the args array (index 10, called out explicitly) and neko's
frontend iceserver via `kubectl set env`, restart both); a dedicated
**coturn-on-EKS** subsection recommending `hostNetwork: true` on a
public-subnet node with security-group-opened UDP/TCP 3478 + relay range
49160–49200 as the reliable primary path, with the NLB approach documented
as the simpler-but-limited alternative (explicitly flagged as not solving
the relay-port-range problem, and as the part most likely to need live
iteration — same as the TCP/UDP wrinkle that came up on kind); Step 3
(`BROKER_BASE_URL=... make build-extension`, load unpacked, add a policy
domain, TLS-follow-up note); Step 4 (verify via `kubectl` pod-claim +
`webrtc connected=true` log grep, and visually); a multi-session note
(EKS has no single-session constraint, unlike kind's port-forward
limitation); and a "Security follow-ups before real use" section (enable
CNI network policy, rotate all dev secrets, add TLS, swap stub OIDC,
per-user session authz — cross-referencing the README's existing
Limitations section).

---

## Local validation summary

| Check | Result |
|---|---|
| `kubectl kustomize deploy/overlays/eks/` | Renders, exit 0 |
| `kubectl kustomize deploy/overlays/kind/` (regression) | Renders, exit 0 |
| `kubectl kustomize deploy/overlays/prod/` (regression) | Renders, exit 0 |
| `cd broker && go test ./...` | All packages pass |
| `cd extension && npx tsc --noEmit` | No errors |
| `cd extension && npx vitest run` | 18/18 pass |
| `cd extension && npm run build` (default) | Builds; `localhost:8090` baked in |
| `BROKER_BASE_URL=... npm run build` | Builds; custom URL baked in, no leftover default |
| `make -n <target>` for all Makefile targets, old and new | All render correctly, no syntax errors |

No live EKS cluster, `aws`/`eksctl`/`kubectl`-against-EKS command was run or
attempted — none of this was available, per constraints.

---

## Deploy-time values the user must supply (not guessable/derivable locally)

1. **ECR repo + region + broker image tag** — `ECR_REPO`, `AWS_REGION`,
   `TAG` for `make push-broker-ecr`, and the corresponding
   `kustomize edit set image` in `deploy/overlays/eks/`.
2. **Broker's public NLB address** — from `kubectl get svc broker` after
   first deploy; used to rebuild the extension with `BROKER_BASE_URL=`.
3. **coturn's public address** — from `kubectl get svc turn` (NLB path) or
   the chosen node's public IP (recommended `hostNetwork` path); patched
   into coturn's `--external-ip` arg and neko's
   `NEKO_WEBRTC_ICESERVERS_FRONTEND` env var, then both Deployments
   restarted.

---

## Files created/changed

**Changed:**
- `extension/esbuild.config.mjs`
- `extension/src/client/index.ts`
- `Makefile`

**Created:**
- `deploy/overlays/eks/kustomization.yaml`
- `deploy/overlays/eks/neko-supervisord-configmap.yaml`
- `deploy/overlays/eks/neko-chromium-configmap.yaml`
- `deploy/overlays/eks/neko-hardening-patch-extra.yaml`
- `deploy/overlays/eks/neko-hardening-patch.yaml`
- `deploy/overlays/eks/neko-eks-patch.yaml`
- `deploy/overlays/eks/broker-service-patch.yaml`
- `deploy/overlays/eks/turn-service-patch.yaml`
- `deploy/overlays/eks/coturn-eks-patch.yaml`
- `docs/eks-deploy.md`
