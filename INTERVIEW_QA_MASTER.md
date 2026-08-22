# 📚 HISAB — Complete Interview & Technical Deep-Dive Answer Key

> **Target:** Razorpay AI Buildathon — Track 04 (AI Finance Controller)  
> **Master Reference:** 15 Complete Answers (Easy, Medium, Hard)  
> **Core Principle:** Deterministic Go + PostgreSQL owns financial truth; AI investigates read-only evidence.

---

## 🟢 EASY QUESTIONS

---

### Q1: What states can a payment be in?

```
┌─────────────────────────────────────────────────────────────┐
│  7 VALID PAYMENT STATES:                                    │
│                                                             │
│  1. INITIATED          — Payment creation initialized       │
│  2. AUTHORIZED         — Bank authorized & funds reserved   │
│  3. CAPTURED           — Merchant captured the funds        │
│  4. SETTLEMENT_PENDING — Settlement batch generated         │
│  5. SETTLED            — Payout credited to merchant (TERM) │
│  6. REFUNDED           — Money returned to customer (TERM)  │
│  7. FAILED             — Transaction failed (TERMINAL)      │
└─────────────────────────────────────────────────────────────┘
```

**State Transition Tree:**
```
                    ┌─────────────┐
                    │  INITIATED  │
                    └──────┬──────┘
                           │
              ┌────────────┼────────────┐
              ▼            ▼            ▼
      ┌──────────────┐   ┌────────┐   ┌────────┐
      │  AUTHORIZED  │   │ FAILED │   │(blocked)│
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
- **Terminal States:** `SETTLED`, `REFUNDED`, `FAILED` (no further outbound transitions permitted).

---

### Q2: What happens if you try to refund a payment that's still INITIATED?

1. **State Machine Interception:** In `internal/state/state.go`, `ValidateTransition("INITIATED", "REFUNDED")` checks the whitelist. `INITIATED` only allows `[AUTHORIZED, FAILED]`.
2. **HTTP 409 Conflict:** The API handler immediately aborts and returns HTTP `409 Conflict` (`"invalid_transition: cannot transition from INITIATED to REFUNDED"`).
3. **Audit Row Written:** An audit record is persisted:
   ```json
   {
     "action": "invalid_transition",
     "actor": "GATEWAY",
     "before_state": {"status": "INITIATED"},
     "after_state": {"status": "REFUNDED"},
     "reason": "illegal transition rejected by state machine"
   }
   ```
4. **Zero State Mutation:** The payment record in PostgreSQL remains `INITIATED`, and **no debits or credits** are posted to the double-entry ledger.

---

### Q3: What's the double-entry equation that must always balance?

$$\text{captured} - \text{refunded} = \text{net\_settled} + \text{outstanding}$$

- **Plain English:** Captured customer revenue minus processed refunds must strictly equal settled funds deposited into the merchant account plus outstanding unsettled receivables.
- **Ledger Invariant:**
$$\sum \text{Debit} = \sum \text{Credit}$$
Every financial lifecycle transition creates equal and balancing double-entry accounting entries. If either invariant breaks in test or production, the system raises an immediate variance exception.

---

### Q4: What are the 4 guardrail layers?

```
┌─────────────────────────────────────────────────────────────┐
│  LLM RESPONSE enters here ↓                                │
│                                                             │
│  ╔═════════════════════════════════════════════════════╗   │
│  ║ LAYER 1: EVIDENCE GROUNDING VALIDATOR                ║   │
│  ║ • Every cited ID in inv.Evidence MUST exist in DB   ║   │
│  ║   bundle (E-* event IDs, S-* settlement IDs, L-*).  ║   │
│  ║ • Reject entity IDs (like PAY-1001) or hallucinations║  │
│  ╚══════════════════════╤═════════════════════════════╝   │
│                          │ PASS                          │
│  ╔══════════════════════╧═════════════════════════════╗   │
│  ║ LAYER 2: NUMERIC BOUNDS & SANITY INTEGRITY          ║   │
│  ║ • financial_impact >= 0                             ║   │
│  ║ • financial_impact <= payment.Amount (capped)       ║   │
│  ╚══════════════════════╤═════════════════════════════╝   │
│                          │ PASS                          │
│  ╔══════════════════════╧═════════════════════════════╗   │
│  ║ LAYER 3: CONFIDENCE ENUM WHITELIST                  ║   │
│  ║ • inv.Confidence ∈ {"HIGH", "MEDIUM", "LOW"}        ║   │
│  ║ • Rejects unstructured confidence scores            ║   │
│  ╚══════════════════════╤═════════════════════════════╝   │
│                          │ PASS                          │
│  ╔══════════════════════╧═════════════════════════════╗   │
│  ║ LAYER 4: AUTO-RESOLVE SAFETY GATES                  ║   │
│  ║ • can_auto_resolve ONLY allowed when HIGH confidence║   │
│  ║   AND safe duplicate / missing finding.             ║   │
│  ║ • AI has ZERO permissions to execute refunds/writes.║   │
│  ╚═════════════════════════════════════════════════════╝   │
│                          │ ALL PASSED                   │
│                          ▼                              │
│               Return Grounded Investigation              │
│                                                             │
│  ANY FAILURE → Fallback to MockInvestigator (deterministic)│
└─────────────────────────────────────────────────────────────┘
```

---

### Q5: When does MockInvestigator get used instead of real LLM?

The deterministic `MockInvestigator` is automatically triggered under any of these 7 conditions:
1. **Missing Keys:** `LLM_API_KEY` is empty or unset.
2. **Explicit Config:** `LLM_PROVIDER=mock`.
3. **API Timeout:** Real LLM API call exceeds timeout (>30s).
4. **Rate Limit Hit:** In-memory token bucket exceeds 5 req/min.
5. **Malformed JSON:** Model returns markdown syntax errors or unparseable JSON.
6. **Guardrail Violation:** Model invents phantom primary keys or cites invalid IDs.
7. **Provider Outage:** Remote upstream returns HTTP 5xx or connection error.

---

## 🟡 MEDIUM QUESTIONS

---

### Q6: Walk me through what happens when POST /events receives a CAPTURED webhook

```
1. INGESTION & PARSING
   POST /events arrives:
   {"event_id":"E-201","payment_id":"PAY-1001","source":"GATEWAY",
    "event_type":"CAPTURED","amount":100000,"event_time":"2026-08-22T10:00:00Z"}

