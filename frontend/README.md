# Paywave merchant dashboard (frontend)

Next.js + TypeScript + Tailwind demo dashboard for the Paywave Go API.
See the **Merchant dashboard (frontend/)** section of the root `README.md`
for the full local run instructions (API + worker + seed + env vars).

Quick start:

```sh
cp .env.local.example .env.local   # set DEMO_WEBHOOK_SECRET to the merchant whsec_
npm install
npm run dev                        # http://localhost:3000
```

Verification: `npm run lint`, `npm run typecheck`, `npm run build`
(or `make web-check` from the repo root).

Demo model: paste an `sk_test_` key on the connect screen (kept in
sessionStorage only; live keys are blocked). The Bank Simulator and the
webhook Receiver Demo are dev-only, enabled with `NEXT_PUBLIC_DEMO_TOOLS=1`.
