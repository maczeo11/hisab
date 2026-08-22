# 📘 HISAB — Full Project Context & Agent Reference Manual

> **Purpose:** Master context document for AI agents and human developers working on **Hisab (Payment State Controller)**. Feed this entire document to any AI agent to give it 100% operational understanding of the architecture, invariants, codebase, and rules.

---

## 1. Executive Summary & Pitch Line

- **Project:** Hisab — Bound Ledger & Payment State Controller
- **Track:** Razorpay AI Buildathon — Track 04: AI Finance Controller
- **The Core Problem:** Digital businesses lose 1.5%–3.8% of gross revenue to silent payment state desynchronization across payment gateways, merchant backends, bank settlements, and accounting ledgers.
- **The Pitch Line:**  
  > *"A customer pays ₹1,000. Gateway says `SUCCESS`. Merchant says `CAPTURED`. Settlement says `0`. Where did the money go? Hisab finds the gap and proves it with immutable evidence."*
- **One-Line Demo:** Payment → Discrepancy → Evidence Bundle → Grounded AI Investigation → Break It → Fix It → Measured Result.

---

## 2. Core Rules & Non-Negotiables (DO NOT VIOLATE)

1. **Deterministic Go + Postgres owns financial truth:** AI only reads evidence bundles; it **never** mutates payment or settlement balances.
2. **Double-Entry Balance Invariant:**  
   $$\text{captured} - \text{refunded} = \text{net\_settled} + \text{outstanding}$$
   If this equation breaks, tests must fail.
3. **Double-Entry Ledger Invariant:**  
   $$\sum \text{Debit} = \sum \text{Credit}$$
4. **Idempotency:** Every event ingestion verifies both `event_id` uniqueness and SHA256 `payload_hash`. Duplicate events are ignored with HTTP `200 duplicate_ignored` without altering financial state.
5. **Evidence Grounding:** AI claims must strictly cite database Primary Keys (`E-*` for events, `S-*` for settlements, `L-*` for ledger entries). Citing entity IDs like `PAY-1001` or hallucinating IDs triggers an immediate fallback to `MockInvestigator`.
6. **Zero Hallucinated Numbers:** If evidence is insufficient, the system returns `INSUFFICIENT_EVIDENCE` with `LOW` confidence.
7. **Simplicity First:** No Kubernetes, Flink, or complex frontend frameworks. A single compiled Go binary + PostgreSQL 16 covers the system.

---

## 3. Tech Stack & Environment

- **Backend:** Go 1.22+ (standard library `net/http`, `jackc/pgx/v5`, `google/uuid`)
- **Database:** PostgreSQL 16 (durable truth, JSONB columns for payloads & audit trails)
- **Message Bus:** Redpanda / Kafka (optional via `BUS=redpanda`; default is synchronous in-process)
- **AI Layer:** Groq (`llama-3.3-70b-versatile`), OpenAI (`gpt-4o-mini`), OpenRouter, or deterministic `MockInvestigator`
- **Frontend:** Single-page brutalist dashboard in `web/index.html` (React 18 via CDN, zero build step, no npm/Vite)
- **Deployment:** Docker & Docker Compose

---

## 4. Database Schema (PostgreSQL 16)

