// extension/src/background/rules.test.ts
import { describe, it, expect } from "vitest";
import { buildRedirectRule } from "./rules";

describe("buildRedirectRule", () => {
  it("builds a DNR rule that redirects the matched domain to client.html with the target URL preserved", () => {
    const rule = buildRedirectRule("risky.example.com", 1);

    expect(rule.id).toBe(1);
    expect(rule.action.type).toBe("redirect");
    expect(rule.condition.regexFilter).toBe(
      "^https?://([a-z0-9-]+\\.)*risky\\.example\\.com/"
    );
    expect(rule.action.redirect?.regexSubstitution).toBe(
      "/client.html?target=\\0"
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
