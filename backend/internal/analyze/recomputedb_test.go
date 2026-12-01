package analyze

import (
	"testing"
	"time"
)

// RecomputeHeartRateLoad lists the rides first and rescores them after; a rider may delete one in between.
func TestRecomputeSkipsARideDeletedAfterItWasListedAndRescoresTheRest(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	userID := insertTestRider(t, ctx, pool, "recompute-vanished", testRider{lthrBpm: new(165)})
	start := time.Now()
	vanished := insertTestRide(t, ctx, pool, userID, testRide{start: start.Add(-48 * time.Hour), movingSeconds: 3600,
		avgHeartRate: new(150.0)})
	kept := insertTestRide(t, ctx, pool, userID, testRide{start: start, movingSeconds: 3600, avgHeartRate: new(150.0)})
	insertHeartRateSamples(t, ctx, pool, kept, start, 3601, 150)
	if _, err := pool.Exec(ctx, `DELETE FROM activities WHERE id = $1`, vanished); err != nil {
		t.Fatalf("delete the listed ride: %v", err)
	}

	if err := rescoreHeartRateRides(ctx, pool, []int64{vanished, kept}); err != nil {
		t.Fatalf("rescoreHeartRateRides with a deleted ride listed first = %v, want nil", err)
	}
	var tss *float64
	if err := pool.QueryRow(ctx, `SELECT training_stress_score FROM activities WHERE id = $1`, kept).Scan(&tss); err != nil {
		t.Fatalf("read the remaining ride's load: %v", err)
	}
	if tss == nil {
		t.Error("the remaining ride has no load: the run stopped at the deleted one")
	}
}
