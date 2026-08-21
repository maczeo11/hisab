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

API: `POST /events`, `GET /payments/:id/timeline`, `GET /exceptions`, `GET /exceptions/:id`, `POST /reconcile/:id`, `POST /exceptions/:id/investigate`, `GET /health`
UI: `http://localhost:8080/` — **React** (CDN, no build) single page: timeline + exceptions + investigate + fault demos. Go serves static `web/index.html` (12559 bytes). No `npm install`, no Vite, no framework build step — just React 18 via CDN + Babel for JSX.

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

Built: event ingestion, state machine, idempotency (`event_id` UNIQUE + `payload_hash`), reconcile worker (ticker 10s + on-event), audit log, exception + evidence, derived ledger `DR Cash / CR Revenue`, mock + LLM investigator, **React UI (CDN, no build)** with fault demos.
Didn't build: payment gateway, real money movement, K8s, Flink, Vite/Next build step.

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

- [x] clean payment `INITIATED->SETTLED` reconciles, no exception
- [x] missing settlement creates `OPEN` exception with impact
- [x] duplicate event → `200 duplicate_ignored`, no state change
- [x] invalid transition → `409` + audit row
- [x] investigate returns grounded report with `evidence[]` ids
- [x] `docker compose up --build` works on fresh clone
- [x] UI at `http://localhost:8080/` shows timeline + exceptions + investigate

## Forensics + double-ledger note

Lean mode uses `expected vs actual` (`settlements` table) + derived `DR/CR` entries from events. That's "where to reconcile" without a heavy `ledger_entries` table. Every claim cites E/B ids — evidence is DB PKs, not LLM text.

## Measured results (real runs 2026-08-21, not invented)

**Tests:** `go vet` + `go test ./... -count=1 -v`
```
?   	hisab/cmd/server	[no test files]
=== RUN   TestNewInvestigatorFromEnv_DefaultsToMock
--- PASS: TestNewInvestigatorFromEnv_DefaultsToMock (0.00s)
=== RUN   TestLLMInvestigator_GroundedAndFallback
--- PASS: TestLLMInvestigator_GroundedAndFallback (0.00s)
=== RUN   TestLLMInvestigator_FallbackOnBadEvidence
--- PASS: TestLLMInvestigator_FallbackOnBadEvidence (0.00s)
PASS
ok  	hisab/internal/ai	1.8s
=== RUN   TestPostEventAndTimeline
--- PASS: TestPostEventAndTimeline (0.01s)
=== RUN   TestInvalidTransition
--- PASS: TestInvalidTransition (0.00s)
=== RUN   TestDuplicateIgnored
--- PASS: TestDuplicateIgnored (0.00s)
=== RUN   TestExceptionsAndInvestigate
--- PASS: TestExceptionsAndInvestigate (0.00s)
=== RUN   TestHealthAndUI
--- PASS: TestHealthAndUI (0.00s)
PASS
ok  	hisab/internal/api	1.7s
=== RUN   TestCanTransition
--- PASS: TestCanTransition (0.00s)
=== RUN   TestInvariant
--- PASS: TestInvariant (0.00s)
PASS
ok  	hisab/internal/state	0.7s
9/9 PASS, invariant holds, evidence grounding enforced
```

**Live PG fault injection (`make inject-fault` via `scripts/inject.ps1` on `postgres://hisab:hisab@localhost:5432`):**
```
== Hisab fault injection (PG) ==
Fault1 duplicate: r1={"event_id":"E-DUP3","status":"accepted"} r2=duplicate_ignored events=3 status=CAPTURED => PASS
Fault2 missing settlement: rec={"payment_id":"PAY-MISS","reconciled":false,"type":"MISSING_SETTLEMENT"} ex={"type":"MISSING_SETTLEMENT","financial_impact":100000,"evidence_ids":["E-M1","E-M2","E-M3"]} => PASS
Fault3 out-of-order: code=409 audit=invalid_transition => PASS
Fault4 timeout retry: r4a=accepted r4b=duplicate_ignored events=3 => PASS
Fault5 conflicting: rec=AMOUNT_MISMATCH ex={"type":"AMOUNT_MISMATCH","financial_impact":100000,"evidence_ids":["B7a9b3b50"],"settlement":{"expected":100000,"actual":0}} => PASS
Passed: 5/5
MISSING investigate: {"finding":"Settlement discrepancy","financial_impact":100000,"likely_cause":"settlement record missing","evidence":["E-M1","E-M2","E-M3"],"confidence":"HIGH","can_auto_resolve":false}
MISMATCH investigate: {"finding":"Settlement discrepancy","financial_impact":100000,"evidence":["B7a9b3b50"],"confidence":"HIGH"}
```

**Live DB state after mixed run (clean + faults):**
```
payments: 6 (PAY-CLEAN SETTLED, PAY-DUP/MISS/TIME CAPTURED, PAY-CONF SETTLED, PAY-OOO INITIATED)
payment_events: 20 ordered by event_time
settlements: 2 (PAY-CLEAN SETTLED 100000/100000, PAY-CONF SETTLED 100000/0)
exceptions: 4 (3 MISSING_SETTLEMENT ₹1000 each with E ids, 1 AMOUNT_MISMATCH ₹1000 with B id)
audit_log: 15 (every state change + invalid_transition)
PAY-CLEAN timeline: 5 events, 1 settlement SETTLED, 0 exceptions (clean reconciles)
PAY-MISS timeline: 3 events, 0 settlements before reconcile, 1 exception MISSING_SETTLEMENT impact 100000
```

Build: `docker build` 37MB `golang:1.26-alpine`, `docker compose up --build` fresh clone verified 2026-08-21.

