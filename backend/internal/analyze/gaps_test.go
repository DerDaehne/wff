package analyze_test

// Integration test against a real Postgres instance. Skipped if DATABASE_URL
// is unset — see backend/README.md for the scratch-cluster invocation.

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/analyze"
	"github.com/DerDaehne/wff/internal/db"
)

// A rider who has only been on the trainer lately (#1959) is not sent up a
// hill, is asked for the weight for calories, and gets the threshold test as a
// trainer session — still, while the app only has an estimate.
func TestDataGapsTrainerOnly(t *testing.T) {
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
		`INSERT INTO users (username, display_name) VALUES ($1, $2) RETURNING id`,
		fmt.Sprintf("gaps-trainer-%d", stamp), "Trainer Gaps Test",
	).Scan(&userID); err != nil {
		t.Fatalf("insert test user: %v", err)
	}
	ride := func(name string, indoor bool, gain *float64, daysAgo int) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
			INSERT INTO activities (user_id, external_uid, sport, started_at, elapsed_seconds, moving_seconds,
			                        avg_heart_rate, max_heart_rate, elevation_gain_meters, indoor)
			VALUES ($1, $2, 'cycling', now() - make_interval(days => $3), 3600, 3600, 140, 170, $4, $5)`,
			userID, fmt.Sprintf("%s-%d", name, stamp), daysAgo, gain, indoor,
		); err != nil {
			t.Fatalf("insert %s: %v", name, err)
		}
	}
	keys := func(gaps []analyze.Gap) map[string]analyze.Gap {
		m := map[string]analyze.Gap{}
		for _, g := range gaps {
			m[g.Key] = g
		}
		return m
	}
	estimate := analyze.Estimates{LTHRBpm: &analyze.Estimate{Value: 160}}

	ride("trainer-1", true, nil, 3)
	ride("trainer-2", true, nil, 10)
	gaps, err := analyze.DataGaps(ctx, pool, userID, estimate)
	if err != nil {
		t.Fatalf("DataGaps: %v", err)
	}
	got := keys(gaps)
	if _, ok := got[analyze.GapClimb]; ok {
		t.Errorf("trainer only: climb gap shown")
	}
	if g, ok := got[analyze.GapWeight]; !ok || !strings.Contains(g.Unlocks, "Kalorien") {
		t.Errorf("trainer only: weight gap = %+v, want the calories one", g)
	}
	if g, ok := got[analyze.GapThreshold]; !ok || !strings.Contains(g.Instruction, "Trainer") || !strings.Contains(g.Unlocks, "Schätzung") {
		t.Errorf("trainer only, estimate exists: threshold gap = %+v, want the trainer test with the estimate's words", g)
	}

	ride("outside", false, ptr(12.0), 5)
	got = keys(must(analyze.DataGaps(ctx, pool, userID, estimate)))
	if _, ok := got[analyze.GapClimb]; !ok {
		t.Errorf("with an outdoor ride and no climb: climb gap missing")
	}
	if g := got[analyze.GapThreshold]; strings.Contains(g.Instruction, "Trainer") {
		t.Errorf("with an outdoor ride: threshold test still the trainer one")
	}

	if _, err := pool.Exec(ctx, `UPDATE users SET lthr_bpm = 160 WHERE id = $1`, userID); err != nil {
		t.Fatalf("set lthr: %v", err)
	}
	got = keys(must(analyze.DataGaps(ctx, pool, userID, estimate)))
	if _, ok := got[analyze.GapThreshold]; ok {
		t.Errorf("threshold entered: threshold gap still shown")
	}
}

func ptr[T any](v T) *T { return &v }

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