```sql
-- 1. Payments Table
CREATE TABLE payments (
    payment_id VARCHAR(64) PRIMARY KEY,
    merchant_id VARCHAR(64) NOT NULL,
    amount BIGINT NOT NULL,           -- in paise (e.g. 100000 = ₹1,000.00)
    currency VARCHAR(3) DEFAULT 'INR',
    status VARCHAR(32) NOT NULL,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

-- 2. Payment Events (Append-only)
CREATE TABLE payment_events (
    event_id VARCHAR(64) PRIMARY KEY,
    payment_id VARCHAR(64) REFERENCES payments(payment_id),
    source VARCHAR(32) NOT NULL,      -- 'GATEWAY', 'MERCHANT', 'BANK'
    event_type VARCHAR(32) NOT NULL,  -- 'INITIATED', 'AUTHORIZED', 'CAPTURED', 'SETTLED', 'REFUNDED'
    amount BIGINT NOT NULL,
    event_time TIMESTAMP WITH TIME ZONE NOT NULL,
    payload_hash VARCHAR(64) NOT NULL,
    raw_payload JSONB NOT NULL,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

-- 3. Settlements Table
CREATE TABLE settlements (
    settlement_id VARCHAR(64) PRIMARY KEY,
    payment_id VARCHAR(64) REFERENCES payments(payment_id),
    expected_amount BIGINT NOT NULL,
    actual_amount BIGINT NOT NULL,
    status VARCHAR(32) NOT NULL,      -- 'PENDING', 'SETTLED', 'FAILED'
    settled_at TIMESTAMP WITH TIME ZONE,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

-- 4. Exceptions Table
CREATE TABLE exceptions (
    exception_id VARCHAR(64) PRIMARY KEY,
    payment_id VARCHAR(64) REFERENCES payments(payment_id),
    type VARCHAR(64) NOT NULL,        -- 'MISSING_SETTLEMENT', 'AMOUNT_MISMATCH'
    financial_impact BIGINT NOT NULL,
    status VARCHAR(32) DEFAULT 'OPEN', -- 'OPEN', 'RESOLVED'
    reason TEXT NOT NULL,
    evidence_ids JSONB NOT NULL,       -- array of E-*, S-*, L-* IDs
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    resolved_at TIMESTAMP WITH TIME ZONE
);

-- 5. Audit Log (Immutable record of all transitions & AI interactions)
CREATE TABLE audit_log (
    audit_id BIGSERIAL PRIMARY KEY,
    entity_id VARCHAR(64) NOT NULL,
    action VARCHAR(64) NOT NULL,       -- 'state_transition', 'invalid_transition', 'llm_investigation'
    actor VARCHAR(64) NOT NULL,        -- 'GATEWAY', 'RECONCILER', 'AI_INVESTIGATOR', 'HUMAN'
    before_state JSONB,
    after_state JSONB,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

-- 6. Ledger Entries (Double-Entry Bookkeeping)
CREATE TABLE ledger_entries (
    entry_id BIGSERIAL PRIMARY KEY,
    payment_id VARCHAR(64) REFERENCES payments(payment_id),
    account VARCHAR(64) NOT NULL,      -- 'CASH', 'REVENUE', 'SETTLEMENT_RECEIVABLE', 'REFUND_PAYABLE'
    debit BIGINT DEFAULT 0,
    credit BIGINT DEFAULT 0,
    amount BIGINT NOT NULL,
    event_id VARCHAR(64) REFERENCES payment_events(event_id),
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);
```

---

## 5. State Machine & Transitions (`internal/state/state.go`)

### Valid Statuses:
`INITIATED` → `AUTHORIZED` → `CAPTURED` → `SETTLEMENT_PENDING` → `SETTLED`  
Special: `CAPTURED` or `SETTLED` → `REFUNDED`

### Validation Logic:
- `ValidateTransition(current, target)` checks allowed transitions.
- Any illegal transition (e.g. `INITIATED` → `REFUNDED`) is rejected with HTTP `409 Conflict` and written to `audit_log` with action `invalid_transition`.
- Every transition recalculates and verifies:
  $$\text{captured} - \text{refunded} = \text{net\_settled} + \text{outstanding}$$

---

## 6. API Endpoints & Contracts (`internal/api/server.go`)

| Method | Path | Description | Response Codes |
|---|---|---|---|
| `POST` | `/events` | Ingests webhook / transaction event. Checks idempotency, transitions state, logs audit, creates ledger entries. | `202 Accepted`, `200 duplicate_ignored`, `409 Conflict`, `400 Bad Request` |
| `GET` | `/payments/{id}/timeline` | Returns full payment lifecycle: payment row, ordered events, settlements, audit rows, derived double-entry ledger. | `200 OK`, `404 Not Found` |
| `GET` | `/exceptions` | Lists all detected exceptions and discrepancies. | `200 OK` |
| `GET` | `/exceptions/{id}` | Gets details of a specific exception. | `200 OK`, `404 Not Found` |
| `POST` | `/reconcile/{id}` | Triggers immediate reconciliation worker for a payment ID. | `200 OK` (`reconciled: bool, type: string`) |
| `POST` | `/exceptions/{id}/investigate` | Compiles Evidence Bundle from DB, calls AI Investigator with strict guardrails, returns structured forensic finding. | `200 OK` |
| `POST` | `/exceptions/{id}/resolve` | Human resolution of an open exception. | `200 OK` |
| `POST` | `/query` | Safe Natural Language Query endpoint executing parameterized read-only filters over PostgreSQL double-entry audit records. | `200 OK` |
| `GET` | `/metrics` | Returns totals: total payments, open exceptions, at-risk impact amount, reconciliation rate. | `200 OK` |
| `GET` | `/health` | Health check endpoint. | `200 OK` (`status: "OK"`) |

### Example `/events` Payload:
```json
{
  "event_id": "E-101",
  "payment_id": "PAY-1001",
  "source": "GATEWAY",
  "event_type": "CAPTURED",
  "amount": 100000,
  "event_time": "2026-08-22T10:00:00Z",
  "merchant_id": "MERCHANT_RAZOR"
}
```

