# Manual smoke test: extension load + intercept + stream

Prerequisites: `make kind-up && make deploy-kind` running, `make build-extension` succeeded.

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
