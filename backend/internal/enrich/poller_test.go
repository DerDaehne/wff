package enrich_test

// Integration test against a real Postgres instance. Skipped if DATABASE_URL
// is unset — see backend/README.md for the scratch-cluster invocation.

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/DerDaehne/wff/internal/enrich"
)

// TestPollerRetriesUntilDataAvailable simulates the real-world steady state
// this whole feature exists for: ERA5 not having data yet on the first
// attempt (the normal case, not an edge case — see arch-wff-enrichment).
// A failed attempt must not crash and must remain a FindIncomplete
// candidate; once the (fake) weather data becomes available, the next
// attempt — i.e. what the ticker-driven poller would do on its next tick —
// must complete it.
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

	// First attempt: data not yet available. Must not error, must not
	// complete, and the activity must remain a FindIncomplete candidate.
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
