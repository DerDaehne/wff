package analyze_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/analyze"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestTrainerOnlyRiderGetsNoClimbGapButTheWeightAndIndoorThresholdGaps(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	userID := insertTestRider(t, ctx, pool, "trainer-only-rider", testRider{})
	insertTrainerRides(t, ctx, pool, userID)

	got := dataGapsByKey(t, ctx, pool, userID)
	if _, ok := got[analyze.GapClimb]; ok {
		t.Errorf("trainer only: climb gap shown")
	}
	if g, ok := got[analyze.GapWeight]; !ok || !strings.Contains(g.Unlocks, "Kalorien") {
		t.Errorf("trainer only: weight gap = %+v, want the calories one", g)
	}
	if g, ok := got[analyze.GapThreshold]; !ok || !strings.Contains(g.Instruction, "Trainer") || !strings.Contains(g.Unlocks, "Schätzung") {
		t.Errorf("trainer only, estimate exists: threshold gap = %+v, want the trainer test with the estimate's words", g)
	}
}

func TestAnOutdoorRideBringsBackTheClimbGapAndTheOutdoorThresholdTest(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	userID := insertTestRider(t, ctx, pool, "outdoor-rider", testRider{})
	insertTrainerRides(t, ctx, pool, userID)
	insertGapsRide(t, ctx, pool, userID, testRide{elevationGainMeters: new(12.0)}, 5)

	got := dataGapsByKey(t, ctx, pool, userID)
	if _, ok := got[analyze.GapClimb]; !ok {
		t.Errorf("with an outdoor ride and no climb: climb gap missing")
	}
	if g := got[analyze.GapThreshold]; strings.Contains(g.Instruction, "Trainer") {
		t.Errorf("with an outdoor ride: threshold test still the trainer one")
	}
}

func TestAnEnteredThresholdRemovesTheThresholdGap(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	userID := insertTestRider(t, ctx, pool, "threshold-rider", testRider{})
	insertTrainerRides(t, ctx, pool, userID)
	insertGapsRide(t, ctx, pool, userID, testRide{elevationGainMeters: new(12.0)}, 5)
	if _, err := pool.Exec(ctx, `UPDATE users SET lthr_bpm = 160 WHERE id = $1`, userID); err != nil {
		t.Fatalf("set lthr: %v", err)
	}

	if _, ok := dataGapsByKey(t, ctx, pool, userID)[analyze.GapThreshold]; ok {
		t.Errorf("threshold entered: threshold gap still shown")
	}
}

// insertTrainerRides stores two indoor rides, 3 and 10 days back, without any climbing.
func insertTrainerRides(t *testing.T, ctx context.Context, pool *pgxpool.Pool, userID int64) {
	t.Helper()
	insertGapsRide(t, ctx, pool, userID, testRide{indoor: true}, 3)
	insertGapsRide(t, ctx, pool, userID, testRide{indoor: true}, 10)
}

// insertGapsRide stores ride daysAgo days back as an hour with heart rate, so only indoor and climbing vary.
func insertGapsRide(t *testing.T, ctx context.Context, pool *pgxpool.Pool, userID int64, ride testRide, daysAgo int) {
	t.Helper()
	ride.start = time.Now().AddDate(0, 0, -daysAgo)
	ride.movingSeconds = 3600
	ride.avgHeartRate, ride.maxHeartRate = new(140.0), new(170.0)
	insertTestRide(t, ctx, pool, userID, ride)
}

// dataGapsByKey runs analyze.DataGaps for a rider the app has an LTHR estimate for, indexed by gap key.
func dataGapsByKey(t *testing.T, ctx context.Context, pool *pgxpool.Pool, userID int64) map[string]analyze.Gap {
	t.Helper()
	estimate := analyze.Estimates{LTHRBpm: &analyze.Estimate{Value: 160}}
	gaps, err := analyze.DataGaps(ctx, pool, userID, estimate)
	if err != nil {
		t.Fatalf("DataGaps: %v", err)
	}
	byKey := map[string]analyze.Gap{}
	for _, g := range gaps {
		byKey[g.Key] = g
	}
	return byKey
}
