import { NextResponse } from "next/server";
import { getDemoEvents } from "@/lib/demo-store";

// Demo-only: lists events captured by /api/webhooks/paywave, newest first.
export async function GET() {
  if (process.env.NEXT_PUBLIC_DEMO_TOOLS !== "1") {
    return NextResponse.json({ error: "demo tools disabled" }, { status: 503 });
  }
  return NextResponse.json({ events: [...getDemoEvents()].reverse() });
}