2. IDEMPOTENCY CHECK
   Compute SHA256(payload). Query:
   SELECT event_id, payload_hash FROM payment_events WHERE event_id = 'E-201';
   → If found and hash matches: Return HTTP 200 {status: "duplicate_ignored"} (No mutation).

3. ROW-LEVEL LOCK & STATE VALIDATION
   BEGIN TRANSACTION;
   SELECT status FROM payments WHERE payment_id = 'PAY-1001' FOR UPDATE;
   ValidateTransition("AUTHORIZED", "CAPTURED") → Valid.

4. TRANSACTIONAL MUTATION
   a. UPDATE payments SET status = 'CAPTURED', updated_at = NOW() WHERE payment_id = 'PAY-1001';
   b. INSERT INTO payment_events (event_id, payment_id, source, event_type, amount, payload_hash, event_time) ...;
   c. INSERT INTO ledger_entries (entry_id, payment_id, account, debit, credit, amount, event_id)
      VALUES ('L-DR-1', 'PAY-1001', 'CASH', 100000, 0, 100000, 'E-201'),
             ('L-CR-1', 'PAY-1001', 'REVENUE', 0, 100000, 100000, 'E-201');
   d. INSERT INTO audit_log (action, actor, before_state, after_state, ...)
      VALUES ('state_transition', 'GATEWAY', '{"status":"AUTHORIZED"}', '{"status":"CAPTURED"}', ...);
   COMMIT;

5. RESPONSE
   Return HTTP 202 Accepted {"status":"accepted","payment_id":"PAY-1001"}.
