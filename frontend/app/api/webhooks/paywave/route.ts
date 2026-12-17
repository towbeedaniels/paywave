import { createHmac, timingSafeEqual } from "node:crypto";
import { NextResponse } from "next/server";
import { addDemoEvent, hasDemoReference } from "@/lib/demo-store";

// Demo receiver for Paywave merchant webhooks. Verifies the
// X-Gateway-Signature header (hex HMAC-SHA512 of the raw body with the
// merchant webhook secret) exactly like a production integration should.
// The secret is server-env only (DEMO_WEBHOOK_SECRET) - never exposed to
// the browser.
export async function POST(req: Request) {
  const secret = process.env.DEMO_WEBHOOK_SECRET;
  if (!secret) {
    return NextResponse.json({ error: "demo secret not configured" }, { status: 503 });
  }

  const raw = await req.text();
  const signature = req.headers.get("x-gateway-signature");
  const eventHeader = req.headers.get("x-gateway-event");

  const expected = createHmac("sha512", secret).update(raw, "utf8").digest("hex");
  let signatureValid = false;
  if (signature) {
    const given = Buffer.from(signature.toLowerCase(), "utf8");
    const want = Buffer.from(expected, "utf8");
    signatureValid = given.length === want.length && timingSafeEqual(given, want);
  }

  let payload: unknown = null;
  let reference: string | null = null;
  try {
    payload = JSON.parse(raw);
    const ref = (payload as { data?: { reference?: unknown } })?.data?.reference;
    if (typeof ref === "string") reference = ref;
  } catch {
    payload = { raw };
  }

  if (reference && hasDemoReference(reference)) {
    return NextResponse.json({ received: true, duplicate: true, signature_valid: signatureValid });
  }

  addDemoEvent({
    receivedAt: new Date().toISOString(),
    signatureValid,
    signature,
    event: eventHeader,
    reference,
    payload,
  });

  return NextResponse.json(
    { received: true, signature_valid: signatureValid },
    { status: signatureValid ? 200 : 401 },
  );
}
