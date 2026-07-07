import { describe, it, expect, beforeEach, vi } from "vitest";
import { getPolicy, setPolicy, matchesPolicy } from "./policy";

describe("matchesPolicy", () => {
  it("matches an exact domain", () => {
    expect(matchesPolicy("risky.example.com", ["risky.example.com"])).toBe(true);
  });

  it("matches a subdomain of a listed domain", () => {
    expect(matchesPolicy("sub.risky.example.com", ["risky.example.com"])).toBe(true);
  });

  it("does not match an unrelated domain", () => {
    expect(matchesPolicy("safe.example.com", ["risky.example.com"])).toBe(false);
  });

  it("does not match a domain that merely shares a suffix string", () => {
    expect(matchesPolicy("notrisky.example.com.evil.test", ["risky.example.com"])).toBe(false);
  });
});

describe("getPolicy/setPolicy", () => {
  beforeEach(() => {
    (globalThis as any).chrome = {
      storage: {
        sync: {
          data: {} as Record<string, unknown>,
          get(keys: string[], cb: (items: Record<string, unknown>) => void) {
            const result: Record<string, unknown> = {};
            for (const k of keys) result[k] = this.data[k];
            cb(result);
          },
          set(items: Record<string, unknown>, cb: () => void) {
            Object.assign(this.data, items);
            cb();
          },
        },
      },
    };
  });

  it("returns an empty domain list by default", async () => {
    const policy = await getPolicy();
    expect(policy.domains).toEqual([]);
  });

  it("round-trips a saved policy", async () => {
    await setPolicy(["risky.example.com"]);
    const policy = await getPolicy();
    expect(policy.domains).toEqual(["risky.example.com"]);
  });
});
