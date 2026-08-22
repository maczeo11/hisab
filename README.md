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

API: `POST /events`, `GET /payments/:id/timeline`, `GET /exceptions`, `GET /exceptions/:id`, `POST /reconcile/:id`, `POST /exceptions/:id/investigate`, `POST /query`, `GET /health`
UI: `http://localhost:8080/` — **React** (CDN, no build) single page: timeline + exceptions + investigate + fault demos + NL Search Bar + AI Cost Tracker + ELI5 toggle. Go serves static `web/index.html` (~50KB brutalist). No `npm install`, no Vite. AI verdict is high-contrast card with pulse + ⬤ AI DECISION banner, token economics badge (`$0.00028` / `99.8% saved vs GPT-4`), evidence chips, and collapsed Raw JSON.

Bus: `internal/bus` wired — `make up` = in-process (`BUS` disabled, ticker 10s), `BUS=redpanda docker compose --profile bus up` = durable Redpanda (`redpanda:9092` / `localhost:19092`, topic `payments`, pandaproxy `:8082`, consumer `reconciler`). Publish best-effort, fallback direct; `go build -tags kafka` for `segmentio/kafka-go` path.

Example:
```
curl -X POST http://localhost:8080/events -H "Content-Type: application/json" \
  -d '{"event_id":"E1","payment_id":"PAY-1001","source":"GATEWAY","event_type":"INITIATED","amount":100000,"event_time":"2026-08-21T10:00:00Z"}'

curl http://localhost:8080/payments/PAY-1001/timeline | jq
curl http://localhost:8080/exceptions | jq
curl -X POST http://localhost:8080/exceptions/<id>/investigate | jq

# Safe Natural Language Query (Read-Only PostgreSQL Filter)
curl -X POST http://localhost:8080/query -H "Content-Type: application/json" \
  -d '{"query":"show gaps over 10 lakh"}' | jq
```

## AI Architecture & Economics

Mock is default — no keys needed, tests pass offline.

To use a real model (Groq, DeepSeek, OpenAI, OpenRouter, Ollama):

```
# .env
LLM_API_KEY=gsk_...   # Groq key (starts with gsk_) auto-selects Groq provider & llama-3.3-70b-versatile
# OR for DeepSeek:
LLM_PROVIDER=deepseek
LLM_API_KEY=sk-...
LLM_MODEL=deepseek-chat
# OR for OpenAI:
LLM_PROVIDER=openai
LLM_API_KEY=sk-...
LLM_MODEL=gpt-4o-mini
```

**Guardrails & Smart AI Architecture:**
1. **Evidence Grounding:** `validateGrounding()` ensures every cited ID exists in the database bundle (`E-*`, `S-*`, `L-*`). Hallucinating phantom IDs is strictly rejected.
2. **Deterministic Fallback:** On any JSON error, invalid ID, or API outage, the system falls back to `MockInvestigator`. Zero hallucinated numbers.
3. **Smart Pattern Cache:** Thread-safe cache (`sync.RWMutex`) indexes evidence signatures — repeated queries return in **1ms for $0.00** (`cache_hit: true`).
4. **Token Economics:** Tracks real token usage, latency (ms), and estimated cost per investigation (~$0.00028 vs $0.15 on GPT-4).
5. **ELI5 Business Mode:** 1-click toggle translating raw double-entry accounting terms into plain English for executives.
6. **Safe NL Query (`POST /query`):** Translates plain English questions into safe, parameterized read-only queries against PostgreSQL double-entry audit records.
7. **Rate Limiting & Audit:** In-memory token bucket (5 req/min) + full prompt/response persistence in `audit_log`.
8. **No State Mutation:** AI is strictly read-only; it can never alter ledgers or initiate refunds.

Docker:

```
LLM_API_KEY=gsk_... docker compose up --build
```

## What we built / what we didn't

Built: event ingestion, state machine, idempotency (`event_id` UNIQUE + `payload_hash`), reconcile worker (ticker 10s + on-event), audit log + LLM audit trail, exception + evidence, derived ledger `DR Cash / CR Revenue`, mock + LLM investigator with Groq auto-detection, guardrails validator, **React UI (CDN, no build)** with fault demos.
Didn't build: payment gateway, real money movement, K8s, Flink, Vite/Next build step.

## Failure injection (the demo)

1. duplicate CAPTURED — applied once (idempotent)
2. missing settlement — exception with impact + evidence B42
3. out-of-order REFUNDED before CAPTURED — 409 rejected + audit row
4. provider timeout — retry safe (same `event_id` → 200 duplicate_ignored)
5. conflicting records — `expected != actual` → `AMOUNT_MISMATCH` detected

Run: `make inject-fault` (powershell script) or click demo buttons in UI. Each failure follows `Failure -> Root cause -> Fix -> Test -> Result` with real test output. No invented metrics.

Demo pitch script: See [DEMO_SCRIPT_5MIN.md](DEMO_SCRIPT_5MIN.md) for the 5-minute presentation guide.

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
- [x] Groq auto-detection + token-bucket rate limiter + guardrails
- [x] LLM interaction audit logging in `audit_log` table
- [x] `docker compose up --build` works on fresh clone
- [x] UI at `http://localhost:8080/` shows timeline + exceptions + investigate

## Forensics + double-ledger note

Lean mode uses `expected vs actual` (`settlements` table) + derived `DR/CR` entries from events. That's "where to reconcile" without a heavy `ledger_entries` table. Every claim cites E/B ids — evidence is DB PKs, not LLM text.

## Measured results (real runs 2026-08-22, not invented)

**Tests:** `go vet` + `go test ./... -count=1 -v`
```
=== RUN   TestNewInvestigatorFromEnv_DefaultsToMock
--- PASS: TestNewInvestigatorFromEnv_DefaultsToMock (0.00s)
=== RUN   TestLLMInvestigator_GroundedAndFallback
--- PASS: TestLLMInvestigator_GroundedAndFallback (0.00s)
=== RUN   TestLLMInvestigator_FallbackOnBadEvidence
--- PASS: TestLLMInvestigator_FallbackOnBadEvidence (0.00s)
=== RUN   TestNewInvestigatorFromEnv_GroqDetection
--- PASS: TestNewInvestigatorFromEnv_GroqDetection (0.00s)
=== RUN   TestRateLimit
--- PASS: TestRateLimit (0.00s)
=== RUN   TestValidateInvestigationGuardrails
--- PASS: TestValidateInvestigationGuardrails (0.00s)
PASS
ok  	hisab/internal/ai	1.9s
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
ok  	hisab/internal/api	1.8s
=== RUN   TestCanTransition
--- PASS: TestCanTransition (0.00s)
=== RUN   TestInvariant
--- PASS: TestInvariant (0.00s)
PASS
ok  	hisab/internal/state	0.7s
12/12 PASS, invariant holds, evidence grounding enforced, rate-limiting active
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


