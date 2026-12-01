package enrich_test

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/DerDaehne/wff/internal/enrich"
)

// ERA5 lagging behind recent rides is the normal case: a miss must not fail and must leave a poll candidate.
func TestIncompleteActivityStaysPollCandidateUntilWeatherArrives(t *testing.T) {
	pool := openTestPool(t)
	activityID := storeOutdoorRide(t, pool)
	var dataAvailable atomic.Bool // flips true to simulate ERA5 catching up
	client := fakeOpenMeteo(t, func() string {
		if dataAvailable.Load() {
			return availableWeather
		}
		return pendingWeather
	})

	// First attempt: no data yet, so no error, not complete, still a candidate.
	result, err := enrich.Activity(context.Background(), pool, client, activityID)
	if err != nil {
		t.Fatalf("first enrich.Activity: %v", err)
	}
	if result.Complete() {
		t.Fatalf("first attempt reported complete, want incomplete (data not yet available)")
	}
	if !isIncomplete(t, pool, activityID) {
		t.Fatalf("FindIncomplete does not include activity %d after a not-yet-available attempt", activityID)
	}

	// Simulate ERA5 catching up, then simulate the poller's next tick.
	dataAvailable.Store(true)
	result, err = enrich.Activity(context.Background(), pool, client, activityID)
	if err != nil {
		t.Fatalf("second enrich.Activity: %v", err)
	}
	if !result.Complete() {
		t.Fatalf("second attempt result = %+v, want complete now that data is available", result)
	}
	if isIncomplete(t, pool, activityID) {
		t.Fatalf("FindIncomplete still lists activity %d after it was fully enriched", activityID)
	}
}
