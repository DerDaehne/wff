package analyze_test

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/analyze"
	"github.com/DerDaehne/wff/internal/db"
	"github.com/DerDaehne/wff/internal/fitparse"
	"github.com/DerDaehne/wff/internal/fitparse/fitfixture"
	"github.com/DerDaehne/wff/internal/ingest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestActivityPersistsPowerMetrics(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	userID := insertTestRider(t, ctx, pool, "power-metrics-rider", testRider{ftpWatts: new(250)})
	activityID := storeAndAnalyzeFixtureRide(t, ctx, pool, userID)

	np, ifactor, tss := storedLoadMetrics(t, ctx, pool, activityID)
	if np == nil || ifactor == nil || tss == nil {
		t.Fatalf("metrics = np=%v if=%v tss=%v, want all non-nil (fitfixture rides have power samples + FTP is set)", np, ifactor, tss)
	}
	if *np <= 0 || *ifactor <= 0 || *tss <= 0 {
		t.Fatalf("metrics = np=%v if=%v tss=%v, want all positive", *np, *ifactor, *tss)
	}
}

func TestActivityStoresNoTSSWithoutFTP(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	userID := insertTestRider(t, ctx, pool, "no-ftp-rider", testRider{})
	activityID := storeAndAnalyzeFixtureRide(t, ctx, pool, userID)

	if tss := storedTSS(t, ctx, pool, activityID); tss != nil {
		t.Fatalf("training_stress_score = %v, want nil (no FTP configured)", *tss)
	}
}

// storeAndAnalyzeFixtureRide ingests a one-minute fitfixture ride, which has power samples.
func storeAndAnalyzeFixtureRide(t *testing.T, ctx context.Context, pool *pgxpool.Pool, userID int64) int64 {
	t.Helper()
	created := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	raw := fitfixture.ValidActivity(uint32(time.Now().UnixNano()%1_000_000+1), created, 60)
	act, err := fitparse.Parse(raw)
	if err != nil {
		t.Fatalf("fitparse.Parse: %v", err)
	}
	activityID, err := ingest.Store(ctx, pool, userID, act, ingest.ExternalUID(act.FileID, raw))
	if err != nil {
		t.Fatalf("ingest.Store: %v", err)
	}
	if err := analyze.Activity(ctx, pool, activityID); err != nil {
		t.Fatalf("analyze.Activity: %v", err)
	}
	return activityID
}

// The external test package cannot see analyze_helpers_test.go, so it has its own versions of these steps.

// openTestDatabase connects to DATABASE_URL, skipping the test without it (setup: backend/README.md).
func openTestDatabase(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set — skipping live-Postgres integration test")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, dbURL)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(pool.Close)
	return ctx, pool
}

// testRider is the profile a test gives its rider; a nil field stays NULL, as if never entered.
type testRider struct {
	ftpWatts, lthrBpm, birthYear *int
}

// insertTestRider adds a rider shown as name, with a username unique to this run, and returns its id.
func insertTestRider(t *testing.T, ctx context.Context, pool *pgxpool.Pool, name string, profile testRider) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(ctx, `
		INSERT INTO users (username, display_name, ftp_watts, lthr_bpm, birth_year)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		fmt.Sprintf("%s-%d", name, time.Now().UnixNano()), name, profile.ftpWatts, profile.lthrBpm, profile.birthYear,
	).Scan(&id)
	if err != nil {
		t.Fatalf("insert rider %s: %v", name, err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, id); err != nil {
			t.Logf("cleanup: could not delete test user %d: %v", id, err)
		}
	})
	return id
}

// testRide is one cycling activity; a nil metric stays NULL, as for a ride whose device did not record it.
type testRide struct {
	start                           time.Time
	movingSeconds, pausedSeconds    int // elapsed time is their sum
	elevationGainMeters             *float64
	avgHeartRate, maxHeartRate, tss *float64
	indoor                          bool
}

var testRideCount atomic.Int64

func insertTestRide(t *testing.T, ctx context.Context, pool *pgxpool.Pool, userID int64, ride testRide) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(ctx, `
		INSERT INTO activities (user_id, external_uid, sport, started_at, elapsed_seconds, moving_seconds,
		                        elevation_gain_meters, avg_heart_rate, max_heart_rate, training_stress_score, indoor)
		VALUES ($1, $2, 'cycling', $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
		userID, fmt.Sprintf("test-ride-%d", testRideCount.Add(1)), ride.start,
		ride.movingSeconds+ride.pausedSeconds, ride.movingSeconds, ride.elevationGainMeters,
		ride.avgHeartRate, ride.maxHeartRate, ride.tss, ride.indoor,
	).Scan(&id)
	if err != nil {
		t.Fatalf("insert ride: %v", err)
	}
	return id
}

// storedTSS reads an activity's training_stress_score; nil means none was computed.
func storedTSS(t *testing.T, ctx context.Context, pool *pgxpool.Pool, activityID int64) *float64 {
	t.Helper()
	var tss *float64
	if err := pool.QueryRow(ctx,
		`SELECT training_stress_score FROM activities WHERE id = $1`, activityID,
	).Scan(&tss); err != nil {
		t.Fatalf("query training_stress_score: %v", err)
	}
	return tss
}

func storedLoadMetrics(t *testing.T, ctx context.Context, pool *pgxpool.Pool, activityID int64) (np, ifactor, tss *float64) {
	t.Helper()
	if err := pool.QueryRow(ctx,
		`SELECT normalized_power_watts, intensity_factor, training_stress_score FROM activities WHERE id = $1`,
		activityID,
	).Scan(&np, &ifactor, &tss); err != nil {
		t.Fatalf("query activity metrics: %v", err)
	}
	return np, ifactor, tss
}
