package analyze_test

// Needs Postgres via DATABASE_URL and skips without it; backend/README.md shows how to start one.

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/analyze"
	"github.com/DerDaehne/wff/internal/db"
)

func almostEqual(a, b, tolerance float64) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d <= tolerance
}

func TestActivityHRFallbackWhenNoPowerData(t *testing.T) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set — skipping live-Postgres integration test")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, dbURL)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer pool.Close()

	stamp := time.Now().UnixNano()
	var userID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO users (username, display_name, lthr_bpm) VALUES ($1, $2, $3) RETURNING id`,
		fmt.Sprintf("hr-fallback-%d", stamp), "HR Fallback Test", 165,
	).Scan(&userID); err != nil {
		t.Fatalf("insert test user: %v", err)
	}

	// Built by hand because fitfixture always records power; this ride has heart rate only.
	var activityID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO activities (user_id, external_uid, sport, started_at, elapsed_seconds, moving_seconds)
		VALUES ($1, $2, 'cycling', now(), 3600, 3600) RETURNING id`,
		userID, fmt.Sprintf("hr-only-%d", stamp),
	).Scan(&activityID); err != nil {
		t.Fatalf("insert HR-only activity: %v", err)
	}
	// 150 bpm once a second for an hour, like a real recording: the load integrates over the sample gaps.
	if _, err := pool.Exec(ctx, `
		INSERT INTO samples (activity_id, time, heart_rate)
		SELECT $1, now() + make_interval(secs => g), 150 FROM generate_series(0, 3600) g`,
		activityID,
	); err != nil {
		t.Fatalf("insert HR samples: %v", err)
	}

	if err := analyze.Activity(ctx, pool, activityID); err != nil {
		t.Fatalf("analyze.Activity: %v", err)
	}

	var np, ifactor, tss *float64
	if err := pool.QueryRow(ctx,
		`SELECT normalized_power_watts, intensity_factor, training_stress_score FROM activities WHERE id = $1`,
		activityID,
	).Scan(&np, &ifactor, &tss); err != nil {
		t.Fatalf("query activity metrics: %v", err)
	}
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

func TestActivityHRFallbackNoOpWithoutLTHR(t *testing.T) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set — skipping live-Postgres integration test")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, dbURL)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer pool.Close()

	stamp := time.Now().UnixNano()
	var userID int64
	// No threshold entered and no ride with a maximum pulse to assume one from: nothing to load against.
	if err := pool.QueryRow(ctx,
		`INSERT INTO users (username, display_name) VALUES ($1, $2) RETURNING id`,
		fmt.Sprintf("hr-nolthr-%d", stamp), "No LTHR Test",
	).Scan(&userID); err != nil {
		t.Fatalf("insert test user: %v", err)
	}

	var activityID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO activities (user_id, external_uid, sport, started_at, elapsed_seconds, moving_seconds)
		VALUES ($1, $2, 'cycling', now(), 3600, 3600) RETURNING id`,
		userID, fmt.Sprintf("hr-nolthr-act-%d", stamp),
	).Scan(&activityID); err != nil {
		t.Fatalf("insert activity: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO samples (activity_id, time, heart_rate) VALUES ($1, now(), 150)`, activityID,
	); err != nil {
		t.Fatalf("insert HR sample: %v", err)
	}

	if err := analyze.Activity(ctx, pool, activityID); err != nil {
		t.Fatalf("analyze.Activity: %v", err)
	}

	var tss *float64
	if err := pool.QueryRow(ctx,
		`SELECT training_stress_score FROM activities WHERE id = $1`, activityID,
	).Scan(&tss); err != nil {
		t.Fatalf("query training_stress_score: %v", err)
	}
	if tss != nil {
		t.Fatalf("training_stress_score = %v, want nil (no LTHR configured)", *tss)
	}
}

