-- Refuse to roll back once anyone has paid for credit: this rollback drops
-- balances and top-up records, and reapplying 000037 cannot bring them back.
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM billing_payments WHERE plan = 'payg')
     OR EXISTS (SELECT 1 FROM tenants WHERE plan = 'payg' OR credit_emails > 0) THEN
    RAISE EXCEPTION 'refusing to roll back 000037: prepaid balances or top-ups exist';
  END IF;
END $$;
DROP TABLE IF EXISTS tenant_daily_usage;
ALTER TABLE billing_payments DROP COLUMN IF EXISTS credits;
DELETE FROM billing_payments WHERE plan = 'payg';
ALTER TABLE billing_payments DROP CONSTRAINT billing_payments_plan_check;
ALTER TABLE billing_payments ADD CONSTRAINT billing_payments_plan_check CHECK (plan IN ('plus', 'pro'));
ALTER TABLE tenants DROP COLUMN IF EXISTS credit_emails;
UPDATE tenants SET plan = 'free' WHERE plan = 'payg';
ALTER TABLE tenants DROP CONSTRAINT tenants_plan_check;
ALTER TABLE tenants ADD CONSTRAINT tenants_plan_check CHECK (plan IN ('free', 'plus', 'pro'));
