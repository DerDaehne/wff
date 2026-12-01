package analyze

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPowerCurveNeedsNoFTPAndCoversOnlyWindowsTheRideFills(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	// No FTP configured: the power curve must not wait for one.
	userID := insertTestRider(t, ctx, pool, "power-curve-rider", testRider{})
	start := time.Now().Add(-time.Hour)
	activityID := insertTestRide(t, ctx, pool, userID, testRide{start: start, movingSeconds: 40})
	// 40 s at a constant 200 W: every window that fits averages 200, and longer ones get no point.
	insertPowerSamples(t, ctx, pool, activityID, start, 40, 200)

	if err := Activity(ctx, pool, activityID); err != nil {
		t.Fatalf("Activity: %v", err)
	}

	got := storedPowerCurve(t, ctx, pool, activityID)
	for _, duration := range []int{5, 30} {
		watts, ok := got[duration]
		if !ok {
			t.Errorf("no power-curve point for %d s, want one (constant 200 W ride, 40 s long)", duration)
			continue
		}
		if watts != 200 {
			t.Errorf("power-curve point for %d s = %d W, want 200", duration, watts)
		}
	}
	for _, duration := range []int{60, 300, 600, 1200, 3600} {
		if watts, ok := got[duration]; ok {
			t.Errorf("power-curve point for %d s = %d W, want none — the ride is only 40 s long", duration, watts)
		}
	}
}

func TestComputePowerCurveWritesNothingWithoutPowerData(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	userID := insertTestRider(t, ctx, pool, "no-power-rider", testRider{})
	start := time.Now().Add(-time.Hour)
	activityID := insertTestRide(t, ctx, pool, userID, testRide{start: start, movingSeconds: 40})
	insertHeartRateSamples(t, ctx, pool, activityID, start, 40, 140)

	if err := ComputePowerCurve(ctx, pool, activityID); err != nil {
		t.Fatalf("ComputePowerCurve: %v", err)
	}

	var count int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM power_curve_points WHERE activity_id = $1`, activityID,
	).Scan(&count); err != nil {
		t.Fatalf("count power_curve_points: %v", err)
	}
	if count != 0 {
		t.Errorf("power_curve_points count = %d, want 0 for a ride with no power samples", count)
	}
}

func TestPowerCurveOverTimeOrdersByDateAndIsolatesUsers(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	rider := insertTestRider(t, ctx, pool, "Rider", testRider{})
	older := insertRideWithTwentyMinuteBest(t, ctx, pool, rider, 20, 220)
	newer := insertRideWithTwentyMinuteBest(t, ctx, pool, rider, 5, 250)

	other := insertTestRider(t, ctx, pool, "Other", testRider{})
	insertRideWithTwentyMinuteBest(t, ctx, pool, other, 5, 999) // must never appear in rider's history

	history, err := PowerCurveOverTime(ctx, pool, rider, 1200)
	if err != nil {
		t.Fatalf("PowerCurveOverTime: %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("len(history) = %d, want 2 (the other rider's ride must not appear)", len(history))
	}
	if history[0].ActivityID != older || history[1].ActivityID != newer {
		t.Fatalf("history = %+v, want the older ride first (chronological)", history)
	}
	if history[0].Watts != 220 || history[1].Watts != 250 {
		t.Errorf("watts = [%d, %d], want [220, 250]", history[0].Watts, history[1].Watts)
	}
}

func TestOnlyTheFixedPowerCurveWindowsAreValidDurations(t *testing.T) {
	if !ValidPowerCurveDuration(1200) {
		t.Error("1200 (20 min) should be a valid duration — it's one of the fixed windows written")
	}
	if ValidPowerCurveDuration(90) {
		t.Error("90 is not one of the fixed windows and should be rejected")
	}
}

// insertPowerSamples records watts once a second, count samples from start on.
func insertPowerSamples(t *testing.T, ctx context.Context, pool *pgxpool.Pool, activityID int64, start time.Time, count, watts int) {
	t.Helper()
	_, err := pool.Exec(ctx, `
		INSERT INTO samples (activity_id, time, power_watts)
		SELECT $1::bigint, $2::timestamptz + make_interval(secs => g), $4::int FROM generate_series(0, $3::int - 1) g`,
		activityID, start, count, watts,
	)
	if err != nil {
		t.Fatalf("insert power samples: %v", err)
	}
}

// storedPowerCurve reads an activity's power-curve points as watts by window length in seconds.
func storedPowerCurve(t *testing.T, ctx context.Context, pool *pgxpool.Pool, activityID int64) map[int]int {
	t.Helper()
	rows, err := pool.Query(ctx,
		`SELECT duration_seconds, watts FROM power_curve_points WHERE activity_id = $1 ORDER BY duration_seconds`,
		activityID,
	)
	if err != nil {
		t.Fatalf("query power_curve_points: %v", err)
	}
	defer rows.Close()

	curve := map[int]int{}
	for rows.Next() {
		var duration, watts int
		if err := rows.Scan(&duration, &watts); err != nil {
			t.Fatalf("scan: %v", err)
		}
		curve[duration] = watts
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	return curve
}

// insertRideWithTwentyMinuteBest stores a 20-minute ride daysAgo days back with its 1200 s power-curve point.
func insertRideWithTwentyMinuteBest(t *testing.T, ctx context.Context, pool *pgxpool.Pool, userID int64, daysAgo, watts int) int64 {
	t.Helper()
	start := time.Now().Add(-time.Duration(daysAgo) * 24 * time.Hour)
	activityID := insertTestRide(t, ctx, pool, userID, testRide{start: start, movingSeconds: 1200})
	if _, err := pool.Exec(ctx,
		`INSERT INTO power_curve_points (activity_id, duration_seconds, watts) VALUES ($1, 1200, $2)`,
		activityID, watts,
	); err != nil {
		t.Fatalf("insert power_curve_point: %v", err)
	}
	return activityID
}
