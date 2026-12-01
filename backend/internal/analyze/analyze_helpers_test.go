package analyze

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"
)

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
	compareOptIn                 bool
}

// insertTestRider adds a rider shown as name, with a username unique to this run, and returns its id.
func insertTestRider(t *testing.T, ctx context.Context, pool *pgxpool.Pool, name string, profile testRider) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(ctx, `
		INSERT INTO users (username, display_name, ftp_watts, lthr_bpm, birth_year, compare_opt_in)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		fmt.Sprintf("%s-%d", name, time.Now().UnixNano()), name,
		profile.ftpWatts, profile.lthrBpm, profile.birthYear, profile.compareOptIn,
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
	start                               time.Time
	movingSeconds, pausedSeconds        int // elapsed time is their sum
	distanceMeters, elevationGainMeters *float64
	avgHeartRate, maxHeartRate, tss     *float64
	indoor                              bool
}

var testRideCount atomic.Int64

func insertTestRide(t *testing.T, ctx context.Context, pool *pgxpool.Pool, userID int64, ride testRide) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(ctx, `
		INSERT INTO activities (user_id, external_uid, sport, started_at, elapsed_seconds, moving_seconds,
		                        distance_meters, elevation_gain_meters, avg_heart_rate, max_heart_rate,
		                        training_stress_score, indoor)
		VALUES ($1, $2, 'cycling', $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id`,
		userID, fmt.Sprintf("test-ride-%d", testRideCount.Add(1)), ride.start,
		ride.movingSeconds+ride.pausedSeconds, ride.movingSeconds, ride.distanceMeters, ride.elevationGainMeters,
		ride.avgHeartRate, ride.maxHeartRate, ride.tss, ride.indoor,
	).Scan(&id)
	if err != nil {
		t.Fatalf("insert ride: %v", err)
	}
	return id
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
