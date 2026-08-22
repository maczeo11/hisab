# 🎬 HISAB — Complete 5-Minute Video Recording Blueprint & Teleprompter Script

> **Target:** Razorpay AI Buildathon — Track 04 (AI Finance Controller)  
> **Total Duration:** Exactly 5 Minutes (300 Seconds)  
> **Key Hook:** The ₹14.5 Lakh Enterprise Discrepancy & Evidence-Grounded AI Investigation  

---

## ⏱️ Video Timeline at a Glance

```
┌─────────────────────────────────────────────────────────────┐
│  MINUTE 1 (0:00 - 1:00) : THE HOOK & DRAMA                  │
│  → Opening visual shock: ₹14,50,000 MISSING                 │
│  → The problem: 1.5%–3.8% revenue leakage across gateways   │
├─────────────────────────────────────────────────────────────┤
│  MINUTE 2 (1:00 - 2:00) : ARCHITECTURE & MODEL PIPELINE     │
│  → Deterministic Go + PostgreSQL owns truth                 │
│  → Read-only AI Investigator (Groq / DeepSeek / OpenAI)     │
├─────────────────────────────────────────────────────────────┤
│  MINUTE 3 (2:00 - 3:20) : LIVE DEMO ⭐ (The Visual Climax) │
│  → Radar Scanner animation in action                        │
│  → Inject ₹14.5L Missing Settlement gap                     │
│  → Trigger AI Investigation → Evidence IDs cited            │
│  → Show Idempotency (200) & State Protection (409)          │
├─────────────────────────────────────────────────────────────┤
│  MINUTE 4 (3:20 - 4:15) : TECHNICAL DEPTH & GUARDRAILS      │
│  → 4-Layer anti-hallucination validation code               │
│  → Live 13/13 passing tests terminal run                    │
│  → Automated 5-fault injection test harness                 │
├─────────────────────────────────────────────────────────────┤
│  MINUTE 5 (4:15 - 5:00) : WHAT BROKE & POWER CLOSE          │
│  → Real bug: Out-of-order refund webhooks & PK grounding    │
│  → High-impact final closing statement                      │
└─────────────────────────────────────────────────────────────┘
```

---

## 🎙️ Complete Word-For-Word Teleprompter Script

---

### ⏱️ MINUTE 1: THE HOOK (0:00 – 1:00)
**Visual Setup:** Screen share on the Hisab Dashboard (`http://localhost:8080`).  
**Mouse Action:** Hover over the big red metric card showing **"AT RISK: ₹14,50,000.00"**.

#### 🗣️ Spoken Words:
> *"A customer pays ₹14.5 lakh. The payment gateway returns `SUCCESS`. The merchant backend marks it as `CAPTURED`. But three days later, the bank settlement batch arrives with ₹0.*
> 
> *Where did the ₹14.5 lakh go?*
> 
> *Every single month, digital businesses lose between **1.5% and 3.8% of their gross revenue** to silent payment state desynchronization. Finance operations teams spend 40 hours at month-end cross-referencing messy CSV dumps across gateways, merchant backends, bank payouts, and internal ledgers.*
> 
> *Existing tools either rely on brittle manual spreadsheets or reckless LLM bots that hallucinate refunds and corrupt financial records.*
> 
> *I built **Hisab**—an invariant-driven Payment State Controller where deterministic Go and PostgreSQL own the financial truth, and AI acts strictly as an evidence-grounded forensic auditor that proves every finding with database primary keys."*

---

### ⏱️ MINUTE 2: THE ARCHITECTURE (1:00 – 2:00)
**Visual Setup:** Switch to a slide or split-screen showing the System Architecture Pipeline.

#### 🗣️ Spoken Words:
> *"Here is the core design philosophy behind Hisab: **Deterministic code owns the money. AI only reads evidence—it NEVER mutates balances.**"
> 
> *(Point to Webhook Ingestion & State Machine on diagram)*
> *"When webhooks arrive, we verify SHA256 payload hashes and enforce idempotency at the database level. Next, our Go state machine validates the lifecycle: `INITIATED -> AUTHORIZED -> CAPTURED -> SETTLED`. If an illegal transition happens—like a refund arriving before a capture—Go rejects it with `409 Conflict` and seals an immutable audit row.*
> 
> *(Point to Double-Entry Ledger & Reconciler)*
> *"Our background reconciler continuously verifies our double-entry ledger invariant:*  
> $$\text{captured} - \text{refunded} = \text{net\_settled} + \text{outstanding}$$
> 
> *When a discrepancy occurs, Hisab compiles an **Evidence Bundle** of raw database primary keys—Event IDs (`E-101`), Settlement IDs (`S-202`), and Ledger IDs (`L-303`).*
> 
> *We support ultra-fast, cost-effective models like **Groq (Llama 3.3)** and **DeepSeek V3**, with OpenAI fallback, giving sub-100ms investigations for fractions of a cent."*

