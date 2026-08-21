# Hisab — Payment State Controller

> A customer pays ₹1,000. Gateway says SUCCESS. Merchant says CAPTURED. Settlement says 0. Where did the money go?

Hisab is a small finance-ops controller for Razorpay Track 04 (AI Finance Controller). It reconciles where gateway, merchant, settlement and ledger disagree, and proves it with evidence. AI investigates, it never decides money.

**One line demo:** payment → discrepancy → evidence → AI investigation → break it → fix it → measured result.

## Architecture

```
Payment API -> Go Controller -> Postgres (truth) -> Audit Log
             -> Redpanda (after core) -> Reconciler (ticker + on-event) -> Exceptions -> Evidence (E/B/L) -> AI Investigator
```

Deterministic Go + Postgres owns state, amounts, idempotency, reconciliation. AI only gets evidence bundles (E/B/L ids) and returns grounded explanations. If evidence is weak, it returns `INSUFFICIENT_EVIDENCE`.

We deliberately don't use K8s/Flink/Redis/10 services. One service + Postgres covers this scale. Redpanda is behind a profile and added after core is green.

## State machine

`INITIATED -> AUTHORIZED -> CAPTURED -> SETTLEMENT_PENDING -> SETTLED`, plus `CAPTURED/SETTLED -> REFUNDED`. Bad transitions are rejected. Invariant: `captured - refunded = net_settled + outstanding`.

## Quick start

```
make up        # docker compose up --build
make migrate   # run migrations (uses ./migrations:/migrations in compose)
make test      # go vet + go test ./...
```

API: `POST /events`, `GET /payments/:id/timeline`, `GET /exceptions`, `GET /exceptions/:id`, `POST /exceptions/:id/investigate`, `GET /health`
UI: `http://localhost:8080/` — single page with timeline + exceptions + investigate + fault demos. No build step, no framework.

Example:
```
curl -X POST http://localhost:8080/events -H "Content-Type: application/json" \
  -d '{"event_id":"E1","payment_id":"PAY-1001","source":"GATEWAY","event_type":"INITIATED","amount":100000,"event_time":"2026-08-21T10:00:00Z"}'

curl http://localhost:8080/payments/PAY-1001/timeline | jq
curl http://localhost:8080/exceptions | jq
curl -X POST http://localhost:8080/exceptions/<id>/investigate | jq
```

## LLM via API key (optional)

Mock is default — no keys needed, tests pass offline.

To use a real model (OpenAI compatible — OpenAI, Groq, OpenRouter, Ollama):

```
cp .env.example .env
# edit .env
LLM_PROVIDER=openai
LLM_API_KEY=sk-...
LLM_MODEL=gpt-4o-mini
LLM_BASE_URL=https://api.openai.com/v1   # change for Groq/Ollama
```

Or export:

```
$env:LLM_PROVIDER="openai"; $env:LLM_API_KEY="sk-..."; $env:LLM_MODEL="gpt-4o-mini"; go run ./cmd/server
```

Behavior: `POST /exceptions/:id/investigate` fetches the PG bundle (E/B/L ids) and calls the LLM. Grounding checks ensure every cited evidence id exists in the bundle; fallback is deterministic mock + `INSUFFICIENT_EVIDENCE` when weak. LLM never writes to DB.

Docker:

```
LLM_PROVIDER=openai LLM_API_KEY=sk-... docker compose up --build
```

## What we built / what we didn't

Built: event ingestion, state machine, idempotency (`event_id` UNIQUE + `payload_hash`), reconcile worker (ticker 30s + on-event), audit log, exception + evidence, derived ledger `DR Cash / CR Revenue`, mock + LLM investigator, minimal UI with fault demos.
Didn't build: payment gateway, real money movement, K8s, Flink.

## Failure injection (the demo)

1. duplicate CAPTURED — applied once
2. missing settlement — exception with impact + evidence B42
3. out-of-order REFUNDED before CAPTURED — 409 rejected + audit row
4. provider timeout — retry safe (same `event_id` → 200 duplicate_ignored)
5. conflicting records — `expected != actual` → `AMOUNT_MISMATCH` detected

Run: `make inject-fault` (powershell script) or click demo buttons in UI. Each failure follows `Failure -> Root cause -> Fix -> Test -> Result` with real test output. No invented metrics.

```
make inject-fault
# also: click Demo / Fault buttons at http://localhost:8080/
```

## AI judgment

- AI can: retrieve evidence, explain, prioritise, recommend.
- AI cannot: mutate payments/settlements, invent amounts, auto-resolve money.
- A hallucinated explanation is annoying. A hallucinated ledger is dangerous.

## Demo checklist

- [ ] clean payment `INITIATED->SETTLED` reconciles, no exception
- [ ] missing settlement creates `OPEN` exception with impact
- [ ] duplicate event → `200 duplicate_ignored`, no state change
- [ ] invalid transition → `409` + audit row
- [ ] investigate returns grounded report with `evidence[]` ids
- [ ] `docker compose up --build` works on fresh clone
- [ ] UI at `http://localhost:8080/` shows timeline + exceptions + investigate

## Forensics + double-ledger note

Lean mode uses `expected vs actual` (`settlements` table) + derived `DR/CR` entries from events. That's "where to reconcile" without a heavy `ledger_entries` table. Every claim cites E/B ids — evidence is DB PKs, not LLM text.

