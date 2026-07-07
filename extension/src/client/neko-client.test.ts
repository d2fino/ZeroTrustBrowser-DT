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

  it("forwards a keypress as a control/keypress message", () => {
    client.sendInput({ type: "keypress", keysym: 65 });
    const sent = JSON.parse(sentMessages[0]);
    expect(sent).toEqual({ event: "control/keypress", payload: { keysym: 65 } });
  });

  it("ignores unknown event types without throwing", async () => {
    await expect(
      client.handleMessage(JSON.stringify({ event: "system/unknown", payload: {} }))
    ).resolves.not.toThrow();
  });

  it("sends signal/request on receiving system/init, per docs/neko-protocol.md", async () => {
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

    expect(sentMessages).toHaveLength(1);
    const sent = JSON.parse(sentMessages[0]);
    expect(sent).toEqual({
      event: "signal/request",
      payload: { video: {}, audio: {}, auto: true },
    });
  });
});
