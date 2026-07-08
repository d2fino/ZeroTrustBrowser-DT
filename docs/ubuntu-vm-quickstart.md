# Ubuntu 22.04 VM quickstart

This is a runbook for running the RBI backend (broker + neko warm pool +
forward-proxy) in a local `kind` cluster on a **native-Linux Ubuntu 22.04
VM**, with **Chrome + the extension running on a separate Mac** pointed at
the VM's IP. It gets you to the same working state as the
[kind quickstart](../README.md#quickstart-local-dev-via-kind) and
[live demo](../README.md#running-the-live-demo) — including WebRTC video —
but split across two machines instead of one.

**Why this is the easiest path, and simpler than the Mac's coturn setup:**
on the Mac, `kind`'s cluster runs inside Docker Desktop's Linux VM, whose
userspace networking does not carry WebRTC media reliably over UDP (its NAT
doesn't preserve the symmetric mapping ICE needs), which is why the Mac
setup needs a coturn TURN relay reached over **TCP** (see
`deploy/base/coturn.yaml` and the README's
[Limitations](../README.md#limitations--known-follow-ups)). An Ubuntu VM is
**native Linux**: real Docker bridge networking, real working UDP NAT
traversal, and kind's `extraPortMappings` forward UDP correctly end-to-end.
That means neko can stream WebRTC media directly over a single UDP port
(`NEKO_WEBRTC_UDPMUX` + `NEKO_NAT1TO1`) with no TURN relay, no dynamic
relay-port range, and no TCP fallback — the simplest media path this repo
supports.

**Scope of this pass: "prove it works."** Same caveats as the kind and EKS
paths: stub OIDC authenticator, committed dev secrets, plaintext HTTP/WS.
See [Caveats](#caveats) below and the README's
[Limitations & known follow-ups](../README.md#limitations--known-follow-ups)
for what's still required before trusting this with real traffic.

**All commands below are for you to run on your own VM and Mac.** Nothing
in this repository or its Makefile touches a VM or cloud account
automatically — this doc was written and validated without access to a live
Ubuntu VM; only local rendering/build/test checks back it (see the bottom of
this doc).

---

## Topology

```
   Mac (Chrome + extension)  ---- LAN/VPN/internet ---->  Ubuntu 22.04 VM
                                                            |
                                                       kind cluster
                                                       (broker, neko
                                                        warm pool,
                                                        forward-proxy)
```

- The VM runs the entire Kubernetes backend.
- The Mac runs only Chrome with the unpacked extension loaded, built to
  point at the VM's IP.
- The broker's REST/WSS API is reached at `http://<VM_IP>:8090`.
- WebRTC media is reached directly at `<VM_IP>:59000/UDP` (no TURN relay).

---

## On the VM — prerequisites

Ubuntu 22.04, with a user that has `sudo`:

```bash
# Docker Engine (not Docker Desktop -- this is bare Docker on Linux, which is
# exactly what gives us real bridge networking + working UDP)
curl -fsSL https://get.docker.com | sudo sh
sudo usermod -aG docker "$USER"
newgrp docker   # or log out/in

# kind
[ "$(uname -m)" = x86_64 ] && KIND_ARCH=amd64 || KIND_ARCH=arm64
curl -Lo ./kind "https://kind.sigs.k8s.io/dl/v0.23.0/kind-linux-${KIND_ARCH}"
chmod +x ./kind && sudo mv ./kind /usr/local/bin/kind

# kubectl
curl -LO "https://dl.k8s.io/release/$(curl -L -s https://dl.k8s.io/release/stable.txt)/bin/linux/${KIND_ARCH}/kubectl"
chmod +x ./kubectl && sudo mv ./kubectl /usr/local/bin/kubectl

# Go 1.26+
curl -LO "https://go.dev/dl/go1.26.4.linux-${KIND_ARCH}.tar.gz"
sudo rm -rf /usr/local/go && sudo tar -C /usr/local -xzf "go1.26.4.linux-${KIND_ARCH}.tar.gz"
echo 'export PATH=$PATH:/usr/local/go/bin' >> ~/.bashrc && source ~/.bashrc

# Node 20+
curl -fsSL https://deb.nodesource.com/setup_20.x | sudo -E bash -
sudo apt-get install -y nodejs

# make + git
sudo apt-get update && sudo apt-get install -y make git

# Clone the repo
git clone <this-repo-url> zerotrustbrowser
cd zerotrustbrowser
```

---

## On the VM — bring up the cluster and deploy

```bash
# 1. Create the kind cluster with the VM's host-port mappings (broker + UDP
#    media). This is the only kind-config difference from the Mac path.
make kind-up KIND_CONFIG=deploy/kind-config-vm.yaml

# 2. Find the VM's IP that the Mac will use to reach it -- its LAN IP if the
#    Mac is on the same network/VPN, or its public IP if reaching it over
#    the internet (with firewall/security-group rules opened, see below).
ip -4 addr show scope global | grep inet   # or: curl -4 ifconfig.me for a public IP
```

Set `nat1to1` to that address before deploying — two ways, pick one:

```bash
# Option A: edit the overlay file before applying (no rollout needed after)
sed -i "s/VM_PUBLIC_IP_PLACEHOLDER/<VM_IP>/" \
  deploy/overlays/vm/neko-vm-media-patch.yaml

kubectl apply -k deploy/overlays/vm/
```

```bash
# Option B: apply with the placeholder still in place, then fix it live.
# NOTE: `kubectl set env` on a Deployment triggers a rollout, so the warm
# pool's pods restart with the corrected NEKO_NAT1TO1 value -- expect a
# ~10-30s gap before the warm pool is Ready again.
kubectl apply -k deploy/overlays/vm/
kubectl -n zerotrust-rbi set env deployment/neko-warm-pool NEKO_NAT1TO1=<VM_IP>
```

Either way, build/load the broker image and wait for rollouts (or just use
the Makefile target, which does the image build/load + apply + rollout wait
in one step — run it *after* Option A's `sed`, or run Option B's `set env`
afterward):

```bash
make deploy-vm
kubectl -n zerotrust-rbi rollout status deployment/neko-warm-pool --timeout=180s
```

`make deploy-vm` builds the broker image and `kind load`s it, and also
`docker pull`s + `kind load`s the neko image from `ghcr.io` — on the VM,
real (non-Docker-Desktop) internet access means these pulls just work, no
special proxy config needed.

---

## Firewall — open the two ports to the Mac

The Mac needs to reach the VM on TCP 8090 (broker) and UDP 59000 (media).
Scope these to the Mac's IP where possible, not `0.0.0.0/0`.

**ufw (VM's local firewall):**

```bash
sudo ufw allow from <MAC_IP> to any port 8090 proto tcp
sudo ufw allow from <MAC_IP> to any port 59000 proto udp
```

**Cloud security group (if the VM is a cloud instance)**, e.g. AWS:

```bash
aws ec2 authorize-security-group-ingress --group-id <SG_ID> \
  --protocol tcp --port 8090 --cidr <MAC_IP>/32
aws ec2 authorize-security-group-ingress --group-id <SG_ID> \
  --protocol udp --port 59000 --cidr <MAC_IP>/32
```

---

## On the Mac — build and load the extension

From a checkout of this repo on the Mac (or `scp` the built `extension/dist/`
from the VM — the build only needs Node, not the Go toolchain or a cluster):

```bash
cd extension
BROKER_BASE_URL=http://<VM_IP>:8090 npm install && \
  BROKER_BASE_URL=http://<VM_IP>:8090 npm run build
```

(equivalently, from the repo root: `BROKER_BASE_URL=http://<VM_IP>:8090 make build-extension`)

This bakes `http://<VM_IP>:8090` into `extension/dist/client.js` at build
time (`extension/esbuild.config.mjs`'s `define`, consumed via
`declare const __BROKER_BASE_URL__` in `extension/src/client/index.ts`).
The client then derives the WebSocket signaling URL from the same base
(`ws://<VM_IP>:8090/...`); WebRTC media negotiates separately to
`<VM_IP>:59000/UDP` via the `NEKO_NAT1TO1` host candidate.

Then in Chrome:

1. Open `chrome://extensions`, enable **Developer mode**, click **Load
   unpacked**.
2. Select `extension/dist/`.
3. Open the extension's **options** page, add a policy domain (e.g.
   `bbc.co.uk`), Save.
4. Navigate to `http://bbc.co.uk` (or your chosen domain).

---

## Verify

**On the VM, via `kubectl`:**

```bash
# A session was created and a warm pod claimed
kubectl -n zerotrust-rbi get pods -l pool=claimed

# WebRTC actually connected inside the claimed pod
kubectl -n zerotrust-rbi logs <claimed-pod-name> -c neko | grep -i "webrtc connected"
# expect: ... set webrtc connected=true ...
```

**On the Mac, visually:** the tab redirects to the isolated client page, and
the remote page (e.g. the live BBC homepage) renders inside the `<video>`
element — mouse/keyboard forwarded to it work.

---

## Caveats

- **kind's default CNI (`kindnet`) does not enforce `NetworkPolicy`.**
  `deploy/base/networkpolicy-neko.yaml` (neko's egress isolation — deny
  cluster-internal services, deny pod-to-pod traffic between sessions, deny
  everything except DNS + the forward-proxy) is a **silent no-op** on a
  plain `kind` cluster, on the VM exactly as on the Mac. `kubectl apply`
  succeeds either way with no warning. To get real enforcement, install
  Calico in the VM's kind cluster:

  ```bash
  kubectl apply -f https://raw.githubusercontent.com/projectcalico/calico/v3.28.0/manifests/calico.yaml
  ```

  (This repo's NetworkPolicy was verified live against a Calico-enabled
  cluster with positive/negative controls — see the README's
  [Limitations](../README.md#limitations--known-follow-ups) — but that
  verification, and installing Calico, is on you for this VM setup too.)

- **This is a "prove it works" pass, not production-hardened.** Plaintext
  `http`/`ws` (no TLS), the stub OIDC authenticator, and committed dev
  secrets (`dev-signing-key-REPLACE-IN-PROD`, neko's `changeme-*`
  passwords) are all unchanged from the kind path. See
  [`docs/eks-deploy.md`'s Security follow-ups](eks-deploy.md#security-follow-ups-before-real-use)
  and the README's Limitations section for what's required before real use.

- **Single active session at a time.** The `neko-media` NodePort Service
  (`deploy/overlays/vm/neko-media-service.yaml`) selects pods by
  `app: neko, pool: claimed` — there's exactly one claimed pod's media
  reachable through it at a time, the same practical constraint as the kind
  quickstart (there, it's a `kubectl port-forward` carrying one local
  listener; here, it's the NodePort's single-pod selector).

---

## What was validated, and what wasn't

This doc and the accompanying manifests were produced and checked entirely
from a Mac, with **no access to an actual Ubuntu VM**. What was verified
locally:

- `kubectl kustomize deploy/overlays/vm/` renders valid YAML.
- `kubectl kustomize` still renders cleanly for the `kind`, `eks`, and
  `prod` overlays (no regression).
- `go test ./...` (broker) and the extension's `tsc`/`vitest`/build all
  pass unchanged.

**Not verified:** actually running any of this on a live Ubuntu VM —
`kind-up`/`deploy-vm` succeeding, the firewall rules, WebRTC actually
connecting over the direct UDP path, or the extension reaching the broker
across two machines. Treat the first live run as the real test of this
runbook, and expect to iterate on it (in particular, the direct-UDP ICE
candidate path is new territory for this repo — the Mac path exists
precisely because a naive direct-UDP attempt failed there).
