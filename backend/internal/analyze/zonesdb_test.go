package analyze

// The zone sums run in SQL, where an off-by-one lands silently, so only a live database can check them.

import (
	"testing"
	"time"
)

func TestZoneSecondsCountsTimeNotSamples(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	userID := insertTestRider(t, ctx, pool, "zones-rider", testRider{lthrBpm: new(160)})
	start := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	activityID := insertTestRide(t, ctx, pool, userID, testRide{start: start, movingSeconds: 480})

	// At LTHR 160 the edges are 129.6 / 144 / 150.4 / 160.
	insertHeartRateSamples(t, ctx, pool, activityID, start, 60, 120)                      // recovery
	insertHeartRateSamples(t, ctx, pool, activityID, start.Add(60*time.Second), 60, 140)  // endurance
	insertHeartRateSamples(t, ctx, pool, activityID, start.Add(420*time.Second), 60, 155) // threshold, after a five-minute stop

	seconds, err := zoneSeconds(ctx, pool, []int64{activityID}, 160)
	if err != nil {
		t.Fatalf("zoneSeconds: %v", err)
	}

	// The first sample has no predecessor and counts nowhere; a step between blocks belongs to the later one.
	want := []int{59, 60, 0, 59, 0}
	for i := range want {
		if seconds[i] != want[i] {
			t.Errorf("zone %d = %d s, want %d s (got %v)", i, seconds[i], want[i], seconds)
			break
		}
	}

	total := 0
	for _, s := range seconds {
		total += s
	}
	if total != 178 {
		t.Errorf("total = %d s, want 178 — the five-minute stop must not be counted as riding", total)
	}
}
