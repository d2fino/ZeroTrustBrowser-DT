export interface Policy {
  domains: string[];
}

const STORAGE_KEY = "isolationPolicy";

export function getPolicy(): Promise<Policy> {
  return new Promise((resolve) => {
    chrome.storage.sync.get([STORAGE_KEY], (items) => {
      const stored = items[STORAGE_KEY] as Policy | undefined;
      resolve(stored ?? { domains: [] });
    });
  });
}

export function setPolicy(domains: string[]): Promise<void> {
  return new Promise((resolve) => {
    chrome.storage.sync.set({ [STORAGE_KEY]: { domains } }, () => resolve());
  });
}

export function matchesPolicy(hostname: string, domains: string[]): boolean {
  return domains.some(
    (domain) => hostname === domain || hostname.endsWith(`.${domain}`)
  );
}
