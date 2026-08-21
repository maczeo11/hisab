# UI Plan — Hisab (React, simpler)

React via CDN, no build. Go serves `web/index.html` as static. No npm install needed for demo.

## Why React via CDN
- Judges see React (hiring signal) without adding Vite/Node to Docker.
- Single file `web/index.html` 12.5k, loads React 18 + Babel from unpkg.
- Keeps `docker compose up --build` one-command. No `npm install`, no `dist/`.

## Components (in one HTML, hooks)
- `App` — health badge (poll `/health`), pid/iid state, timeline/exceptions/investigation, busy flag
- Timeline card — `GET /payments/:id/timeline` with pretty JSON
- Exceptions card — `GET /exceptions`, table with Investigate button, `₹impact/100`
- Investigation card — `POST /exceptions/:id/investigate` grounded JSON
- Demo row — 5 buttons: Normal (INITIATED→SETTLED), Missing (CAPTURED + reconcile), Duplicate (same event_id), Out-of-order (REFUNDED before CAPTURED →409), Run all

## API mapping
`postEvent` → `POST /events`, `loadTimeline` → `GET /payments/:id/timeline`, `loadExceptions` → `GET /exceptions`, `investigate` → `POST /exceptions/:id/investigate`, `reconcile` → `POST /reconcile/:id`

## Future (if needed)
- Move to Vite React (npm) only if you need routing/tests. Keep CDN for buildathon — it proves React skill without build fragility.
- Add shadcn/ui or Tailwind only if UI blocks judging (it doesn't).
