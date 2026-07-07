const STORAGE_KEY = "sessionJWT";

interface StoredToken {
  token: string;
}

export async function getOrRefreshToken(
  brokerBaseURL: string,
  subject: string
): Promise<string> {
  const cached = await new Promise<StoredToken | undefined>((resolve) => {
    chrome.storage.session.get([STORAGE_KEY], (items) => {
      resolve(items[STORAGE_KEY] as StoredToken | undefined);
    });
  });

  if (cached?.token) {
    return cached.token;
  }

  const resp = await fetch(`${brokerBaseURL}/auth/login`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ subject }),
  });
  if (!resp.ok) {
    throw new Error(`login failed with status ${resp.status}`);
  }
  const body = (await resp.json()) as { token: string };

  await new Promise<void>((resolve) => {
    chrome.storage.session.set({ [STORAGE_KEY]: { token: body.token } }, resolve);
  });

  return body.token;
}

export async function clearToken(): Promise<void> {
  await new Promise<void>((resolve) => {
    chrome.storage.session.remove([STORAGE_KEY], resolve);
  });
}
