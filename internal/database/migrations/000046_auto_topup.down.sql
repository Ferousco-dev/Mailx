DROP TABLE IF EXISTS billing_topup_attempts;
ALTER TABLE tenants
    DROP CONSTRAINT IF EXISTS tenants_auto_topup_sane,
    DROP COLUMN IF EXISTS auto_topup_monthly_cap_cents,
    DROP COLUMN IF EXISTS auto_topup_amount_cents,
    DROP COLUMN IF EXISTS auto_topup_below_cents,
    DROP COLUMN IF EXISTS auto_topup;