### Example `/exceptions/{id}/investigate` Response:
```json
{
  "finding": "MISSING_SETTLEMENT",
  "financial_impact": 145000000,
  "likely_cause": "settlement receipt missing for captured payment — ledger variance",
  "evidence": ["E-ENT-1", "E-ENT-2", "E-ENT-3"],
  "recommended_action": "check settlement receipt S and ledger page L — reconcile or raise manual settlement",
  "confidence": "HIGH",
  "can_auto_resolve": false,
  "tokens_used": 380,
  "estimated_cost_usd": 0.00028,
  "model_used": "llama-3.3-70b-versatile",
  "latency_ms": 45,
  "cache_hit": false,
  "simple_explanation": "A customer paid ₹14.50 Lakh, but the bank settlement batch has not arrived. Action: Contact bank settlement clearing desk to re-batch."
}
```

---

## 7. AI Investigator Layer & Anti-Hallucination Guardrails (`internal/ai/`)

### Evidence Bundle Passed to AI:
```go
type EvidenceBundle struct {
    PaymentID   string   `json:"payment_id"`
    Amount      int64    `json:"amount"`
    Events      []string `json:"events"`      // event_ids (E-*)
    Settlements []string `json:"settlements"` // settlement_ids (S-*)
    LedgerIDs   []string `json:"ledger_ids"`  // ledger_ids (L-*)
    Exception   string   `json:"exception"`
}
```

### Structured Investigation Output:
```go
type Investigation struct {
    Finding           string   `json:"finding"`
    FinancialImpact   int64    `json:"financial_impact"`
    LikelyCause       string   `json:"likely_cause"`
    Evidence          []string `json:"evidence"`
    RecommendedAction string   `json:"recommended_action"`
    Confidence        string   `json:"confidence"`
    CanAutoResolve    bool     `json:"can_auto_resolve"`
    TokensUsed        int      `json:"tokens_used,omitempty"`
    EstimatedCostUSD  float64  `json:"estimated_cost_usd,omitempty"`
    ModelUsed         string   `json:"model_used,omitempty"`
    LatencyMs         int64    `json:"latency_ms,omitempty"`
    CacheHit          bool     `json:"cache_hit,omitempty"`
    SimpleExplanation string   `json:"simple_explanation,omitempty"`
}
```

### 4-Layer Guardrails:
1. **Evidence Grounding Validator (`validateGrounding`)**: Every cited ID in `inv.Evidence` must strictly exist in `b.Events`, `b.Settlements`, or `b.LedgerIDs`. Citing entity IDs like `PAY-1001` fails validation.
2. **Numeric & Bounds Validation (`validateInvestigationGuardrails`)**: `financial_impact >= 0` and within payment bounds. `confidence` must be one of `HIGH`, `MEDIUM`, or `LOW`.
3. **Auto-Resolve Safety**: `can_auto_resolve` is only allowed when `confidence == "HIGH"` and finding is a safe duplicate or missing settlement. AI can never auto-execute refunds.
4. **Deterministic Fallback**: On any LLM network failure, JSON unmarshal error, rate limit error, or guardrail failure, the system falls back to `MockInvestigator` which returns a grounded, deterministic verdict.
5. **Rate Limiting**: Built-in token-bucket rate limiter restricts LLM calls to 5 requests per minute.
6. **Audit Trail**: Every request bundle, raw LLM response, error, and timestamp is logged into the `audit_log` table via `Store.LogLLMInteraction`.

### Provider Configuration:
- `LLM_API_KEY`: If key starts with `gsk_`, auto-selects provider `groq`, base URL `https://api.groq.com/openai/v1`, and model `llama-3.3-70b-versatile`.
- If `LLM_PROVIDER=openai`, uses OpenAI base URL and `gpt-4o-mini`.
- If no key provided or `LLM_PROVIDER=mock`, defaults to `MockInvestigator` (offline test compliant).

---

## 8. Five Financial Fault Scenarios (Automated Test Harness)