---

### ⏱️ MINUTE 3: THE LIVE DEMO (2:00 – 3:20) ⭐
**Visual Setup:** Browser at `http://localhost:8080`. Clean dashboard with 0 exceptions.

#### 🗣️ Spoken Words & Actions:

1. **(2:00 – 2:20) Injecting the ₹14.5L Gap:**
   > *(Click button: `⚡ ₹14.5L GAP (MISSING)`)*  
   > *"Let's simulate a real enterprise failure scenario. I click **₹14.5L GAP**. Watch the live radar scanner activate..."*  
   > *(Point to sweeping red radar beam)*  
   > *"The gateway captured ₹14,50,000, but no settlement batch was received. The reconciler catches this immediately and flags an `OPEN` exception with ₹14.5 Lakh at risk."*

2. **(2:20 – 2:55) Triggering AI Investigation:**
   > *(Click button: `🔍 INVESTIGATE` on the exception card)*  
   > *"Now, let's trigger the AI Investigator. Look at the **AI Decision Block**:*  
   > - **Finding:** `MISSING_SETTLEMENT`  
   > - **Financial Impact:** `₹14,50,000.00`  
   > - **Confidence:** `HIGH`  
   > - **Cited Evidence:** `["E-ENT-1", "E-ENT-2", "E-ENT-3"]`  
   > - **Recommended Action:** Check settlement receipt and ledger page L to raise manual reconciliation.  
   > 
   > *Notice: No hallucinated amounts, no generic chatbot fluff. Every single claim is backed by real database primary keys."*

3. **(2:55 – 3:20) Idempotency & Out-of-Order Webhook Protection:**
   > *(Click button: `⧉ DUPLICATE`)*  
   > *"What happens when a network retry sends the same webhook twice? Result: `200 duplicate_ignored`. Zero double-credits.*  
   > *(Click button: `↯ OUT-OF-ORDER`)*  
   > *"What if a refund arrives before capture? Result: `409 Conflict` rejected, with a sealed audit trail row. Production-ready resilience from day one."*

---

### ⏱️ MINUTE 4: TECH DEPTH & GUARDRAILS (3:20 – 4:15)
**Visual Setup:** Split-screen: VS Code showing `validateGrounding()` in Go on left, Terminal on right.

#### 🗣️ Spoken Words & Actions:

1. **(3:20 – 3:45) Guardrail Code Walkthrough:**
   > *(Highlight `validateInvestigationGuardrails` in `internal/ai/llm.go`)*  
   > *"A hallucinated sentence in a chatbot is annoying. A hallucinated number in a financial ledger is catastrophic.*  
   > *We enforced 4 strict guardrails in Go:*  
   > *1. **Evidence Grounding Validator:** The LLM is strictly forbidden from citing entity IDs like `PAY-1001`. It can only cite database primary keys from the evidence bundle. If it invents a single ID, validation fails instantly.*  
   > *2. **Deterministic Fallback:** If the LLM errors, exceeds our token-bucket rate limit (5 req/min), or hallucinates, the system automatically falls back to our deterministic rule engine.*  
   > *3. **Audit Trail:** Every prompt and LLM response is persisted in PostgreSQL's `audit_log` table."*

2. **(3:45 – 4:15) Running Tests Live in Terminal:**
   > *(In terminal, run: `go test ./... -v`)*  
   > *"Here is our test suite: **13/13 test suites passing** across state transitions, mathematical invariants, guardrails, rate limiting, and API routes.*  
   > *(Run: `make inject-fault`)*  
   > *"And here is our automated 5-fault injection suite: 5 out of 5 financial failure scenarios passed cleanly."*

---

### ⏱️ MINUTE 5: WHAT BROKE & CLOSING (4:15 – 5:00)
**Visual Setup:** Camera on you or clean slide titled *"What Broke During Development & What We Learned"*.

