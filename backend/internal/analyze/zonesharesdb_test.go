package analyze

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestActivityZoneSharesKeepsRidesSeparate(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	userID := insertTestRider(t, ctx, pool, "zone-shares-rider", testRider{lthrBpm: new(160)})

	// At LTHR 160, 140 bpm (87.5 %) is endurance and 155 bpm (96.9 %) threshold.
	easyID := insertQuarterHourAtPulse(t, ctx, pool, userID, 2, 140)
	hardID := insertQuarterHourAtPulse(t, ctx, pool, userID, 1, 155)

	shares, err := ActivityZoneShares(ctx, pool, []int64{easyID, hardID}, new(160), false)
	if err != nil {
		t.Fatalf("ActivityZoneShares: %v", err)
	}

	if got := dominantZoneOf(t, shares, easyID); got != "endurance" {
		t.Errorf("easy ride dominant zone = %q, want endurance", got)
	}
	if got := dominantZoneOf(t, shares, hardID); got != "threshold" {
		t.Errorf("hard ride dominant zone = %q, want threshold — the two rides must not bleed into each other", got)
	}
}

// insertQuarterHourAtPulse stores a 15-minute ride daysAgo days back, one sample a second at a steady bpm.
func insertQuarterHourAtPulse(t *testing.T, ctx context.Context, pool *pgxpool.Pool, userID int64, daysAgo, bpm int) int64 {
	t.Helper()
	start := time.Now().Add(-time.Duration(daysAgo) * 24 * time.Hour)
	activityID := insertTestRide(t, ctx, pool, userID, testRide{start: start, movingSeconds: 900})
	insertHeartRateSamples(t, ctx, pool, activityID, start, 900, bpm)
	return activityID
}

// dominantZoneOf returns the key of the zone with the largest share of an activity's time.
func dominantZoneOf(t *testing.T, shares map[int64]ZoneShares, activityID int64) string {
	t.Helper()
	z, ok := shares[activityID]
	if !ok {
		t.Fatalf("no shares for activity %d", activityID)
	}
	best := ZoneShare{}
	for _, s := range z.Zones {
		if s.Share > best.Share {
			best = s
		}
	}
	return best.Key
}
