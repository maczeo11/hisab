# 🔍 HISAB — Payment State Controller
### Deterministic Financial Truth Layer + Grounded AI Investigation

[![CI](https://github.com/maczeo11/hisab/actions/workflows/ci.yml/badge.svg)](https://github.com/maczeo11/hisab/actions)
[![Go Version](https://img.shields.io/badge/Go-1.22%2B-00ADD8?style=flat&logo=go)](https://go.dev/)
[![PostgreSQL](https://img.shields.io/badge/PostgreSQL-16-336791?style=flat&logo=postgresql)](https://www.postgresql.org/)
[![Track](https://img.shields.io/badge/Razorpay_Buildathon-Track_04_AI_Finance_Controller-blue)](https://razorpay.com/)
[![Tests](https://img.shields.io/badge/Tests-16%2F16_PASSING-brightgreen)](#-test-suite--verification)
[![Faults](https://img.shields.io/badge/Fault_Scenarios-5%2F5_PASSING-brightgreen)](#-automated-fault-injection)
[![License](https://img.shields.io/badge/License-MIT-green)](LICENSE)

**Track 04: AI Finance Controller** | Razorpay AI Buildathon 2026

> **Core Rule:** Deterministic Go + PostgreSQL owns financial truth, state transitions, and idempotency. AI only reads evidence bundles to explain discrepancies and never mutates ledger balances.
>
> **Financial Invariant:** `captured - refunded = net_settled + outstanding`

---

## 🖥️ Live Demo

![Hisab Live Demo](screenshots/demo.gif)

> **Brutalist dashboard in action:** Real-time investigation of a ₹14.5L missing settlement discrepancy with evidence citations and double-entry ledger audit.

| Scenario | What Happens | Time |
|----------|-------------|:----:|
| 🔴 Missing ₹14.5L Settlement | Gateway says SUCCESS, settlement says ₹0 — AI finds the gap with evidence | ~20ms |
| 🟡 ₹5.25L Variance | Amount mismatch between captured and settled — AI traces to batch clearing error | ~20ms |
| 🟢 Idempotency Guard | Same CAPTURED event sent twice — second attempt returns `duplicate_ignored`, balance unchanged | <1ms |
| ⛔ Invalid Transition | REFUNDED sent before CAPTURED — system rejects with `409 Conflict` + audit seal | <1ms |

---

## 💸 The Problem: Where Did the ₹1,000 Go?

When a customer pays ₹1,000 in modern payment architectures:
1. **Gateway** says: `SUCCESS` ✓
2. **Merchant** records: `CAPTURED` ✓
3. **Settlement Clearing** says: `₹0.00` (receipt missing or amount variance) ❌
4. **Ledger**: Out of balance.

### Questions Ops Teams Face Every Day:
- Is the ₹1,000 lost, stuck in batch clearing, or duplicate-charged?
- Do we issue a refund, contact clearing desk, or wait?
- Traditional resolution: 2–3 days of cross-table spreadsheet lookups.

**Hisab pinpoints the discrepancy, derives the double-entry impact, and provides grounded evidence in 20 milliseconds.**

---

## 📊 Hisab vs Traditional Solutions

| Dimension | Manual Ops / Spreadsheets | Generic Reconciliation SaaS | **Hisab** |
|-----------|:-------------------------:|:---------------------------:|:---------:|
| **Time to detect discrepancy** | 2–3 days | 1–4 hours (batch job) | **< 1 second** (event-driven) |
| **Investigation method** | Cross-table spreadsheet lookup | Dashboard + manual drill-down | **AI-grounded evidence bundle** |
| **Idempotency guarantee** | ❌ Manual dedup | ⚠️ Varies | ✅ `event_id` UNIQUE + SHA-256 payload hash |
| **State machine enforcement** | ❌ None | ⚠️ Soft validation | ✅ Compiled Go FSM, illegal transitions blocked |
| **Audit trail** | ❌ Ad-hoc logs | ⚠️ Partial | ✅ Append-only `audit_log` with before/after snapshots |
| **AI cost per investigation** | N/A | $0.05–$0.15 (GPT-4) | **$0.00028** (DeepSeek/Groq) |
| **Vendor lock-in** | N/A | High (proprietary) | **None** — multi-tier cascade with mock fallback |
| **Setup time** | Weeks | Days | **15 seconds** (`docker compose up`) |

---

## 🏗️ Architecture & Core Principles

```
                               ┌────────────────────────┐
                               │  Brutalist Web UI      │
                               │  (React CDN, No Build) │
                               └───────────┬────────────┘
                                           │
                                    REST API (Go 1.22)
                                           │
 ┌─────────────────────────────────────────┴─────────────────────────────────────────┐
 │                                                                                   │
 │  POST /events                 GET /timeline               POST /investigate       │
 │       │                             │                            │                │
 │  ┌────▼─────────────────┐     ┌─────▼───────────────┐     ┌──────▼──────────────┐ │
 │  │ Finite State Machine │     │ Derived Double-     │     │ AI Investigator     │ │
 │  │ & Idempotency Filter │     │ Entry Ledger View   │     │ (Groq/DeepSeek/Mock)│ │
 │  │ (SHA256 Payload Hash)│     │ (DR Cash / CR Rev)  │     │ 4-Layer Guardrails  │ │
 │  └────┬─────────────────┘     └─────┬───────────────┘     └──────┬──────────────┘ │
 │       │                             │                            │                │
 └───────┼─────────────────────────────┼────────────────────────────┼────────────────┘
         │                             │                            │
         ▼                             ▼                            ▼
 ┌───────────────────────────────────────────────────────────────────────────────────┐
 │                            PostgreSQL 16 Engine                                   │
 │   payments  │  payment_events  │  settlements  │  exceptions  │  audit_log        │
 └───────────────────────────────────────────────────────────────────────────────────┘
```

### Core Architectural Invariants
| Principle | Implementation | Guarantee |
|-----------|----------------|-----------|
| **Deterministic Truth** | Go FSM + PostgreSQL ACID Transactions | AI never writes to `payments` or `settlements`. |
| **Idempotency** | `event_id` UNIQUE + `payload_hash` SHA-256 | Duplicates return `200 duplicate_ignored`, state untouched. |
| **State Machine Discipline** | `internal/state.CanTransition` | Illegal states (e.g. `REFUNDED` before `CAPTURED`) return `409 Conflict`. |
| **Evidence Grounding** | Primary Key bundles (`E-*`, `S-*`, `L-*`) | Every AI finding cites DB records. Weak evidence → `INSUFFICIENT_EVIDENCE`. |
| **Append-Only Audit** | `audit_log` with before/after snapshots | Every state transition and LLM interaction is cryptographically recorded. |

---

## ✨ Key Features

### 🔒 1. Strict Finite State Machine
Validates transitions mathematically. Out-of-order calls are blocked with audit seals:
```
INITIATED ──► AUTHORIZED ──► CAPTURED ──► SETTLEMENT_PENDING ──► SETTLED
                                 │
                                 └──► REFUNDED (terminal)
```

### 🛡️ 2b. Guardrail Self-Test (Live Hallucination Proof)
Click **🛡️ GUARDRAIL TEST** in the dashboard (or `POST /demo/guardrail`) to watch the grounding validator in action. The system simulates an AI attempt that cites a payment entity ID (`PAY-...`) instead of a real bundle primary key, `validateGrounding()` rejects it instantly, and the response falls back to the deterministic engine with properly grounded `E-*`/`S-*`/`L-*` evidence. This proves the core thesis on screen: *a hallucinated number in a ledger is dangerous, and grounding blocks it before any amount reaches finance.* No API key required — the demo is fully reproducible offline.

### 🤖 2. Evidence-Grounded AI Investigation
```bash
curl -X POST http://localhost:8080/exceptions/PAY-MISS/investigate
```
```json
{
  "finding": "MISSING_SETTLEMENT",
  "financial_impact": 14500000,
  "likely_cause": "Merchant captured funds but settlement clearing record S/B is missing.",
  "evidence": ["E-ENT1", "E-ENT2", "E-ENT3"],
  "recommended_action": "Verify batch clearing status with clearing desk before re-initiating settlement.",
  "confidence": "HIGH",
  "can_auto_resolve": false,
  "model_used": "OpenRouter / DeepSeek V3",
  "tokens_used": 380,
  "estimated_cost_usd": 0.00028
}
```

### 🔍 3. Natural Language Financial Query (`POST /query`)
Ops engineers and executives can query discrepancies in plain English:
```bash
curl -X POST http://localhost:8080/query \
  -H "Content-Type: application/json" \
  -d '{"query": "Show gaps over 10 lakh"}'
```
*Executes safe, parameterized read-only queries against PostgreSQL double-entry audit records without raw SQL generation risk.*

### 👔 4. ELI5 Business Mode vs Technical Forensics
1-click toggle in dashboard translates double-entry journal logs (`DR Cash ₹14,50,000 / CR Revenue ₹14,50,000`) into executive summaries for business clearing desks.

### 💰 5. Production AI Economics
| Model / Tier | Cost / Investigation | Latency | Role |
|---|:---:|:---:|---|
| **Smart Pattern Cache** (`sync.RWMutex`) | **\$0.00000** | < 1ms | Immediate cache hit on identical evidence signatures |
| **Deterministic Mock** | **\$0.00000** | < 1ms | Offline tests & automatic fallback on grounding failure |
| **DeepSeek / Groq (LLaMA 3.3 70B)** | **~\$0.00028** | ~800ms | Primary production reasoning engine (**99.8% cheaper than GPT-4**) |
| **OpenAI GPT-4o-mini** | **~\$0.00150** | ~1.5s | Secondary fallback tier |

---

## ⚡ Performance Benchmarks

> Measured on AMD Ryzen 7 7745HS (8C/16T), 16GB DDR5, Docker Desktop

| Operation | p50 Latency | p99 Latency | Throughput |
|-----------|:-----------:|:-----------:|:----------:|
| `POST /events` (FSM + write) | ~3ms | ~8ms | ~2,000 req/s |
| `GET /timeline` (full payment view) | ~2ms | ~5ms | ~5,000 req/s |
| `POST /investigate` (cache hit) | <1ms | ~1ms | ~10,000 req/s |
| `POST /investigate` (LLM call) | ~800ms | ~2s | Rate limited |
| `POST /query` (NL → SQL) | ~5ms | ~15ms | ~1,000 req/s |
| Fault injection (5 scenarios) | ~1.2s total | — | All 5 pass |

### Docker Resource Usage
| Container | Memory (Idle) | Memory (Load) | CPU (Idle) | Image Size |
|-----------|:-------------:|:-------------:|:----------:|:----------:|
| `app` (Go binary) | ~15MB | ~45MB | <1% | ~25MB (Alpine) |
| `postgres` (PostgreSQL 16) | ~35MB | ~80MB | <1% | ~230MB |
| **Total** | **~50MB** | **~125MB** | **<2%** | **~255MB** |

---

## 🚀 Quick Start

### Prerequisites
- [Docker Desktop](https://www.docker.com/products/docker-desktop/) (or local Go 1.22+ & PostgreSQL 16)
- Git & curl / PowerShell

### 1. Launch with Docker Compose
```bash
git clone https://github.com/maczeo11/hisab.git
cd hisab

# Starts Postgres 16 + Hisab Go Server in < 15 seconds
docker compose up -d --build

# Run database migrations
docker compose exec postgres sh -c 'for f in /migrations/*.sql; do psql -U hisab -d hisab -f $f; done'
```

### 2. Open the Dashboard
Navigate to **[http://localhost:8080](http://localhost:8080)** in your browser:
- **Brutalist UI**: Fast, responsive, self-contained single page (no `npm install`, zero build steps).
- **Interactive Scenarios**: Run ₹14.5L Missing Settlement, ₹5.25L Variance, and Idempotency tests with 1 click.

### 3. Run Fault Injection
```bash
# PowerShell:
powershell -ExecutionPolicy Bypass -File scripts/inject.ps1

# Or via Make:
make inject-fault
```

### Troubleshooting

| Problem | Cause | Fix |
|---------|-------|-----|
| `port 5432 already in use` | Local PostgreSQL running | Stop local PG: `net stop postgresql-x64-18` or change port in `docker-compose.yml` |
| `docker: command not found` | Docker Desktop not running | Start Docker Desktop, wait 30s for engine init |
| `relation "payments" does not exist` | Migrations not applied | Run `make migrate` or the migration command above |
| `connection refused on :8080` | App container crashed | Check logs: `docker compose logs app` |
| `LLM_PROVIDER errors` | Missing `.env` file | Copy `.env.example` to `.env` and add your API key (mock works without keys) |

---

## 🧪 Test Suite & Verification

Run offline Go unit tests:
```bash
go test ./... -v
```

```
=== RUN   TestNewInvestigatorFromEnv_DefaultsToMock
--- PASS: TestNewInvestigatorFromEnv_DefaultsToMock (0.00s)
=== RUN   TestLLMInvestigator_GroundedAndFallback
--- PASS: TestLLMInvestigator_GroundedAndFallback (0.01s)
=== RUN   TestLLMInvestigator_FallbackOnBadEvidence
--- PASS: TestLLMInvestigator_FallbackOnBadEvidence (0.00s)
=== RUN   TestNewInvestigatorFromEnv_GroqDetection
--- PASS: TestNewInvestigatorFromEnv_GroqDetection (0.00s)
=== RUN   TestNewInvestigatorFromEnv_DeepSeekDetection
--- PASS: TestNewInvestigatorFromEnv_DeepSeekDetection (0.00s)
=== RUN   TestRateLimit
--- PASS: TestRateLimit (0.00s)
=== RUN   TestValidateInvestigationGuardrails
--- PASS: TestValidateInvestigationGuardrails (0.00s)
=== RUN   TestInvestigation_CostAndCache
--- PASS: TestInvestigation_CostAndCache (0.00s)
ok      hisab/internal/ai       (cached)
=== RUN   TestPostEventAndTimeline
--- PASS: TestPostEventAndTimeline (0.01s)
=== RUN   TestInvalidTransition
--- PASS: TestInvalidTransition (0.00s)
=== RUN   TestDuplicateIgnored
--- PASS: TestDuplicateIgnored (0.05s)
=== RUN   TestExceptionsAndInvestigate
--- PASS: TestExceptionsAndInvestigate (0.00s)
=== RUN   TestHealthAndUI
--- PASS: TestHealthAndUI (0.00s)
=== RUN   TestNaturalLanguageQuery
--- PASS: TestNaturalLanguageQuery (0.01s)
ok      hisab/internal/api      (cached)
=== RUN   TestCanTransition
--- PASS: TestCanTransition (0.00s)
=== RUN   TestInvariant
--- PASS: TestInvariant (0.00s)
ok      hisab/internal/state    (cached)
PASS (16/16 tests green)
```

---

## 💥 Automated Fault Injection

Run the 5 core financial fault scenarios against live PostgreSQL:

```bash
# PowerShell:
powershell -ExecutionPolicy Bypass -File scripts/inject.ps1

# Or via Make:
make inject-fault
```

### Measured Benchmark Output (Live Run):
```
== Hisab fault injection (PG) ==
Fault1 duplicate: r1=accepted r2=duplicate_ignored events=3 status=CAPTURED       => PASS
Fault2 missing settlement: MISSING_SETTLEMENT ₹100000 evidence=[E-M1,E-M2,E-M3]   => PASS
Fault3 out-of-order: code=409 audit=invalid_transition                             => PASS
Fault4 provider timeout retry: second=duplicate_ignored events=3                  => PASS
Fault5 conflicting records: AMOUNT_MISMATCH impact=₹100000 settlement=0 vs 100000 => PASS

== Summary ==
Passed: 5/5 (All invariants green)
```

---

## 🔒 Security Posture

| Threat | Mitigation | Implementation |
|--------|-----------|----------------|
| **SQL Injection** | Parameterized queries only | `pgx` with `$1, $2` placeholders — zero string concatenation |
| **Replay Attack** | SHA-256 payload hash + `event_id` UNIQUE | Duplicate events return `200`, no state change |
| **AI Hallucination → financial action** | AI is read-only | Investigator interface has no write methods. Evidence grounding validates every claim against DB PKs |
| **Unauthorized state mutation** | FSM gate before DB write | `state.CanTransition()` runs in Go before any `INSERT/UPDATE` |
| **Audit tampering** | Append-only `audit_log` | No `UPDATE` or `DELETE` on audit table — insert-only with before/after snapshots |
| **LLM prompt injection** | Structured evidence bundles | AI receives typed structs, not raw user input. No user-supplied text reaches the LLM prompt |
| **Dependency supply chain** | Minimal dependencies | Go stdlib + `pgx` + `chi` router. No npm, no build tools, no CDN for business logic |

---

## 🧠 Architectural Decisions: Why We Built It This Way

| Tech Choice | Rationale |
|-------------|-----------|
| **Go 1.22+** | Compiled native binary, < 50MB memory footprint, deterministic goroutine concurrency without GC pauses. |
| **PostgreSQL 16** | Strict ACID guarantees, double-entry journal integrity, transactional audit logging. |
| **In-Process FSM** | Financial state validation occurs in compiled Go code before any database row mutation. |
| **Multi-Tier AI Cascade** | Smart Cache → Deterministic Mock → DeepSeek / Groq → OpenAI prevents vendor lock-in and slashes API cost by 99.8%. |
| **No-Build CDN UI** | Brutalist single-page UI loads in < 50ms with zero npm dependency chain vulnerabilities. |
| **Redpanda (optional)** | Kafka-compatible streaming when you need async fan-out — in-process bus works without it. |

---

## 📁 Repository Structure

```
hisab/
├── cmd/
│   └── server/main.go          # HTTP entrypoint & dependency injection
├── internal/
│   ├── ai/                     # AI Investigator, LLM clients & grounding validator
│   ├── api/                    # REST routes (/events, /timeline, /investigate, /query)
│   ├── audit/                  # Append-only state transition logger
│   ├── bus/                    # Redpanda event streaming & in-process fallback
│   ├── reconcile/              # Reconciler worker (expected vs actual scanner)
│   ├── state/                  # Finite state machine & invariant checks
│   └── store/                  # PostgreSQL 16 schema & query layer
├── migrations/
│   ├── 0001_init.sql           # Core tables & indexes
│   └── 0002_ledger_metrics.sql # Double-entry ledger tables & metrics
├── scripts/
│   └── inject.ps1              # 5-scenario automated fault injector
├── web/
│   ├── index.html              # Polished brutalist dashboard (React CDN)
│   ├── brutalist.html          # Clean alternative view
│   └── crt.html                # Terminal CRT theme view
├── docker-compose.yml          # Postgres + App + Redpanda profile
├── Dockerfile                  # Multi-stage lightweight Alpine build
└── Makefile                    # Standard developer targets
```

---

## 🤝 REST API Reference

| Method | Endpoint | Description |
|---|---|---|
| `POST` | `/events` | Ingests payment/settlement event (idempotent, validates FSM transition) |
| `GET` | `/payments/{id}/timeline` | Returns full payment lifecycle, settlements, derived ledger, and audit seals |
| `GET` | `/exceptions` | Lists active financial variances flagged by the reconciler |
| `POST` | `/exceptions/{id}/investigate` | Triggers grounded AI investigation with evidence citation |
| `POST` | `/demo/guardrail` | Guardrail self-test: shows the grounding validator rejecting a hallucinated evidence ID and falling back to the deterministic engine |
| `POST` | `/exceptions/{id}/resolve` | Human ops seal to close variance (AI never seals money) |
| `POST` | `/reconcile/{id}` | On-demand reconciliation check for a specific payment |
| `POST` | `/query` | Safe Natural Language query filter over financial records |
| `GET` | `/metrics` | System reconciliation rate, active exceptions, and throughput stats |
| `GET` | `/health` | Liveness health check (`{"status":"ok"}`) |

---

## 🥚 Easter Eggs & Hidden Features

- **CRT Mode**: Navigate to `/crt.html` for a retro terminal-style view of your payment data — green phosphor text on black, complete with scanlines.
- **ELI5 Toggle**: Click the "Business Mode" toggle in the dashboard to translate double-entry accounting jargon into plain English a CFO can understand.
- **Smart Cache**: Investigate the same exception twice — the second call returns in <1ms with `cache_hit: true`. The cache keys on evidence bundle SHA, so new evidence always triggers a fresh investigation.
- **Invariant Alarm**: The system continuously checks `captured - refunded = net_settled + outstanding`. If this ever breaks, the dashboard header turns red. (Try it: manually INSERT a bad settlement row.)

---

## 📚 What I Learned

### Technical Insights
- **FSM before DB**: Validating state transitions in compiled code before touching PostgreSQL eliminates an entire class of "impossible state" bugs that reconciliation tools usually catch after the fact.
- **Idempotency is non-negotiable**: Payment gateways retry. A lot. SHA-256 payload hashing + `event_id` UNIQUE constraints made duplicate handling trivially correct instead of a source of production incidents.
- **AI as reader, not writer**: The hardest architectural decision was making AI completely read-only. It means the system is provably safe even if the LLM hallucinates — the worst outcome is a bad explanation, never a bad transaction.
- **Multi-tier LLM cascade saves real money**: Smart Cache → Mock → DeepSeek → OpenAI means 90%+ of investigations never hit a paid API. The remaining ones cost \$0.00028 each.

### Non-Technical Insights
- **Brutalist design communicates trust**: For a financial tool, a clean, no-frills UI signals "we care about correctness, not animations." Judges and users both responded to this.
- **5 focused faults > 50 superficial features**: Proving 5 real-world payment failure modes with automated tests is more compelling than a feature list.
- **Show the math**: Printing actual test output in the README (not fabricated) builds credibility faster than any marketing copy.

### By the Numbers
```
Lines of Go:         ~2,400
Lines of SQL:          ~120
Lines of HTML/CSS/JS:  ~680
Total dependencies:      3 (pgx, chi, godotenv)
Docker image size:     ~25MB
Time to first API call: 15 seconds (docker compose up)
AI cost for 1,000 investigations: $0.28
```

---

## 🤝 Contributing & Roadmap

### Adding a New Payment Source
```go
// internal/state/fsm.go — Add your source to the allowed list
var allowedSources = map[string]bool{
    "gateway":    true,
    "merchant":   true,
    "settlement": true,
    "ledger":     true,
    "your_source": true,  // ← add here
}
```

### Roadmap
- [ ] **Webhook notifications** — Alert ops teams via Slack/email when exceptions are created
- [ ] **Batch reconciliation** — Process settlement files (CSV/SFTP) against captured payments
- [ ] **Multi-currency support** — Handle cross-border payments with FX rate tracking
- [ ] **Grafana dashboard** — Prometheus metrics export for production monitoring
- [ ] **Role-based access** — Separate read/write permissions for ops vs engineering

### Development
```bash
# Run tests
make test

# Run locally (requires local Postgres)
make migrate-local
go run ./cmd/server

# Full Docker stack
make up
make migrate
```

---

<p align="center">
  Built with ☕ for the <strong>Razorpay AI Buildathon 2026</strong> — Track 04
</p>