// A café stop is no half hour at riding intensity, and rows scored by the old average formula get rescored.
func TestRecomputeHeartRateLoadDropsStopsAndFixesOldRows(t *testing.T) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set — skipping live-Postgres integration test")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, dbURL)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer pool.Close()

	stamp := time.Now().UnixNano()
	var userID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO users (username, display_name, lthr_bpm) VALUES ($1, $2, $3) RETURNING id`,
		fmt.Sprintf("hr-stop-%d", stamp), "HR Stop Test", 165,
	).Scan(&userID); err != nil {
		t.Fatalf("insert test user: %v", err)
	}

	// Two half hours at 150 bpm around a 30-minute stop, with a wrong TSS stored as if by the old formula.
	var activityID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO activities (user_id, external_uid, sport, started_at,
			elapsed_seconds, moving_seconds, avg_heart_rate, training_stress_score)
		VALUES ($1, $2, 'cycling', now(), 9000, 3600, 150, 999) RETURNING id`,
		userID, fmt.Sprintf("hr-stop-act-%d", stamp),
	).Scan(&activityID); err != nil {
		t.Fatalf("insert activity: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO samples (activity_id, time, heart_rate)
		SELECT $1::bigint, now() + make_interval(secs => g), 150 FROM generate_series(0, 1800) g
		UNION ALL
		SELECT $1::bigint, now() + make_interval(secs => g + 3600), 150 FROM generate_series(0, 1800) g`,
		activityID,
	); err != nil {
		t.Fatalf("insert HR samples: %v", err)
	}

	if err := analyze.RecomputeHeartRateLoad(ctx, pool); err != nil {
		t.Fatalf("analyze.RecomputeHeartRateLoad: %v", err)
	}

	var tss *float64
	if err := pool.QueryRow(ctx,
		`SELECT training_stress_score FROM activities WHERE id = $1`, activityID,
	).Scan(&tss); err != nil {
		t.Fatalf("query training_stress_score: %v", err)
	}
	// 3600 recorded seconds, the 30-minute gap contributing nothing.
	ifactor := 150.0 / 165.0
	wantTSS := ifactor * ifactor * 100
	if tss == nil || !almostEqual(*tss, wantTSS, 1e-6) {
		t.Errorf("training_stress_score = %v, want ~%v (the stop must not count)", tss, wantTSS)
	}
}

// Without an entered threshold the load assumes 92 % of the hardest plausible pulse until one is entered.
func TestActivityHRAssumedThreshold(t *testing.T) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set — skipping live-Postgres integration test")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, dbURL)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer pool.Close()

	stamp := time.Now().UnixNano()
	var userID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO users (username, display_name, birth_year) VALUES ($1, $2, $3) RETURNING id`,
		fmt.Sprintf("hr-assumed-%d", stamp), "Assumed LTHR Test", time.Now().Year()-46,
	).Scan(&userID); err != nil {
		t.Fatalf("insert test user: %v", err)
	}
	// A trainer ride: pulse only, its hardest moment 180 bpm (plausible at 46).
	var activityID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO activities (user_id, external_uid, sport, started_at, elapsed_seconds, moving_seconds,
		                        avg_heart_rate, max_heart_rate, indoor)
		VALUES ($1, $2, 'cycling', now(), 3600, 3600, 150, 180, true) RETURNING id`,
		userID, fmt.Sprintf("hr-assumed-act-%d", stamp),
	).Scan(&activityID); err != nil {
		t.Fatalf("insert activity: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO samples (activity_id, time, heart_rate)
		SELECT $1, now() + make_interval(secs => g), 150 FROM generate_series(0, 3600) g`,
		activityID,
	); err != nil {
		t.Fatalf("insert HR samples: %v", err)
	}

	check := func(label string, wantLTHR float64, wantAssumed bool) {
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
	check("assumed", 166, true) // round(180 × 0.92)

	if _, err := pool.Exec(ctx, `UPDATE users SET lthr_bpm = 165 WHERE id = $1`, userID); err != nil {
		t.Fatalf("set lthr: %v", err)
	}
	check("entered", 165, false)
}
