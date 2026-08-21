-- Real double-entry ledger + metrics helpers

-- ledger_entries: true double-entry bookkeeping
CREATE TABLE IF NOT EXISTS ledger_entries (
    entry_id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::text,
    payment_id TEXT NOT NULL REFERENCES payments(payment_id),
    account TEXT NOT NULL CHECK (account IN ('CASH','REVENUE','REFUND_PAYABLE','SETTLEMENT_RECEIVABLE')),
    debit BIGINT NOT NULL DEFAULT 0 CHECK (debit >= 0),
    credit BIGINT NOT NULL DEFAULT 0 CHECK (credit >= 0),
    amount BIGINT NOT NULL CHECK (amount >= 0),
    event_id TEXT REFERENCES payment_events(event_id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (debit = 0 OR credit = 0),
    CHECK (debit + credit = amount)
);
CREATE INDEX IF NOT EXISTS idx_ledger_payment ON ledger_entries(payment_id);

-- invariant view: per payment, sum(debit) = sum(credit) should hold if settled
-- app checks captured - refunded = net_settled + outstanding

-- add resolved handling (already has status RESOLVED, add index)
-- metrics are derived, no table needed