#### 🗣️ Spoken Words:

> *"Let me be completely honest about what broke during development, because financial edge cases are brutal.*
> 
> *During our initial build, I tested a simulated gateway sending a `REFUNDED` webhook before the `CAPTURED` webhook due to network latency. The original prototype accepted it and created a refund on an un-captured transaction—completely breaking our ledger invariant balance.*
> 
> *To fix it, I designed an explicit finite state machine with `ValidateTransition()`. Now, any out-of-order transition is rejected with `409 Conflict`, creates an audit log entry for human review, and keeps the ledger 100% mathematically balanced.*
> 
> *Second, in early prompts, the LLM kept hallucinating `PAY-1001` as its evidence. I rewrote the grounding layer with hard boundary validators that force the model to cite only database event IDs or return `INSUFFICIENT_EVIDENCE`.*
> 
> *(Power Close — look directly into the camera)*  
> *Hisab proves how AI should work in finance: **deterministic code owns the truth, AI provides explainable forensics, and every claim is proven with evidence you can trust.***
> 
> *I'm Bhanu, and I'm ready to build the future of AI finance controllers at Razorpay. Thank you!"*

---

## 🎯 Razorpay Judge Q&A Preparation Cheat-Sheet

| Tough Judge Question | Your Razor-Sharp Answer |
|---|---|
| **"What states can a payment be in?"** | *"7 states: `INITIATED`, `AUTHORIZED`, `CAPTURED`, `SETTLEMENT_PENDING`, `SETTLED`, `REFUNDED`, `FAILED`. Terminal states are `SETTLED`, `REFUNDED`, and `FAILED`."* |
| **"What happens if you try to refund a payment that's still INITIATED?"** | *"The state machine rejects it with HTTP `409 Conflict` and writes an `invalid_transition` audit row. Payment status remains unchanged and no ledger entries are created—preventing refunding uncaptured money."* |
| **"What is your double-entry mathematical invariant?"** | *"$\text{captured} - \text{refunded} = \text{net\_settled} + \text{outstanding}$ and $\sum \text{Debit} = \sum \text{Credit}$. If this invariant breaks, our automated test suite fails."* |
| **"How do the 4 guardrail layers work?"** | *"Layer 1: Primary key grounding (`E-*`, `S-*`, `L-*`). Layer 2: Numeric bounds & impact check. Layer 3: Confidence enum whitelist. Layer 4: Auto-resolve restricted to safe duplicate/missing cases. Any violation drops into deterministic fallback."* |
| **"Why not just let the AI automatically resolve and refund the money?"** | *"Because LLMs are probabilistic, but money is deterministic. AI in finance must be an investigator, not a state-mutator. Hisab uses AI to find the evidence and recommend action, while state mutation requires human approval or strict deterministic rules."* |
| **"When does MockInvestigator get triggered?"** | *"When API keys are missing, on LLM timeout (>5s), JSON parse errors, rate limit exceeded (>5 req/min), or guardrail grounding failures."* |
| **"How do you prevent double-credits on duplicate webhooks?"** | *"Dual-layer idempotency: in-memory lookup + PostgreSQL unique constraint on `(event_id, payload_hash)`. Duplicate webhooks return `200 duplicate_ignored` with zero ledger mutation."* |
| **"Why not use LangChain or an agent framework?"** | *"Frameworks add unnecessary latency, opaque abstractions, and dependency bloat. We wrote clean, idiomatic Go with standard libraries and `pgx/v5`. The entire binary builds in 37MB with sub-50MB RAM usage."* |

---

## 🎬 Recording Day Checklist

- [ ] Run `make up` and check `http://localhost:8080` is live.
- [ ] Open terminal in full screen with large font size (`Ctrl + +`).
- [ ] Open browser in full screen (`F11` or clean window with no bookmarks bar).
- [ ] Microphone check: Clear audio, no background hum.
- [ ] Practice the 4 clicks in Minute 3:
  1. Click `⚡ ₹14.5L GAP (MISSING)`
  2. Click `🔍 INVESTIGATE`
  3. Toggle `👔 BUSINESS MODE (ELI5)`
  4. Click `⧉ DUPLICATE`
- [ ] Set a 5-minute timer on your phone while recording to keep exact pace.

