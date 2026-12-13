-- Pay as you go (DEC-259): a prepaid email balance replaces monthly paid
-- plans. Everyone gets a free daily allowance; past it each recipient
-- costs one credit, taken in the same transaction that records the email.

-- 'payg' is the plan of any tenant that has topped up at least once.
-- 'plus' and 'pro' stay allowed for history and the retired monthly code.
ALTER TABLE tenants DROP CONSTRAINT tenants_plan_check;
ALTER TABLE tenants ADD CONSTRAINT tenants_plan_check CHECK (plan IN ('free', 'plus', 'pro', 'payg'));

-- Prepaid balance in emails (one credit = one recipient). Never negative.
ALTER TABLE tenants
    ADD COLUMN credit_emails BIGINT NOT NULL DEFAULT 0 CHECK (credit_emails >= 0);

-- Top-ups are recorded here too, with the credits they bought.
ALTER TABLE billing_payments DROP CONSTRAINT billing_payments_plan_check;
ALTER TABLE billing_payments ADD CONSTRAINT billing_payments_plan_check CHECK (plan IN ('plus', 'pro', 'payg'));
ALTER TABLE billing_payments ADD COLUMN credits BIGINT NOT NULL DEFAULT 0 CHECK (credits >= 0);

-- Recipients accepted per tenant per UTC day: the free allowance and the
-- daily safety cap are counted here exactly, one row per tenant per day.
CREATE TABLE tenant_daily_usage (
    tenant_id  TEXT   NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    day        DATE   NOT NULL,
    recipients BIGINT NOT NULL CHECK (recipients >= 0),
    PRIMARY KEY (tenant_id, day)
);
