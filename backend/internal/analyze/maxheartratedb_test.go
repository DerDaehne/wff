package analyze

import (
	"testing"
	"time"
)

func TestObservedMaxPicksTheHardestRideOnRecord(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	userID := insertTestRider(t, ctx, pool, "max-hr-rider", testRider{})

	daysAgo := func(days int) time.Time { return time.Now().AddDate(0, 0, -days) }
	insertTestRide(t, ctx, pool, userID, testRide{start: daysAgo(10), movingSeconds: 3600, maxHeartRate: new(170.0)})
	wantID := insertTestRide(t, ctx, pool, userID, testRide{start: daysAgo(3), movingSeconds: 3600, maxHeartRate: new(185.0)})
	insertTestRide(t, ctx, pool, userID, testRide{start: daysAgo(1), movingSeconds: 3600}) // no HR strap that day

	got, err := ObservedMax(ctx, pool, userID)
	if err != nil {
		t.Fatalf("ObservedMax: %v", err)
	}
	if got == nil {
		t.Fatal("ObservedMax returned nil, want the 185 bpm ride")
	}
	if got.Bpm != 185 {
		t.Errorf("Bpm = %d, want 185", got.Bpm)
	}
	if got.ActivityID != wantID {
		t.Errorf("ActivityID = %d, want %d — the ride that actually recorded 185 bpm", got.ActivityID, wantID)
	}
}

func TestObservedMaxIsNilWithoutAnyHeartRateData(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	userID := insertTestRider(t, ctx, pool, "no-hr-rider", testRider{})

	got, err := ObservedMax(ctx, pool, userID)
	if err != nil {
		t.Fatalf("ObservedMax: %v", err)
	}
	if got != nil {
		t.Errorf("ObservedMax = %+v, want nil for a rider with no rides at all", got)
	}
}
