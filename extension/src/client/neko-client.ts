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
        this.transport.send(
          JSON.stringify({ event: "control/move", payload: { x: event.x, y: event.y } })
        );
        return;
      case "buttonpress":
        this.transport.send(
          JSON.stringify({ event: "control/buttonpress", payload: { code: event.code } })
        );
        return;
      case "keypress":
        this.transport.send(
          JSON.stringify({ event: "control/keypress", payload: { keysym: event.keysym } })
        );
        return;
    }
  }
}
