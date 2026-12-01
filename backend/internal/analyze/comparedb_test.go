package analyze

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// comparedNames are this test's riders; unique, because other opted-in users in the database are compared too.
type comparedNames struct{ rising, noHistory, notParticipating string }

func TestCompareTrainingSuccessRespectsOptIn(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	stamp := time.Now().UnixNano()
	names := comparedNames{fmt.Sprintf("Rising %d", stamp), fmt.Sprintf("NoHistory %d", stamp),
		fmt.Sprintf("NotParticipating %d", stamp)}

	// A big effort five weeks ago has decayed and a bigger one recently pushes CTL up: a real rising trend.
	rising := insertComparedRider(t, ctx, pool, names.rising, true)
	insertRideWithTSS(t, ctx, pool, rising, 35, 60)
	insertRideWithTSS(t, ctx, pool, rising, 1, 120)

	// Opted in, but never ridden with a computed TSS — honest nil, not zero.
	insertComparedRider(t, ctx, pool, names.noHistory, true)

	// Never opted in: appears to nobody and, in its own request, sees nobody.
	notParticipating := insertComparedRider(t, ctx, pool, names.notParticipating, false)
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
		checkOptedInRidersSeeEachOther(t, result, names)
	})
}

// checkOptedInRidersSeeEachOther checks the comparison the rising rider gets, looking only at this test's riders.
func checkOptedInRidersSeeEachOther(t *testing.T, result CompareResponse, names comparedNames) {
	t.Helper()
	if !result.OptedIn {
		t.Fatal("OptedIn = false for a rider who did opt in")
	}
	own := entriesNamed(result.Entries, names.rising, names.noHistory, names.notParticipating)
	if len(own) != 2 || own[0].DisplayName != names.rising || own[1].DisplayName != names.noHistory {
		t.Fatalf("this test's entries = %v, want the rising rider, then the one without history (nil sorts last)", own)
	}
	if !own[0].IsYou {
		t.Errorf("the rising rider's own entry = %+v, want IsYou true", own[0])
	}
	if own[0].DeltaCTL == nil || *own[0].DeltaCTL <= 0 {
		t.Errorf("the rising rider's delta = %v, want a positive number (CTL rose)", own[0].DeltaCTL)
	}
	if own[1].IsYou {
		t.Errorf("the entry without history = %+v, want IsYou false", own[1])
	}
	if own[1].DeltaCTL != nil {
		t.Errorf("the entry without history has delta %v, want nil — no TSS-based rides at all", *own[1].DeltaCTL)
	}
}

// entriesNamed keeps the entries with one of the names, in the order the comparison sorted them.
func entriesNamed(entries []CompareEntry, names ...string) []CompareEntry {
	var kept []CompareEntry
	for _, e := range entries {
		if slices.Contains(names, e.DisplayName) {
			kept = append(kept, e)
		}
	}
	return kept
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
