import { describe, it, expect, vi, beforeEach } from "vitest";
import { NekoClient } from "./neko-client";

class FakeRTCPeerConnection {
  remoteDescription: unknown = null;
  localDescription: unknown = null;
  ontrack: ((ev: any) => void) | null = null;
  onicecandidate: ((ev: any) => void) | null = null;

  async setRemoteDescription(desc: unknown) {
    this.remoteDescription = desc;
  }
  async createAnswer() {
    return { type: "answer", sdp: "fake-answer-sdp" };
  }
  async setLocalDescription(desc: unknown) {
    this.localDescription = desc;
  }
  addIceCandidate = vi.fn();
}

describe("NekoClient", () => {
  let sentMessages: string[];
  let client: NekoClient;

  beforeEach(() => {
    sentMessages = [];
    (globalThis as any).RTCPeerConnection = FakeRTCPeerConnection;
    client = new NekoClient({
      send: (msg: string) => sentMessages.push(msg),
    });
  });

  it("answers a signal/provide offer with signal/answer", async () => {
    await client.handleMessage(
      JSON.stringify({
        event: "signal/provide",
        payload: { sdp: "fake-offer-sdp", iceservers: [], video: {}, audio: {} },
      })
    );

    expect(sentMessages).toHaveLength(1);
    const sent = JSON.parse(sentMessages[0]);
    expect(sent.event).toBe("signal/answer");
    expect(sent.payload.sdp).toBe("fake-answer-sdp");
  });

  it("forwards a mouse move as a control/move message", () => {
    client.sendInput({ type: "move", x: 12, y: 34 });
    expect(sentMessages).toHaveLength(1);
    const sent = JSON.parse(sentMessages[0]);
    expect(sent).toEqual({ event: "control/move", payload: { x: 12, y: 34 } });
  });

  it("forwards a buttonpress as a control/buttonpress message with the last-known pointer position (ControlPos)", () => {
    // Per docs/neko-protocol.md: control/buttonpress requires ControlPos
    // (x,y) embedded in the payload alongside the button code. The client
    // tracks the last pointer position from `move` events and includes it.
    client.sendInput({ type: "move", x: 12, y: 34 });
    client.sendInput({ type: "buttonpress", code: 1 });
    expect(sentMessages).toHaveLength(2);
    const sent = JSON.parse(sentMessages[1]);
    expect(sent).toEqual({
      event: "control/buttonpress",
      payload: { x: 12, y: 34, code: 1 },
    });
  });

  it("forwards a keypress as a control/keypress message with the last-known pointer position (ControlPos)", () => {
    // Per docs/neko-protocol.md: control/keypress requires ControlPos (x,y)
    // embedded in the payload alongside the keysym.
    client.sendInput({ type: "move", x: 12, y: 34 });
    client.sendInput({ type: "keypress", keysym: 65 });
    expect(sentMessages).toHaveLength(2);
    const sent = JSON.parse(sentMessages[1]);
    expect(sent).toEqual({
      event: "control/keypress",
      payload: { x: 12, y: 34, keysym: 65 },
    });
  });

  it("defaults the pointer position to (0,0) for buttonpress/keypress before any move", () => {
    client.sendInput({ type: "buttonpress", code: 1 });
    const sentButton = JSON.parse(sentMessages[0]);
    expect(sentButton).toEqual({
      event: "control/buttonpress",
      payload: { x: 0, y: 0, code: 1 },
    });

    client.sendInput({ type: "keypress", keysym: 65 });
    const sentKey = JSON.parse(sentMessages[1]);
    expect(sentKey).toEqual({
      event: "control/keypress",
      payload: { x: 0, y: 0, keysym: 65 },
    });
  });

  it("ignores unknown event types without throwing", async () => {
    await expect(
      client.handleMessage(JSON.stringify({ event: "system/unknown", payload: {} }))
    ).resolves.not.toThrow();
  });

  it("sends signal/request AND control/request on receiving system/init, per docs/neko-protocol.md", async () => {
    // The server has implicit_hosting: false, so a client must send
    // control/request (no payload) once to become the control host before
    // any control/* input event has effect. This must happen alongside the
    // existing signal/request, both triggered off system/init.
    await client.handleMessage(
      JSON.stringify({
        event: "system/init",
        payload: {
          session_id: "abc123",
          control_host: { id: "", has_host: false },
          screen_size: { width: 1920, height: 1080, rate: 30 },
        },
      })
    );

    expect(sentMessages).toHaveLength(2);
    const parsed = sentMessages.map((m) => JSON.parse(m));

    expect(parsed).toContainEqual({
      event: "signal/request",
      payload: { video: {}, audio: {}, auto: true },
    });
    expect(parsed).toContainEqual({ event: "control/request" });
  });
});
