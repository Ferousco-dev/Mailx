package main

import (
	"context"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/subscriptions"

	"github.com/Ferousco-dev/mailx/internal/database"
)

// planLapseInterval is how often the billing pass (reminders, auto-renewal
// charges, then lapsing) runs.
const planLapseInterval = time.Hour

// runPlanLapse runs the hourly billing pass: renewer (reminders before every
// period end; opt-in auto-renewal charges, DEC-235..238) then lapse of any
// paid tenant whose period has ended (retention pinned, DEC-227). renewer may
// be nil (no system mailer): then nothing is reminded or charged.
func runPlanLapse(ctx context.Context, db *database.DB, renewer *subscriptions.Renewer, o obs) error {
	ticker := time.NewTicker(planLapseInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if renewer != nil {
				renewer.RunOnce(ctx, time.Now().UTC())
			}
			n, err := db.DowngradeLapsedPlans(ctx, time.Now().UTC())
			if err != nil {
				o.Log.Warn("plan_lapse_failed", "error", err.Error())
				continue
			}
			if n > 0 {
				o.Log.Info("plan_lapse", "downgraded", n)
			}
		}
	}
}