```

---

### Q7: How does the reconciler detect a MISSING_SETTLEMENT?

1. **Scheduled / On-Demand Execution:** The worker runs periodically (every 10s) or on `POST /reconcile/:id`.
2. **Payment Scan:** Queries all payments where `status IN ('CAPTURED', 'SETTLEMENT_PENDING')`.
3. **Settlement Comparison:** For each payment:
   - Queries `settlements WHERE payment_id = $1`.
   - If **0 settlement records exist**, or if `settlements.actual_amount == 0` while `expected_amount > 0`:
4. **Exception Generation:** Creates an exception in `exceptions` table:
   - `type`: `MISSING_SETTLEMENT`
   - `financial_impact`: `payments.amount` (e.g. ₹14,50,000.00)
   - `evidence_ids`: `["E-INIT", "E-AUTH", "E-CAPT"]` (all event IDs that proved capture)
   - `status`: `OPEN`

---

### Q8: What's in an EvidenceBundle?

An `EvidenceBundle` is a strictly read-only, sanitized financial artifact compiled by Go from PostgreSQL:

```go
type EvidenceBundle struct {
    PaymentID   string   `json:"payment_id"`   // e.g. "PAY-ENT-8841"
    Amount      int64    `json:"amount"`       // in paise (e.g. 145000000 = ₹14.5L)
    Events      []string `json:"events"`       // Raw DB Primary Keys: ["E-101", "E-102", "E-103"]
    Settlements []string `json:"settlements"`  // Settlement Primary Keys: ["S-201"] or empty
    LedgerIDs   []string `json:"ledger_ids"`   // Double-entry Journal Keys: ["L-301", "L-302"]
    Exception   string   `json:"exception"`    // e.g. "EXC-MISSING-SETTLEMENT-1"
}
```

> **The Rule:** The AI is instructed: *"Allowed evidence IDs (cite ONLY these): [E-101, E-102, L-301]. DO NOT cite payment_id as evidence."*

---

### Q9: How does cache key generation work?

1. **Signature Formulation:** In `internal/ai/llm.go`, the cache key represents the deterministic financial state of the evidence bundle:
   ```go
   sigKey := fmt.Sprintf("%s:%d:%d:%d", 
       bundle.PaymentID, 
       bundle.Amount, 
       len(bundle.Events), 
       len(bundle.Settlements),
   )
   ```
2. **Thread-Safe Lookup:** Evaluated against an in-memory `sync.RWMutex` protected map (`patternCache`).
3. **Cache Hit Result:** If an identical pattern was already investigated, returns in **1ms for $0.00** (`cache_hit: true`), bypassing the remote LLM API entirely and eliminating redundant token costs.

---

### Q10: Why is SQL injection impossible in your NL query endpoint?

1. **No Raw String Concatenation:** `POST /query` does **NOT** ask the LLM to write raw SQL strings like `"SELECT * FROM ..."` that are passed to `db.Exec()`.
2. **Safe Intent Parser:** The endpoint parses plain English queries using intent tokenization:
   - *"Show gaps over 10 lakh"* $\rightarrow$ maps to parameterized variable `minImpact = 100000000`.
   - *"Missing settlements"* $\rightarrow$ maps to type filter `Type == "MISSING_SETTLEMENT"`.
   - *"Total at risk"* $\rightarrow$ aggregates `SUM(financial_impact)`.
3. **Read-Only In-Memory / Parameterized Execution:** All database queries are static, prepared `SELECT` statements. State mutation (`DROP`, `INSERT`, `UPDATE`) is mathematically impossible.

---

## 🔴 HARD QUESTIONS

---

### Q11: If two identical webhooks arrive simultaneously, what prevents race conditions?

Hisab employs **three defensive layers** against concurrent webhook execution:

```
Webhook A (Goroutine 1) ──┐
                          ├──► [Layer 1: In-Memory Mutex Deduplication]
Webhook B (Goroutine 2) ──┘        │
                                   ▼
                             [Layer 2: PostgreSQL SELECT ... FOR UPDATE Lock]
                                   │
                                   ▼
                             [Layer 3: UNIQUE Constraint (event_id, payload_hash)]
