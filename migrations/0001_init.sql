-- Hisab initial schema
-- 5 tables: payments, payment_events, settlements, exceptions, audit_log

CREATE EXTENSION IF NOT EXISTS "pgcrypto";

-- payments
CREATE TABLE payments (
    payment_id TEXT PRIMARY KEY,
    merchant_id TEXT NOT NULL,
    amount BIGINT NOT NULL CHECK (amount >= 0),
    currency TEXT NOT NULL DEFAULT 'INR',
    status TEXT NOT NULL CHECK (status IN ('INITIATED','AUTHORIZED','CAPTURED','SETTLEMENT_PENDING','SETTLED','REFUNDED','FAILED')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- payment_events (idempotency + ordering)
CREATE TABLE payment_events (
    event_id TEXT PRIMARY KEY,
    payment_id TEXT NOT NULL REFERENCES payments(payment_id),
    source TEXT NOT NULL CHECK (source IN ('GATEWAY','MERCHANT','SETTLEMENT','LEDGER')),
    event_type TEXT NOT NULL CHECK (event_type IN ('INITIATED','AUTHORIZED','CAPTURED','SETTLEMENT_PENDING','SETTLED','REFUNDED','FAILED')),
    amount BIGINT NOT NULL,
    event_time TIMESTAMPTZ NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    payload_hash TEXT NOT NULL,
    raw_payload JSONB,
    UNIQUE (payload_hash)
);
CREATE INDEX idx_payment_events_payment_id ON payment_events(payment_id);
CREATE INDEX idx_payment_events_event_time ON payment_events(event_time);

-- settlements
CREATE TABLE settlements (
    settlement_id TEXT PRIMARY KEY,
    payment_id TEXT NOT NULL REFERENCES payments(payment_id),
    expected_amount BIGINT NOT NULL,
    actual_amount BIGINT NOT NULL DEFAULT 0,
    status TEXT NOT NULL CHECK (status IN ('PENDING','SETTLED','MISSING','MISMATCH')),
    settled_at TIMESTAMPTZ
);

-- exceptions
CREATE TABLE exceptions (
    exception_id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::text,
    payment_id TEXT NOT NULL REFERENCES payments(payment_id),
    type TEXT NOT NULL CHECK (type IN ('MISSING_SETTLEMENT','AMOUNT_MISMATCH','STATE_CONFLICT','DUPLICATE_IGNORED','INVALID_TRANSITION')),
    financial_impact BIGINT NOT NULL DEFAULT 0,
    status TEXT NOT NULL CHECK (status IN ('OPEN','INVESTIGATING','RESOLVED','REQUIRES_HUMAN')),
    reason TEXT NOT NULL,
    evidence_ids JSONB NOT NULL DEFAULT '[]',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    resolved_at TIMESTAMPTZ
);
CREATE INDEX idx_exceptions_payment_id ON exceptions(payment_id);
CREATE INDEX idx_exceptions_status ON exceptions(status);

-- audit_log (append only)
CREATE TABLE audit_log (
    audit_id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::text,
    entity_id TEXT NOT NULL,
    action TEXT NOT NULL,
    actor TEXT NOT NULL,
    before_state JSONB,
    after_state JSONB,
    timestamp TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_audit_log_entity_id ON audit_log(entity_id);

-- invariant helper view (optional)
-- captured - refunded = net_settled + outstanding
