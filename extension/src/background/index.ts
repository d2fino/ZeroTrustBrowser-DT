// extension/src/background/index.ts
import { syncRulesFromPolicy } from "./rules";
import { getPolicy, matchesPolicy } from "../shared/policy";

chrome.runtime.onInstalled.addListener(() => {
  void syncRulesFromPolicy();
});

chrome.storage.onChanged.addListener((changes, area) => {
  if (area === "sync" && "isolationPolicy" in changes) {
    void syncRulesFromPolicy();
  }
});

chrome.webNavigation.onBeforeNavigate.addListener(async (details) => {
  if (details.frameId !== 0) return; // main frame only

  const url = new URL(details.url);
  const policy = await getPolicy();
  if (matchesPolicy(url.hostname, policy.domains)) {
    console.info(`[rbi-audit] isolating navigation to ${url.hostname} (tab ${details.tabId})`);
  }
});
