// Client-side auth helpers. The merchant's sk_test_ key is stored in
// sessionStorage (never localStorage, never logged). Keys never leave the
// browser except in the Authorization header to the Paywave API.

const API_KEY_KEY = "paywave_api_key";
const API_BASE_KEY = "paywave_api_base";

export function getApiKey(): string | null {
  if (typeof window === "undefined") return null;
  return sessionStorage.getItem(API_KEY_KEY);
}

export function setApiKey(key: string): void {
  if (typeof window === "undefined") return;
  sessionStorage.setItem(API_KEY_KEY, key);
}

export function clearApiKey(): void {
  if (typeof window === "undefined") return;
  sessionStorage.removeItem(API_KEY_KEY);
}

export function getApiBase(): string {
  if (typeof window === "undefined") {
    return process.env.NEXT_PUBLIC_API_BASE ?? "http://localhost:8080";
  }
  return (
    sessionStorage.getItem(API_BASE_KEY) ??
    process.env.NEXT_PUBLIC_API_BASE ??
    "http://localhost:8080"
  );
}

export function setApiBase(base: string): void {
  if (typeof window === "undefined") return;
  sessionStorage.setItem(API_BASE_KEY, base);
}

/** Returns true if the key looks like a live key — we warn the user not to paste live keys in the demo. */
export function isLiveKey(key: string): boolean {
  return key.startsWith("sk_live_");
}
