package jobs

import (
	"testing"
	"time"

	"billing/catalog"
	"billing/customers"
	"billing/subscriptions"
	"billing/testdb"
)

func TestTrialExpiryMovesToPastDue(t *testing.T) {
	ctx, tx := testdb.TxOrSkip(t)
	cr := catalog.NewRepo()
	pid, _ := cr.CreateProduct(ctx, tx, "cm", "CM", "k")
	planID, _ := cr.CreatePlan(ctx, tx, pid, "pro", "Pro", map[string]any{}, 14)
	_ = cr.AddPrice(ctx, tx, planID, "UZS", "month", 5000)
	cust, _ := customers.NewRepo().Register(ctx, tx, pid, "shopA", "u1", "Shop A", "UZS")

	sub, _ := subscriptions.NewService().Create(ctx, tx, pid, subscriptions.CreateInput{
		CustomerID: cust.ID, PlanCode: "pro", Currency: "UZS", Interval: "month", Trial: true,
	})
	_, _ = tx.Exec(ctx, `UPDATE subscription SET trial_end=$2 WHERE id=$1`, sub.ID, time.Now().Add(-time.Hour))

	r := NewRunner(3, nil)
	if err := r.TrialExpiry(ctx, tx); err != nil {
		t.Fatal(err)
	}
	got, _, _ := subscriptions.NewRepo().Get(ctx, tx, sub.ID)
	if got.Status != subscriptions.PastDue {
		t.Fatalf("status = %s, want past_due", got.Status)
	}
}

// A shop that was late once, paid and is late again must get the full grace
// period again: only the latest past_due counts, not the first one.
func TestGraceExpiryCountsFromTheLatestPastDue(t *testing.T) {
	ctx, tx := testdb.TxOrSkip(t)
	_, _, subID := seedPastDueSub(t, ctx, tx)
	pastDue := func(daysAgo int) {
		t.Helper()
		if _, err := tx.Exec(ctx,
			`INSERT INTO subscription_status_history (subscription_id, from_status, to_status, reason, actor, created_at)
			 VALUES ($1, 'active', 'past_due', 'period_end', 'system', $2)`, subID, time.Now().AddDate(0, 0, -daysAgo)); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(want subscriptions.Status, when string) {
		t.Helper()
		if err := NewRunner(3, nil).GraceExpiry(ctx, tx); err != nil {
			t.Fatal(err)
		}
		if got, _, _ := subscriptions.NewRepo().Get(ctx, tx, subID); got.Status != want {
			t.Fatalf("%s: status = %s, want %s", when, got.Status, want)
		}
	}

	pastDue(60)
	pastDue(1)
	expect(subscriptions.PastDue, "late again since yesterday")

	if _, err := tx.Exec(ctx,
		`UPDATE subscription_status_history SET created_at = created_at - interval '4 days' WHERE subscription_id=$1`, subID); err != nil {
		t.Fatal(err)
	}
	expect(subscriptions.Suspended, "grace period over")
}
