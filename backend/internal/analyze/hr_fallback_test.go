package analyze_test

import (
	"context"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/analyze"
	"github.com/jackc/pgx/v5/pgxpool"
)

func almostEqual(a, b, tolerance float64) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d <= tolerance
}

func TestRideWithoutPowerGetsItsLoadFromHeartRate(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	userID := insertTestRider(t, ctx, pool, "hr-fallback-rider", testRider{lthrBpm: new(165)})

	// Built by hand because fitfixture always records power; this ride has heart rate only.
	start := time.Now()
	activityID := insertTestRide(t, ctx, pool, userID, testRide{start: start, movingSeconds: 3600})
	// An hour at 150 bpm, a sample a second (3601 span 3600 s) as recorded: the load integrates over the gaps.
	insertHeartRateSamples(t, ctx, pool, activityID, start, 3601, 150)

	if err := analyze.Activity(ctx, pool, activityID); err != nil {
		t.Fatalf("analyze.Activity: %v", err)
	}

	np, ifactor, tss := storedLoadMetrics(t, ctx, pool, activityID)
	if np != nil {
		t.Errorf("normalized_power_watts = %v, want nil (HR-only ride has no NP)", *np)
	}
	wantIF := 150.0 / 165.0
	if ifactor == nil || !almostEqual(*ifactor, wantIF, 1e-6) {
		t.Errorf("intensity_factor = %v, want ~%v", ifactor, wantIF)
	}
	wantTSS := wantIF * wantIF * 100
	if tss == nil || !almostEqual(*tss, wantTSS, 1e-6) {
		t.Errorf("training_stress_score = %v, want ~%v", tss, wantTSS)
	}
}

func TestHeartRateRideGetsNoLoadWithoutAnyThreshold(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	// No threshold entered and no ride with a maximum pulse to assume one from: nothing to load against.
	userID := insertTestRider(t, ctx, pool, "no-lthr-rider", testRider{})
	start := time.Now()
	activityID := insertTestRide(t, ctx, pool, userID, testRide{start: start, movingSeconds: 3600})
	insertHeartRateSamples(t, ctx, pool, activityID, start, 1, 150)

	if err := analyze.Activity(ctx, pool, activityID); err != nil {
		t.Fatalf("analyze.Activity: %v", err)
	}

	if tss := storedTSS(t, ctx, pool, activityID); tss != nil {
		t.Fatalf("training_stress_score = %v, want nil (no LTHR configured)", *tss)
	}
}

// A café stop is no half hour at riding intensity, and rows scored by the old average formula get rescored.
func TestRecomputeHeartRateLoadDropsStopsAndFixesOldRows(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	userID := insertTestRider(t, ctx, pool, "hr-stop-rider", testRider{lthrBpm: new(165)})

	// Two half hours at 150 bpm around a 30-minute stop, with a wrong TSS stored as if by the old formula.
	start := time.Now()
	activityID := insertTestRide(t, ctx, pool, userID, testRide{
		start: start, movingSeconds: 3600, pausedSeconds: 5400, avgHeartRate: new(150.0), tss: new(999.0),
	})
	insertHeartRateSamples(t, ctx, pool, activityID, start, 1801, 150)
	insertHeartRateSamples(t, ctx, pool, activityID, start.Add(time.Hour), 1801, 150)

	if err := analyze.RecomputeHeartRateLoad(ctx, pool); err != nil {
		t.Fatalf("analyze.RecomputeHeartRateLoad: %v", err)
	}

	tss := storedTSS(t, ctx, pool, activityID)
	// 3600 recorded seconds, the 30-minute gap contributing nothing.
	ifactor := 150.0 / 165.0
	wantTSS := ifactor * ifactor * 100
	if tss == nil || !almostEqual(*tss, wantTSS, 1e-6) {
		t.Errorf("training_stress_score = %v, want ~%v (the stop must not count)", tss, wantTSS)
	}
}

// Without an entered threshold the load assumes 92 % of the hardest plausible pulse until one is entered.
func TestHeartRateLoadAssumesAThresholdUntilOneIsEntered(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	userID := insertTestRider(t, ctx, pool, "assumed-lthr-rider", testRider{birthYear: new(time.Now().Year() - 46)})

	// A trainer ride: pulse only, its hardest moment 180 bpm (plausible at 46).
	start := time.Now()
	activityID := insertTestRide(t, ctx, pool, userID, testRide{
		start: start, movingSeconds: 3600, avgHeartRate: new(150.0), maxHeartRate: new(180.0), indoor: true,
	})
	insertHeartRateSamples(t, ctx, pool, activityID, start, 3601, 150)

	checkHeartRateLoad(t, ctx, pool, activityID, "assumed", 166, true) // round(180 × 0.92)

	if _, err := pool.Exec(ctx, `UPDATE users SET lthr_bpm = 165 WHERE id = $1`, userID); err != nil {
		t.Fatalf("set lthr: %v", err)
	}
	checkHeartRateLoad(t, ctx, pool, activityID, "entered", 165, false)
}

// checkHeartRateLoad analyzes a ride at a steady 150 bpm and checks its load against wantLTHR and its assumed mark.
func checkHeartRateLoad(t *testing.T, ctx context.Context, pool *pgxpool.Pool, activityID int64, label string, wantLTHR float64, wantAssumed bool) {
	t.Helper()
	if err := analyze.Activity(ctx, pool, activityID); err != nil {
		t.Fatalf("%s: analyze.Activity: %v", label, err)
	}
	var ifactor, tss *float64
	var assumed bool
	if err := pool.QueryRow(ctx,
		`SELECT intensity_factor, training_stress_score, tss_assumed FROM activities WHERE id = $1`, activityID,
	).Scan(&ifactor, &tss, &assumed); err != nil {
		t.Fatalf("%s: query: %v", label, err)
	}
	wantIF := 150 / wantLTHR
	if ifactor == nil || !almostEqual(*ifactor, wantIF, 1e-6) || tss == nil || !almostEqual(*tss, wantIF*wantIF*100, 1e-6) {
		t.Errorf("%s: IF %v, TSS %v; want IF ~%v, TSS ~%v", label, ifactor, tss, wantIF, wantIF*wantIF*100)
	}
	if assumed != wantAssumed {
		t.Errorf("%s: tss_assumed = %v, want %v", label, assumed, wantAssumed)
	}
}

// insertHeartRateSamples records bpm once a second, count samples from start on.
func insertHeartRateSamples(t *testing.T, ctx context.Context, pool *pgxpool.Pool, activityID int64, start time.Time, count, bpm int) {
	t.Helper()
	_, err := pool.Exec(ctx, `
		INSERT INTO samples (activity_id, time, heart_rate)
		SELECT $1::bigint, $2::timestamptz + make_interval(secs => g), $4::int FROM generate_series(0, $3::int - 1) g`,
		activityID, start, count, bpm,
	)
	if err != nil {
		t.Fatalf("insert heart-rate samples: %v", err)
	}
}
