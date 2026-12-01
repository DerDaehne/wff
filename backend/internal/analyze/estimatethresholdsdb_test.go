package analyze

import (
	"testing"
	"time"
)

// The 280 W ride beats an older tie as the more recent; the best pulse comes from a ride without power.
var estimateThresholdRides = []struct {
	name    string
	daysAgo int
	samples []characterizationSamples
}{
	{"no samples", 2, nil},
	{"25 min at 250 W", 5, []characterizationSamples{{count: 1500, power: new(250), heartRate: new(160)}}},
	{"10 min only", 10, []characterizationSamples{{count: 600, power: new(300), heartRate: new(175)}}},
	{"22 min at 280 W", 20, []characterizationSamples{{count: 1320, power: new(280), heartRate: new(150)}}},
	{"21 min pulse only", 40, []characterizationSamples{{count: 1260, heartRate: new(170)}}},
	{"older tie at 280 W", 60, []characterizationSamples{{count: 1500, power: new(280)}}},
	{"beyond 90 days", 100, []characterizationSamples{{count: 1500, power: new(400), heartRate: new(190)}}},
}

func TestEstimateThresholdsTakeTheBestTwentyMinutesOfTheLastNinetyDays(t *testing.T) {
	c := openCharacterizationDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	userID := c.user("rider-a")
	ids := map[string]int64{}
	starts := map[string]time.Time{}
	for _, r := range estimateThresholdRides {
		starts[r.name] = now.AddDate(0, 0, -r.daysAgo)
		ids[r.name] = c.ride(userID, characterizationRide{startedAt: starts[r.name], movingSeconds: 3600})
		c.samples(ids[r.name], starts[r.name], 1, r.samples...)
	}
	otherRider := c.user("rider-b")
	other := c.ride(otherRider, characterizationRide{startedAt: now.AddDate(0, 0, -1), movingSeconds: 3600})
	c.samples(other, now.AddDate(0, 0, -1), 1, characterizationSamples{count: 1500, power: new(400), heartRate: new(190)})

	got, err := EstimateThresholds(c.ctx, c.pool, userID)
	if err != nil {
		t.Fatalf("EstimateThresholds: %v", err)
	}
	assertEstimateFromRide(t, "FTP", got.FTPWatts,
		Estimate{Value: 266, Best20Min: 280, ActivityID: ids["22 min at 280 W"], RiddenAt: starts["22 min at 280 W"]})
	assertEstimateFromRide(t, "LTHR", got.LTHRBpm,
		Estimate{Value: 162, Best20Min: 170, ActivityID: ids["21 min pulse only"], RiddenAt: starts["21 min pulse only"]})
}

func TestEstimateThresholdsWithoutRidesAreBothAbsent(t *testing.T) {
	c := openCharacterizationDB(t)
	got, err := EstimateThresholds(c.ctx, c.pool, c.user("rider-a"))
	if err != nil {
		t.Fatalf("EstimateThresholds: %v", err)
	}
	if got.FTPWatts != nil || got.LTHRBpm != nil {
		t.Errorf("estimates = %+v / %+v, want both nil without rides", got.FTPWatts, got.LTHRBpm)
	}
}

func assertEstimateFromRide(t *testing.T, what string, got *Estimate, want Estimate) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s estimate = nil, want %+v", what, want)
	}
	if got.Value != want.Value || got.Best20Min != want.Best20Min || got.ActivityID != want.ActivityID ||
		!got.RiddenAt.Equal(want.RiddenAt) {
		t.Errorf("%s estimate = %+v, want %+v", what, *got, want)
	}
}
