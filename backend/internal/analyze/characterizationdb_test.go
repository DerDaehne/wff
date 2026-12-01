package analyze

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"
)

// characterizationDB holds the riders one characterization test created in the live database.
type characterizationDB struct {
	t       *testing.T
	ctx     context.Context
	pool    *pgxpool.Pool
	stamp   int64
	userIDs []int64
}

// characterizationRide is one activities row; nil pointers stay NULL.
type characterizationRide struct {
	startedAt           time.Time
	movingSeconds       int
	distanceMeters      *float64
	elevationGainMeters *float64
	tss                 *float64
	avgHeartRate        *float64
	maxHeartRate        *float64
	indoor              bool
}

// characterizationSamples is a run of equal readings, one every stepSeconds; nil columns stay NULL.
type characterizationSamples struct {
	count     int
	heartRate *int
	power     *int
}

func openCharacterizationDB(t *testing.T) *characterizationDB {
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
	c := &characterizationDB{t: t, ctx: ctx, pool: pool, stamp: time.Now().UnixNano()}
	t.Cleanup(c.deleteUsersAndClose)
	return c
}

// deleteUsersAndClose runs even after a failure: some queries read every user in the database.
func (c *characterizationDB) deleteUsersAndClose() {
	if _, err := c.pool.Exec(c.ctx, `DELETE FROM users WHERE id = ANY($1)`, c.userIDs); err != nil {
		c.t.Logf("cleanup: could not delete test users: %v", err)
	}
	c.pool.Close()
}

func (c *characterizationDB) user(displayName string) int64 {
	c.t.Helper()
	var id int64
	if err := c.pool.QueryRow(c.ctx,
		`INSERT INTO users (username, display_name) VALUES ($1, $2) RETURNING id`,
		fmt.Sprintf("characterization-%d-%d", c.stamp, len(c.userIDs)), displayName,
	).Scan(&id); err != nil {
		c.t.Fatalf("insert user %s: %v", displayName, err)
	}
	c.userIDs = append(c.userIDs, id)
	return id
}

func (c *characterizationDB) exec(sql string, args ...any) {
	c.t.Helper()
	if _, err := c.pool.Exec(c.ctx, sql, args...); err != nil {
		c.t.Fatalf("exec %q: %v", sql, err)
	}
}

func (c *characterizationDB) ride(userID int64, r characterizationRide) int64 {
	c.t.Helper()
	var id int64
	if err := c.pool.QueryRow(c.ctx, `
		INSERT INTO activities
			(user_id, external_uid, sport, started_at, elapsed_seconds, moving_seconds, distance_meters,
			 elevation_gain_meters, training_stress_score, avg_heart_rate, max_heart_rate, indoor)
		VALUES ($1, $2, 'cycling', $3, $4, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id`,
		userID, fmt.Sprintf("characterization-%d-%s", c.stamp, r.startedAt.Format(time.RFC3339Nano)),
		r.startedAt, r.movingSeconds, r.distanceMeters, r.elevationGainMeters, r.tss,
		r.avgHeartRate, r.maxHeartRate, r.indoor,
	).Scan(&id); err != nil {
		c.t.Fatalf("insert ride: %v", err)
	}
	return id
}

// samples writes the runs back to back, starting at from, one reading every stepSeconds.
func (c *characterizationDB) samples(activityID int64, from time.Time, stepSeconds int, runs ...characterizationSamples) {
	c.t.Helper()
	offset := 0
	for _, run := range runs {
		c.exec(`
			INSERT INTO samples (activity_id, time, heart_rate, power_watts)
			SELECT $1, $2::timestamptz + make_interval(secs => (g + $3) * $4), $5::int, $6::int
			FROM generate_series(0, $7 - 1) g`,
			activityID, from, offset, stepSeconds, run.heartRate, run.power, run.count)
		offset += run.count
	}
}

// assertCharacterizationJSON compares got, marshalled with indentation, with the pinned JSON text.
func assertCharacterizationJSON(t *testing.T, got any, want string) {
	t.Helper()
	gotJSON, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(gotJSON) != want {
		t.Errorf("output changed.\ngot:\n%s\nwant:\n%s", gotJSON, want)
	}
}
