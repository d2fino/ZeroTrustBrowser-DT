// extension/src/background/rules.test.ts
import { describe, it, expect, beforeEach } from "vitest";
import { buildRedirectRule } from "./rules";

describe("buildRedirectRule", () => {
  beforeEach(() => {
    (globalThis as any).chrome = {
      runtime: {
        getURL: (path: string) => `chrome-extension://test-extension-id/${path}`,
      },
    };
  });

  it("builds a DNR rule that redirects the matched domain to client.html with the target URL preserved", () => {
    const rule = buildRedirectRule("risky.example.com", 1);

    expect(rule.id).toBe(1);
    expect(rule.action.type).toBe("redirect");
    expect(rule.condition.regexFilter).toBe(
      "^https?://([a-z0-9-]+\\.)*risky\\.example\\.com/"
    );
    expect(rule.action.redirect?.regexSubstitution).toBe(
      "chrome-extension://test-extension-id/client.html?target=\\0"
    );
    expect(rule.condition.resourceTypes).toEqual(["main_frame"]);
  });

  it("escapes regex-special characters in the domain", () => {
    const rule = buildRedirectRule("a.b-c.example.com", 2);
    expect(rule.condition.regexFilter).toBe(
      "^https?://([a-z0-9-]+\\.)*a\\.b-c\\.example\\.com/"
    );
  });
});
