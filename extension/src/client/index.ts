import { getOrRefreshToken, clearToken } from "../shared/jwt";
import { NekoClient } from "./neko-client";

// Baked in at build time by esbuild's `define` (see esbuild.config.mjs) from
// the BROKER_BASE_URL env var, e.g. `BROKER_BASE_URL=https://broker.example.test
// npm run build`. Defaults to http://localhost:8090 when unset, matching the
// kind quickstart (kubectl port-forward svc/broker 8090:8090).
declare const __BROKER_BASE_URL__: string;
const BROKER_BASE_URL = __BROKER_BASE_URL__;

async function createSession(token: string, target: string): Promise<Response> {
  return fetch(`${BROKER_BASE_URL}/sessions`, {
    method: "POST",
    headers: {
      Authorization: `Bearer ${token}`,
      "Content-Type": "application/json",
    },
    body: JSON.stringify({ target }),
  });
}

async function main() {
  const params = new URLSearchParams(window.location.search);
  const target = params.get("target") ?? "about:blank";

  document.body.innerHTML = `
    <p>Isolating: ${target}</p>
    <video id="remote-video" autoplay playsinline></video>
  `;
  const videoEl = document.getElementById("remote-video") as HTMLVideoElement;

  const token = await getOrRefreshToken(BROKER_BASE_URL, "extension-user");

  let sessionResp = await createSession(token, target);
  if (sessionResp.status === 401) {
    // The cached token may have expired since it was last used; clear it and
    // retry once with a freshly issued token before giving up.
    await clearToken();
    const freshToken = await getOrRefreshToken(BROKER_BASE_URL, "extension-user");
    sessionResp = await createSession(freshToken, target);
  }
  if (!sessionResp.ok) {
    document.body.innerHTML = `<p>Failed to start isolated session (status ${sessionResp.status}).</p>`;
    return;
  }
  const session = (await sessionResp.json()) as { id: string; wsPath: string; expiresAt: string };

  // Browsers can't set an Authorization header on a WebSocket handshake, so the
  // signaling JWT is passed as a query parameter (the broker's WSMiddleware
  // reads it from there).
  const wsToken = await getOrRefreshToken(BROKER_BASE_URL, "extension-user");
  const wsURL =
    BROKER_BASE_URL.replace(/^http/, "ws") +
    session.wsPath +
    "?token=" +
    encodeURIComponent(wsToken);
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
