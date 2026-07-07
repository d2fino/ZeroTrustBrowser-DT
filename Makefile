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

.PHONY: deploy-neko-single neko-forward

deploy-neko-single:
	docker pull ghcr.io/m1k1o/neko/chromium:latest
	kind load docker-image ghcr.io/m1k1o/neko/chromium:latest --name $(CLUSTER_NAME)
	kubectl -n $(NAMESPACE) apply -f deploy/base/neko-credentials-secret.yaml
	kubectl -n $(NAMESPACE) apply -f deploy/base/neko-pod.yaml
	kubectl -n $(NAMESPACE) wait --for=condition=Ready pod/neko-single --timeout=120s

neko-forward:
	kubectl -n $(NAMESPACE) port-forward pod/neko-single 8080:8080

.PHONY: build-broker-image deploy-base

build-broker-image:
	docker build -t zerotrust-rbi/broker:dev broker/
	kind load docker-image zerotrust-rbi/broker:dev --name $(CLUSTER_NAME)

deploy-base: build-broker-image
	docker pull ghcr.io/m1k1o/neko/chromium:latest
	kind load docker-image ghcr.io/m1k1o/neko/chromium:latest --name $(CLUSTER_NAME)
	kubectl apply -k deploy/base/
	kubectl -n $(NAMESPACE) rollout status deployment/broker --timeout=120s
	kubectl -n $(NAMESPACE) rollout status deployment/neko-warm-pool --timeout=120s