```

1. **Layer 1 (Row-Level Locking):** In PostgreSQL, `SELECT status FROM payments WHERE payment_id = $1 FOR UPDATE` locks the row. Goroutine 2 blocks until Goroutine 1 completes.
2. **Layer 2 (Unique Constraint):** `payment_events` has a database-level `UNIQUE (event_id)` constraint and `payload_hash` verification.
3. **Result:** Goroutine 1 commits the event. Goroutine 2 unblocks, queries `payment_events`, discovers the existing `event_id` and matching hash, and returns `200 duplicate_ignored` with zero double-entry mutation.

---

### Q12: What happens to ledger entries during a REFUND?

Double-entry accounting prohibits deleting or altering historical entries. When a `REFUNDED` webhook arrives:

1. **State Transition Check:** Validates that current state is `CAPTURED` or `SETTLED`.
2. **Balancing Journal Entries Posted:**
   - Debit: `REFUND_PAYABLE` or `REVENUE` (₹1,00,000)
   - Credit: `CASH` or `SETTLEMENT_RECEIVABLE` (₹1,00,000)
3. **Invariant Check:**
   $$\text{captured (10L)} - \text{refunded (1L)} = \text{net\_settled (8.5L)} + \text{outstanding (0.5L)}$$
   $$\text{₹9,00,000} = \text{₹9,00,000} \quad (\text{BALANCED})$$
4. **Audit Log Row:** Sealed with before/after state and reference to refund event `E-REF-01`.

---

### Q13: How would you add a new exception type (e.g., FRAUD_SUSPECTED)?

1. **Step 1: Define Constants & State Machine Rule (`internal/state/state.go`):**
   Add exception enum `EXCEPTION_FRAUD_SUSPECTED`.
2. **Step 2: Add Detection Rule in Reconciler (`internal/reconcile/worker.go`):**
   ```go
   // If payment amount > ₹5,00,000 and velocity > 3 transactions in 10s
   if p.Amount > 50000000 && isHighVelocity(p.MerchantID) {
       w.Store.CreateException(ctx, p.PaymentID, "FRAUD_SUSPECTED", p.Amount, 
           "High-value velocity anomaly detected", eventIDs)
   }
   ```
3. **Step 3: Update LLM Prompt System Rules (`internal/ai/llm.go`):**
   Add `FRAUD_SUSPECTED` to allowed finding types with grounding instructions to cite velocity event IDs.
4. **Step 4: Add UI Color-Coding (`web/index.html`):**
   Map `FRAUD_SUSPECTED` to a high-contrast badge (e.g. Purple `.badge.fraud`).

---

### Q14: What's the time complexity of your reconciliation worker?

- **Current Implementation:** $\mathcal{O}(N)$ where $N$ is the number of unsettled/open folios in the current batch.
  - Queries `SELECT * FROM payments WHERE status IN ('CAPTURED', 'SETTLEMENT_PENDING')`.
  - Performs indexed primary-key lookups `SELECT * FROM settlements WHERE payment_id = $1` ($\mathcal{O}(1)$ with PostgreSQL B-Tree indexes).
- **Space Complexity:** $\mathcal{O}(K)$ where $K$ is batch size in memory.
- **Optimization:** We use chunked batching (`LIMIT 500`) with cursor pagination, ensuring constant memory overhead regardless of total database size.

---

### Q15: How would you scale this to 10,000 transactions/second?

```
                        10,000 req/sec Webhooks
                                  │
                                  ▼
                   ┌──────────────────────────────┐
                   │  Go Edge Ingestion (Stateless)│
                   └──────────────┬───────────────┘
                                  │
                  (Partition Key: merchant_id)
                                  ▼
                   ┌──────────────────────────────┐
                   │   Redpanda / Kafka Topics    │
                   │ (128 Partitions, In-Order)   │
                   └──────────────┬───────────────┘
                                  │
                                  ▼
                   ┌──────────────────────────────┐
                   │  Parallel Consumer Workers   │
                   └──────────────┬───────────────┘
                                  │
                                  ▼
                   ┌──────────────────────────────┐
                   │ PostgreSQL Sharded Cluster   │
                   │ (Citus / PgBouncer Pooling)  │
                   └──────────────────────────────┘
```

1. **Decoupled Ingestion via Redpanda:** Ingestion writes directly to partitioned Kafka/Redpanda topics partitioned by `merchant_id` (guaranteeing in-order delivery per merchant).
2. **Connection Pooling & Read Replicas:** Deploy `PgBouncer` with transaction pooling to handle thousands of concurrent client connections. Read queries (`GET /timeline`, `GET /metrics`) routed to read replicas.
3. **Sharding by Merchant ID:** Shard the `payments`, `payment_events`, and `ledger_entries` tables horizontally using `Citus` or hash-partitioning.
4. **Asynchronous LLM Batching:** LLM investigations are offloaded to an asynchronous Redis/SQS queue with worker pools, leveraging Groq's high-throughput LPU endpoints (500+ tokens/sec) and the in-memory signature cache.
