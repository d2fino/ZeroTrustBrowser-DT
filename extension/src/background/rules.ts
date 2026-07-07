// extension/src/background/rules.ts
import { getPolicy } from "../shared/policy";

function escapeRegex(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

export function buildRedirectRule(
  domain: string,
  ruleId: number
): chrome.declarativeNetRequest.Rule {
  const escaped = escapeRegex(domain);
  const clientUrl = chrome.runtime.getURL("client.html");
  return {
    id: ruleId,
    priority: 1,
    action: {
      type: "redirect" as chrome.declarativeNetRequest.RuleActionType,
      redirect: { regexSubstitution: `${clientUrl}?target=\\0` },
    },
    condition: {
      regexFilter: `^https?://([a-z0-9-]+\\.)*${escaped}/`,
      resourceTypes: ["main_frame" as chrome.declarativeNetRequest.ResourceType],
    },
  };
}

// Dynamic rule IDs must be stable across syncs so we can remove exactly the
// ones we previously added without touching rules from any other source.
const RULE_ID_BASE = 1000;

export async function syncRulesFromPolicy(): Promise<void> {
  const policy = await getPolicy();
  const existing = await chrome.declarativeNetRequest.getDynamicRules();
  const ourRuleIds = existing
    .filter((r) => r.id >= RULE_ID_BASE)
    .map((r) => r.id);

  const newRules = policy.domains.map((domain, index) =>
    buildRedirectRule(domain, RULE_ID_BASE + index)
  );

  await chrome.declarativeNetRequest.updateDynamicRules({
    removeRuleIds: ourRuleIds,
    addRules: newRules,
  });
}
