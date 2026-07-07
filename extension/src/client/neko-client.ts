type InputEvent =
  | { type: "move"; x: number; y: number }
  | { type: "buttonpress"; code: number }
  | { type: "keypress"; keysym: number };

interface Transport {
  send(message: string): void;
}

interface NekoMessage {
  event: string;
  payload: Record<string, unknown>;
}

// Implements the client side of the neko WebRTC signaling protocol as
// verified in docs/neko-protocol.md against ghcr.io/m1k1o/neko/chromium.
export class NekoClient {
  private pc: RTCPeerConnection | null = null;
  private videoEl: HTMLVideoElement | null = null;
  // Last-known pointer position, tracked from `move` input events so
  // buttonpress/keypress can embed ControlPos (x,y) per docs/neko-protocol.md.
  private lastX = 0;
  private lastY = 0;

  constructor(private transport: Transport) {}

  attachVideo(el: HTMLVideoElement): void {
    this.videoEl = el;
  }

  async handleMessage(raw: string): Promise<void> {
    const msg = JSON.parse(raw) as NekoMessage;

    switch (msg.event) {
      case "system/init":
        // Per docs/neko-protocol.md (Task 3, verified live against the real
        // neko server): signal/provide (the SDP offer) is never pushed
        // automatically. The client must actively request it by sending
        // signal/request once connected — system/init is the first event
        // the server sends unconditionally on connect, making it a natural
        // trigger point.
        this.transport.send(
          JSON.stringify({
            event: "signal/request",
            payload: { video: {}, audio: {}, auto: true },
          })
        );
        // The server has settings.implicit_hosting: false, so a client must
        // send control/request (no payload) once to become the control host
        // before any control/* input event (move/buttonpress/keypress) has
        // any effect. Send it alongside signal/request, on the same trigger.
        this.transport.send(JSON.stringify({ event: "control/request" }));
        return;
      case "signal/provide":
        await this.handleOffer(msg.payload as { sdp: string; iceservers: RTCIceServer[] });
        return;
      case "signal/candidate":
        if (this.pc) {
          await this.pc.addIceCandidate(msg.payload as RTCIceCandidateInit);
        }
        return;
      default:
        return; // unrecognized events are ignored, not fatal
    }
  }

  private async handleOffer(payload: { sdp: string; iceservers: RTCIceServer[] }): Promise<void> {
    this.pc = new RTCPeerConnection({ iceServers: payload.iceservers ?? [] });

    this.pc.ontrack = (ev) => {
      if (this.videoEl && ev.streams[0]) {
        this.videoEl.srcObject = ev.streams[0];
      }
    };

    this.pc.onicecandidate = (ev) => {
      if (ev.candidate) {
        this.transport.send(
          JSON.stringify({ event: "signal/candidate", payload: ev.candidate })
        );
      }
    };

    await this.pc.setRemoteDescription({ type: "offer", sdp: payload.sdp } as RTCSessionDescriptionInit);
    const answer = await this.pc.createAnswer();
    await this.pc.setLocalDescription(answer);

    this.transport.send(
      JSON.stringify({ event: "signal/answer", payload: { sdp: answer.sdp } })
    );
  }

  sendInput(event: InputEvent): void {
    switch (event.type) {
      case "move":
        this.lastX = event.x;
        this.lastY = event.y;
        this.transport.send(
          JSON.stringify({ event: "control/move", payload: { x: event.x, y: event.y } })
        );
        return;
      case "buttonpress":
        // control/buttonpress requires ControlPos (x,y) embedded in the
        // payload alongside the button code — use the last-known pointer
        // position tracked from `move` events (defaults to 0,0).
        this.transport.send(
          JSON.stringify({
            event: "control/buttonpress",
            payload: { x: this.lastX, y: this.lastY, code: event.code },
          })
        );
        return;
      case "keypress":
        // control/keypress likewise requires ControlPos (x,y) alongside keysym.
        this.transport.send(
          JSON.stringify({
            event: "control/keypress",
            payload: { x: this.lastX, y: this.lastY, keysym: event.keysym },
          })
        );
        return;
    }
  }
}
