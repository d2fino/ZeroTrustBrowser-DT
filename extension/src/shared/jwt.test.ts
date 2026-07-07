import { describe, it, expect, beforeEach, vi } from "vitest";
import { getOrRefreshToken } from "./jwt";

describe("getOrRefreshToken", () => {
  beforeEach(() => {
    const sessionData: Record<string, unknown> = {};
    (globalThis as any).chrome = {
      storage: {
        session: {
          get(keys: string[], cb: (items: Record<string, unknown>) => void) {
            const result: Record<string, unknown> = {};
            for (const k of keys) result[k] = sessionData[k];
            cb(result);
          },
          set(items: Record<string, unknown>, cb: () => void) {
            Object.assign(sessionData, items);
            cb();
          },
        },
      },
    };
    (globalThis as any).fetch = vi.fn(async () => ({
      ok: true,
      json: async () => ({ token: "fresh-token" }),
    }));
  });

  it("fetches and caches a token when none is stored", async () => {
    const token = await getOrRefreshToken("http://broker.local", "user-123");
    expect(token).toBe("fresh-token");
    expect(fetch).toHaveBeenCalledWith(
      "http://broker.local/auth/login",
      expect.objectContaining({ method: "POST" })
    );
  });

  it("reuses a cached token without calling fetch again", async () => {
    await getOrRefreshToken("http://broker.local", "user-123");
    (fetch as any).mockClear();
    const token = await getOrRefreshToken("http://broker.local", "user-123");
    expect(token).toBe("fresh-token");
    expect(fetch).not.toHaveBeenCalled();
  });
});
