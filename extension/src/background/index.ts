// extension/src/background/index.ts
import { syncRulesFromPolicy } from "./rules";

chrome.runtime.onInstalled.addListener(() => {
  void syncRulesFromPolicy();
});

chrome.storage.onChanged.addListener((changes, area) => {
  if (area === "sync" && "isolationPolicy" in changes) {
    void syncRulesFromPolicy();
  }
});