| Fault # | Scenario | Expected Behavior |
|---|---|---|
| **Fault 1** | **Duplicate CAPTURED Event** | First event returns `202 accepted`. Second identical event/hash returns `200 duplicate_ignored`. Amount & status remain untouched. |
| **Fault 2** | **Missing Settlement (The ₹1,000 Gap)** | Payment is `CAPTURED` but settlement is missing (`actual = 0`). Reconciler flags `MISSING_SETTLEMENT` exception with impact ₹1,000 and cites event IDs. |
| **Fault 3** | **Out-of-Order Webhook** | `REFUNDED` webhook arrives before `CAPTURED`. State machine rejects with `409 Conflict` and writes `invalid_transition` audit row. |
| **Fault 4** | **Provider Timeout & Retry** | Network retry re-sends accepted event with same `event_id`. System safely ignores retry (`200 duplicate_ignored`). |
| **Fault 5** | **Conflicting Settlement Amount** | Settlement batch reports ₹0 while expected was ₹1,000. Reconciler flags `AMOUNT_MISMATCH` with evidence citing settlement batch ID. |

Execute test harness via: `make inject-fault` (or run `scripts/inject.ps1`).

---

## 9. Codebase File Directory

```
hisab/
├── cmd/
│   └── server/
│       └── main.go              # Entrypoint, wires store + bus + reconciler + api + AI
├── internal/
│   ├── ai/
│   │   ├── investigator.go      # EvidenceBundle, Investigation structs & MockInvestigator
│   │   ├── llm.go               # LLMInvestigator, Groq auto-detection, rate-limiter, guardrails
│   │   └── llm_test.go          # Unit tests for provider detection, rate-limiting, guardrails
│   ├── api/
│   │   ├── server.go            # HTTP routes, event ingestion, timeline, investigate handler
│   │   └── server_test.go       # API integration tests (duplicate, 409, timeline, investigate)
│   ├── audit/
│   │   └── audit.go             # Audit trail types
│   ├── bus/
│   │   ├── bus.go               # Event bus interface & NopBus
│   │   ├── kafka.go             # Kafka/Redpanda driver (build tag: kafka)
│   │   └── nokafka.go           # Fallback when kafka build tag is omitted
│   ├── reconcile/
│   │   └── worker.go            # Background ticker worker comparing expected vs actual
│   ├── state/
│   │   ├── state.go             # State machine transition rules & invariant checker
│   │   └── state_test.go        # State machine allowed vs rejected transitions test
│   └── store/
│       ├── store.go             # PG + In-Memory fallback store, audit logging, ledger entries
│       └── store_test.go        # Store tests
├── migrations/
│   └── 0001_init.sql            # Initial PostgreSQL database schema
├── web/
│   └── index.html               # Brutalist React UI (CDN, zero-build, live timeline & demo controls)
├── scripts/
│   └── inject.ps1               # 5-fault injection test script
├── docker-compose.yml           # Postgres 16 + Server + optional Redpanda
├── Makefile                     # make up, make down, make test, make inject-fault
├── DEMO_SCRIPT_5MIN.md          # 5-minute judge pitch & demo presentation script
└── README.md                    # Project overview & documentation
```

---

## 10. Key Developer Commands

```bash
# Start full stack (Server + Postgres)
make up

# Run all unit and integration tests (offline, no keys needed)
make test
# Or: go test ./... -v

# Run the 5 automated financial fault injections
make inject-fault

# Trigger an investigation via curl
curl -X POST http://localhost:8080/exceptions/<exception_id>/investigate

# Run server with Groq API key
$env:LLM_API_KEY="gsk_..."; go run ./cmd/server
```

---

## 11. Complete Interview Answer Key & Technical Deep-Dive

### Q1: What states can a payment be in?
**Valid Lifecycle States:**
1. `INITIATED` — Payment process started
2. `AUTHORIZED` — Bank approved, funds reserved
3. `CAPTURED` — Merchant captured the funds
4. `SETTLEMENT_PENDING` — Waiting for bank settlement batch
5. `SETTLED` — Money reached merchant's bank account (Terminal)
6. `REFUNDED` — Money returned to customer (Terminal)
7. `FAILED` — Payment failed at some stage (Terminal)

```
                    ┌─────────────┐
                    │  INITIATED  │
                    └──────┬──────┘
                           │
              ┌────────────┼────────────┐
              ▼            ▼            ▼
      ┌──────────────┐   ┌────────┐   ┌────────┐
      │ AUTHORIZED   │   │ FAILED │   │(blocked)│
      └──────┬───────┘   └────────┘   └────────┘
             │
    ┌────────┴────────┐
    ▼                 ▼
┌────────┐      ┌───────────┐
│CAPTURED│      │  FAILED   │
└───┬────┘      └───────────┘
    │
    ├──────────────┐
    ▼              ▼
┌──────────────┐  ┌─────────┐
│SETTLEMENT_   │  │REFUNDED │
│PENDING       │  └─────────┘
└──────┬───────┘
       ▼
┌──────────────┐     ┌─────────┐
│   SETTLED    │────▶│REFUNDED │
└──────────────┘     └─────────┘
```

