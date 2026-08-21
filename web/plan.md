# UI Plan — Hisab

Keep it minimal. Judges need proof, not polish.

## Pages
1. Timeline — GET /payments/:id/timeline (events + settlements + audit)
2. Exceptions — list with type, impact, evidence ids, Investigate button
3. Investigation — POST /exceptions/:id/investigate → Finding + Evidence + Confidence + CanAutoResolve

## Phase 1 (now)
Static HTML in web/index.html, fetch from Go API. No build step, no framework. Works with `go run cmd/server`.

## Phase 2 (after API stable)
- Add server-side rendering for timeline (optional HTMX)
- Add fault inject buttons: duplicate, missing settlement, out-of-order
- Show invariant check result

## Not building
Auth, merchant dashboard, charts, mobile. If it doesn't show discrepancy -> evidence -> investigation, skip it.

## Demo flow maps to UI
Normal payment → green timeline. Missing settlement → red exception row → Investigate shows grounded report with E12/B42. Fault injection → new exception appears live.

