// In-memory store for the demo webhook receiver. Dev-only: events live in
// this process and are lost on restart. Kept on globalThis so route modules
// share one list across HMR reloads in development.

export interface DemoWebhookEvent {
  receivedAt: string;
  signatureValid: boolean;
  signature: string | null;
  event: string | null;
  reference: string | null;
  payload: unknown;
}

type Store = { __paywaveDemoEvents?: DemoWebhookEvent[] };

const store = globalThis as unknown as Store;

export function getDemoEvents(): DemoWebhookEvent[] {
  if (!store.__paywaveDemoEvents) {
    store.__paywaveDemoEvents = [];
  }
  return store.__paywaveDemoEvents;
}

export function addDemoEvent(event: DemoWebhookEvent): void {
  getDemoEvents().push(event);
}

export function hasDemoReference(reference: string): boolean {
  return getDemoEvents().some((e) => e.reference === reference);
}
