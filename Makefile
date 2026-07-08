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

.PHONY: build-broker-image deploy-kind deploy-prod

build-broker-image:
	docker build -t zerotrust-rbi/broker:dev broker/
	kind load docker-image zerotrust-rbi/broker:dev --name $(CLUSTER_NAME)

deploy-kind: build-broker-image
	docker pull ghcr.io/m1k1o/neko/chromium:latest
	kind load docker-image ghcr.io/m1k1o/neko/chromium:latest --name $(CLUSTER_NAME)
	kubectl apply -k deploy/overlays/kind/
	kubectl -n $(NAMESPACE) rollout status deployment/broker --timeout=120s
	kubectl -n $(NAMESPACE) rollout status deployment/neko-warm-pool --timeout=120s

deploy-prod: build-broker-image
	docker pull ghcr.io/m1k1o/neko/chromium:latest
	kind load docker-image ghcr.io/m1k1o/neko/chromium:latest --name $(CLUSTER_NAME)
	kubectl apply -k deploy/overlays/prod/
	kubectl -n $(NAMESPACE) rollout status deployment/broker --timeout=120s
	kubectl -n $(NAMESPACE) rollout status deployment/neko-warm-pool --timeout=180s

# Ubuntu VM quickstart (see docs/ubuntu-vm-quickstart.md). Run on the VM,
# after `make kind-up KIND_CONFIG=deploy/kind-config-vm.yaml` and after
# replacing VM_PUBLIC_IP_PLACEHOLDER in
# deploy/overlays/vm/neko-vm-media-patch.yaml with the VM's real IP.
.PHONY: deploy-vm

deploy-vm: build-broker-image
	docker pull ghcr.io/m1k1o/neko/chromium:latest
	kind load docker-image ghcr.io/m1k1o/neko/chromium:latest --name $(CLUSTER_NAME)
	kubectl apply -k deploy/overlays/vm/
	kubectl -n $(NAMESPACE) rollout status deployment/broker --timeout=120s
	kubectl -n $(NAMESPACE) rollout status deployment/neko-warm-pool --timeout=180s

# smoke assumes `make deploy-kind` has already been run against a local kind cluster.
.PHONY: smoke

smoke:
	chmod +x scripts/smoke.sh
	./scripts/smoke.sh

.PHONY: build-extension

build-extension:
	cd extension && npm install && npm run build

# --- EKS deploy targets -----------------------------------------------------
# These assume: (1) an EKS cluster already exists and your kubectl context
# already points at it (this Makefile never runs `aws`/`eksctl` cluster-admin
# commands), and (2) an ECR repository already exists for the broker image.
# See docs/eks-deploy.md for the full ordered runbook.

# Placeholder defaults -- override on the command line, e.g.:
#   make push-broker-ecr ECR_REPO=123456789012.dkr.ecr.us-east-1.amazonaws.com/zerotrust-rbi-broker AWS_REGION=us-east-1
ECR_REPO ?= <ACCOUNT>.dkr.ecr.<REGION>.amazonaws.com/zerotrust-rbi-broker
TAG ?= latest
AWS_REGION ?= us-east-1

.PHONY: push-broker-ecr deploy-eks

push-broker-ecr:
	aws ecr get-login-password --region $(AWS_REGION) | docker login --username AWS --password-stdin "$$(echo '$(ECR_REPO)' | cut -d/ -f1)"
	docker build -t $(ECR_REPO):$(TAG) broker/
	docker push $(ECR_REPO):$(TAG)

# Applies deploy/overlays/eks/. Assumes: kubectl context already points at
# the target EKS cluster, and the broker image has been set in the overlay
# (via `kustomize edit set image` -- see docs/eks-deploy.md Step 1). Does NOT
# build/push the image itself -- run push-broker-ecr first.
deploy-eks:
	kubectl apply -k deploy/overlays/eks/
	kubectl -n $(NAMESPACE) rollout status deployment/broker --timeout=120s
	kubectl -n $(NAMESPACE) rollout status deployment/coturn --timeout=120s
	kubectl -n $(NAMESPACE) rollout status deployment/neko-warm-pool --timeout=180s
