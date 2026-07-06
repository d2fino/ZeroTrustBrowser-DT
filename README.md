# Zero-Trust Remote Browser Isolation (RBI)

A zero-trust Remote Browser Isolation system with a Go broker and Chrome extension.

## Architecture

- `/broker` — Go broker server
- `/extension` — Chrome extension
- `/deploy` — Kubernetes manifests

## Getting Started

### Local Cluster Setup

```bash
make kind-up      # Create local kind cluster
make kind-status  # Check cluster status
make kind-down    # Clean up cluster
```

## Development

(Coming soon)
