package analyze

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestCompareTrainingSuccessRespectsOptIn(t *testing.T) {
	ctx, pool := openTestDatabase(t)

	// A big effort five weeks ago has decayed and a bigger one recently pushes CTL up: a real rising trend.
	rising := insertComparedRider(t, ctx, pool, "Rising", true)
	insertRideWithTSS(t, ctx, pool, rising, 35, 60)
	insertRideWithTSS(t, ctx, pool, rising, 1, 120)

	// Opted in, but never ridden with a computed TSS — honest nil, not zero.
	insertComparedRider(t, ctx, pool, "NoHistory", true)

	// Never opted in: appears to nobody and, in its own request, sees nobody.
	notParticipating := insertComparedRider(t, ctx, pool, "NotParticipating", false)
	insertRideWithTSS(t, ctx, pool, notParticipating, 35, 200)
	insertRideWithTSS(t, ctx, pool, notParticipating, 1, 200)

	t.Run("a rider who has not opted in gets no list at all", func(t *testing.T) {
		result, err := CompareTrainingSuccess(ctx, pool, notParticipating)
		if err != nil {
			t.Fatalf("CompareTrainingSuccess: %v", err)
		}
		if result.OptedIn {
			t.Fatal("OptedIn = true for a rider who never opted in")
		}
		if len(result.Entries) != 0 {
			t.Fatalf("Entries = %v, want empty for a non-participant", result.Entries)
		}
	})

	t.Run("opted-in riders see each other but not the non-participant", func(t *testing.T) {
		result, err := CompareTrainingSuccess(ctx, pool, rising)
		if err != nil {
			t.Fatalf("CompareTrainingSuccess: %v", err)
		}
		checkOptedInRidersSeeEachOther(t, result)
	})
}

// checkOptedInRidersSeeEachOther checks the comparison the rider "Rising" gets.
func checkOptedInRidersSeeEachOther(t *testing.T, result CompareResponse) {
	t.Helper()
	if !result.OptedIn {
		t.Fatal("OptedIn = false for a rider who did opt in")
	}
	if len(result.Entries) != 2 {
		t.Fatalf("Entries = %v, want exactly the 2 opted-in riders", result.Entries)
	}

	byName := map[string]CompareEntry{}
	for _, e := range result.Entries {
		byName[e.DisplayName] = e
	}
	if _, ok := byName["NotParticipating"]; ok {
		t.Error("a non-participant appeared in an opted-in rider's comparison")
	}

	risingEntry, ok := byName["Rising"]
	if !ok || !risingEntry.IsYou {
		t.Errorf("Rising's own entry = %+v, want IsYou true", risingEntry)
	}
	if risingEntry.DeltaCTL == nil || *risingEntry.DeltaCTL <= 0 {
		t.Errorf("Rising's delta = %v, want a positive number (CTL rose)", risingEntry.DeltaCTL)
	}

	noHistoryEntry, ok := byName["NoHistory"]
	if !ok || noHistoryEntry.IsYou {
		t.Errorf("NoHistory's entry = %+v, want present and IsYou false", noHistoryEntry)
	}
	if noHistoryEntry.DeltaCTL != nil {
		t.Errorf("NoHistory's delta = %v, want nil — no TSS-based rides at all", *noHistoryEntry.DeltaCTL)
	}

	if result.Entries[0].DisplayName != "Rising" {
		t.Errorf("Entries[0] = %q, want Rising first (nil deltas sort last)", result.Entries[0].DisplayName)
	}
}

// insertComparedRider deletes its rider at the end: CompareTrainingSuccess reads every opted-in user.
func insertComparedRider(t *testing.T, ctx context.Context, pool *pgxpool.Pool, name string, optedIn bool) int64 {
	t.Helper()
	id := insertTestRider(t, ctx, pool, name, testRider{compareOptIn: optedIn})
	// Registered after openTestDatabase's pool.Close, so it runs first, while the pool is still open.
	t.Cleanup(func() {
		if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, id); err != nil {
			t.Logf("cleanup: could not delete test user %d: %v", id, err)
		}
	})
	return id
}

// insertRideWithTSS stores an hour's ride daysAgo days back with the given training stress score.
func insertRideWithTSS(t *testing.T, ctx context.Context, pool *pgxpool.Pool, userID int64, daysAgo int, tss float64) {
	t.Helper()
	start := time.Now().Add(-time.Duration(daysAgo) * 24 * time.Hour)
	insertTestRide(t, ctx, pool, userID, testRide{start: start, movingSeconds: 3600, tss: &tss})
}
