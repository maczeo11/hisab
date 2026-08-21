# Hisab — Payment State Controller

> A customer pays ₹1,000. Gateway says SUCCESS. Merchant says CAPTURED. Settlement says 0. Where did the money go?

Hisab is a small finance-ops controller for Razorpay Track 04 (AI Finance Controller). It reconciles where gateway, merchant, settlement and ledger disagree, and proves it with evidence. AI investigates, it never decides money.

**One line demo:** payment → discrepancy → evidence → AI investigation → break it → fix it → measured result.

## Architecture

```
Payment API -> Go Controller -> Postgres (truth) -> Audit Log
             -> Redpanda (after core) -> Reconciler -> Exceptions -> Evidence -> AI Investigator
```

Deterministic Go + Postgres owns state, amounts, idempotency, reconciliation. AI only gets evidence bundles (E/B/L ids) and returns grounded explanations. If evidence is weak, it returns `INSUFFICIENT_EVIDENCE`.

We deliberately don't use K8s/Flink/Redis/10 services. One service + Postgres covers this scale. Redpanda is behind a profile and added after core is green.

## State machine

`INITIATED -> AUTHORIZED -> CAPTURED -> SETTLEMENT_PENDING -> SETTLED`, plus `CAPTURED/SETTLED -> REFUNDED`. Bad transitions are rejected. Invariant: `captured - refunded = net_settled + outstanding`.

## Quick start

```
make up        # docker compose up --build
make migrate   # run migrations
make test      # go test ./...
```

API: `POST /events`, `GET /payments/:id/timeline`, `POST /exceptions/:id/investigate`
UI: open `web/index.html` or `http://localhost:8080/` (serves static later)

## What we built / what we didn't

Built: event ingestion, state machine, idempotency (event_id UNIQUE + payload_hash), reconcile worker, audit log, exception + evidence, mock AI investigator.
Didn't build: payment gateway, real money movement, K8s, Flink.

## Failure injection (the demo)

1. duplicate CAPTURED — applied once
2. missing settlement — exception with impact
3. out-of-order REFUNDED before CAPTURED — rejected
4. provider timeout — retry safe
5. conflicting records — discrepancy detected

Each failure will be documented as `Failure -> Root cause -> Fix -> Test -> Result` with real test output. No invented metrics.

## AI judgment

- AI can: retrieve evidence, explain, prioritise, recommend.
- AI cannot: mutate payments/settlements, invent amounts, auto-resolve money.