---

### Q2: What happens if you try to refund a payment that's still INITIATED?
- **Behavior:** The state machine rejects the request with HTTP `409 Conflict`.
- **Mechanism:**
  1. `POST /events` arrives with `{"event_type": "REFUNDED", "payment_id": "PAY-xxx"}`.
  2. State machine checks current state: `INITIATED`.
  3. Allowed transitions from `INITIATED` are only `[AUTHORIZED, FAILED]`.
  4. Returns `409 Conflict` and writes an immutable row to `audit_log` with `action="invalid_transition"`.
  5. Payment status remains unchanged, and no ledger entries are created.

---

### Q3: What is the double-entry equation that must always balance?
$$\text{captured} - \text{refunded} = \text{net\_settled} + \text{outstanding}$$
- **Plain English:** Captured revenue minus refunds must strictly equal settled funds plus outstanding receivables.
- **Ledger Invariant:**
$$\sum \text{Debit} = \sum \text{Credit}$$

---

### Q4: What are the 4 guardrail layers?
```
┌─────────────────────────────────────────────────────────────┐
│  LLM RESPONSE enters here ↓                                │
│                                                             │
│  ╔═════════════════════════════════════════════════════╗   │
│  ║ GUARDRAIL 1: EVIDENCE GROUNDING VALIDATOR            ║   │
│  ║ Check: Every cited ID must exist in DB bundle       ║   │
│  ║ (E-* event IDs, S-* settlement IDs, L-* ledger IDs) ║   │
│  ║ FAIL if: AI cites "PAY-1001" or hallucinated ID     ║   │
│  ╚══════════════════════╤═════════════════════════════╝   │
│                          │ PASS                          │
│  ╔══════════════════════╧═════════════════════════════╗   │
│  ║ GUARDRAIL 2: NUMERIC & BOUNDS VALIDATION           ║   │
│  ║ Check: financial_impact >= 0 & <= 2 * payment.Amount║   │
│  ╚══════════════════════╤═════════════════════════════╝   │
│                          │ PASS                          │
│  ╔══════════════════════╧═════════════════════════════╗   │
│  ║ GUARDRAIL 3: CONFIDENCE WHITELIST                 ║   │
│  ║ Check: response.Confidence ∈ {HIGH, MEDIUM, LOW}    ║   │
│  ╚══════════════════════╤═════════════════════════════╝   │
│                          │ PASS                          │
│  ╔══════════════════════╧═════════════════════════════╗   │
│  ║ GUARDRAIL 4: AUTO-RESOLVE SAFETY                  ║   │
│  ║ Check: can_auto_resolve only when HIGH confidence   ║   │
│  ║ BLOCKED: AI can NEVER execute state mutations       ║   │
│  ╚═════════════════════════════════════════════════════╝   │
│                          │ ALL PASSED                   │
│                          ▼                              │
│               Return grounded finding                   │
│                                                             │
│  ANY FAILURE → Fallback to MockInvestigator (deterministic)│
└─────────────────────────────────────────────────────────────┘
```

---

### Q5: When does MockInvestigator get used instead of real LLM?
| Scenario | Uses MockInvestigator? | Reason |
|---|---|---|
| No API key provided | ✅ YES | `LLM_API_KEY` is empty |
| `LLM_PROVIDER=mock` | ✅ YES | Explicitly configured |
| LLM timeout / network fail | ✅ YES | Request exceeds timeout |
| JSON parse / schema error | ✅ YES | LLM returned malformed JSON |
| Rate limit hit | ✅ YES | Token-bucket limit (5 req/min) exceeded |
| Guardrail failure | ✅ YES | Any of 4 layers failed (e.g. phantom ID cited) |

---

### Q6: Walkthrough of `POST /events` receiving a `CAPTURED` webhook
1. **Validation:** Checks required fields, timestamp validity, and positive amount.
2. **Idempotency Check:** Computes SHA256 payload hash and checks `(event_id, payload_hash)`. If duplicate, returns `200 duplicate_ignored` with no state mutation.
3. **Fetch State & Lock:** Loads current payment state with `SELECT ... FOR UPDATE`.
4. **Transition Validation:** Ensures `AUTHORIZED` → `CAPTURED` is valid.
5. **Database Transaction:**
   - Updates `payments` status to `CAPTURED`.
   - Inserts row into `payment_events`.
   - Creates double-entry ledger rows: `DR Cash / CR Revenue`.
   - Writes immutable audit entry into `audit_log`.

---
*End of Context Document. Feed this to any AI agent to immediately begin development, refactoring, or feature additions.*

