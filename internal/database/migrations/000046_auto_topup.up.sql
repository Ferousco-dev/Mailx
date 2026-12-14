-- Automatic top-up (DEC-285): opt-in, OFF by default, owner-only.
-- "When the balance falls below below_cents, charge the saved card
-- amount_cents, never more than monthly_cap_cents in 30 days." Reuses the
-- encrypted saved card from 000033 (paystack_auth_*).
ALTER TABLE tenants
    ADD COLUMN auto_topup BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN auto_topup_below_cents BIGINT NOT NULL DEFAULT 500
        CHECK (auto_topup_below_cents BETWEEN 100 AND 50000),
    ADD COLUMN auto_topup_amount_cents BIGINT NOT NULL DEFAULT 2000
        CHECK (auto_topup_amount_cents BETWEEN 1000 AND 100000),
    ADD COLUMN auto_topup_monthly_cap_cents BIGINT NOT NULL DEFAULT 10000
        CHECK (auto_topup_monthly_cap_cents BETWEEN 1000 AND 500000),
    -- A top-up must lift the balance above the trigger, and one top-up must
    -- fit in the monthly cap.
    ADD CONSTRAINT tenants_auto_topup_sane CHECK (
        auto_topup_below_cents < auto_topup_amount_cents
        AND auto_topup_amount_cents <= auto_topup_monthly_cap_cents);

-- One row per MailX-initiated top-up charge (audit log and the claim).
-- reference is sent to Paystack and is also the billing_payments key, so the
-- webhook and the ticker applying the same charge collapse to one.
CREATE TABLE billing_topup_attempts (
    reference      TEXT PRIMARY KEY,
    tenant_id      TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    amount         BIGINT NOT NULL CHECK (amount BETWEEN 1000 AND 100000),
    status         TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'succeeded', 'failed')),
    failure_reason TEXT,
    created_at     TIMESTAMPTZ NOT NULL,
    finished_at    TIMESTAMPTZ
);
-- At most one charge in flight per tenant, enforced by the database itself.
CREATE UNIQUE INDEX uq_billing_topup_attempts_one_pending ON billing_topup_attempts (tenant_id) WHERE status = 'pending';
CREATE INDEX idx_billing_topup_attempts_tenant_created ON billing_topup_attempts (tenant_id, created_at);
