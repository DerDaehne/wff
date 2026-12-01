package ingest_test

// Integration test against a real Postgres instance (migrations 000001-000004
// applied). Skipped if DATABASE_URL is unset — see backend/README.md for the
// scratch-cluster invocation (same pattern as internal/auth/e2e_test.go).

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/muktihari/fit/profile/typedef"

	"github.com/DerDaehne/wff/internal/db"
	"github.com/DerDaehne/wff/internal/fitparse"
	"github.com/DerDaehne/wff/internal/fitparse/fitfixture"
	"github.com/DerDaehne/wff/internal/ingest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestStoreAndDedup(t *testing.T) {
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
	err = pool.QueryRow(ctx,
		`INSERT INTO users (username, display_name) VALUES ($1, $2) RETURNING id`,
		fmt.Sprintf("ingest-test-%d", stamp), "Ingest Test",
	).Scan(&userID)
	if err != nil {
		t.Fatalf("insert test user: %v", err)
	}

	created := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	raw := fitfixture.ValidActivity(999888, created, 20)
	act, err := fitparse.Parse(raw)
	if err != nil {
		t.Fatalf("fitparse.Parse: %v", err)
	}
	externalUID := ingest.ExternalUID(act.FileID, raw)

	activityID, err := ingest.Store(ctx, pool, userID, act, externalUID)
	if err != nil {
		t.Fatalf("Store: %v", err)
	}
	if activityID == 0 {
		t.Fatalf("Store returned activityID = 0")
	}

	var sampleCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM samples WHERE activity_id = $1`, activityID).Scan(&sampleCount); err != nil {
		t.Fatalf("count samples: %v", err)
	}
	if sampleCount != len(act.Samples) {
		t.Fatalf("sample count in DB = %d, want %d", sampleCount, len(act.Samples))
	}

	var lapCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM laps WHERE activity_id = $1`, activityID).Scan(&lapCount); err != nil {
		t.Fatalf("count laps: %v", err)
	}
	if lapCount != len(act.Laps) {
		t.Fatalf("lap count in DB = %d, want %d", lapCount, len(act.Laps))
	}

	// Second insert of the same activity must be rejected, not duplicated.
	_, err = ingest.Store(ctx, pool, userID, act, externalUID)
	if !errors.Is(err, ingest.ErrDuplicateActivity) {
		t.Fatalf("second Store() = %v, want ErrDuplicateActivity", err)
	}

	var activityCount int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM activities WHERE user_id = $1 AND external_uid = $2`,
		userID, externalUID,
	).Scan(&activityCount); err != nil {
		t.Fatalf("count activities: %v", err)
	}
	if activityCount != 1 {
		t.Fatalf("activities row count = %d, want 1 (no duplicate row)", activityCount)
	}

	if err := pool.QueryRow(ctx, `SELECT count(*) FROM samples WHERE activity_id = $1`, activityID).Scan(&sampleCount); err != nil {
		t.Fatalf("count samples after rejected duplicate: %v", err)
	}
	if sampleCount != len(act.Samples) {
		t.Fatalf("sample count after rejected duplicate = %d, want unchanged %d (no partial insert leaked)", sampleCount, len(act.Samples))
	}

	if err := pool.QueryRow(ctx, `SELECT count(*) FROM laps WHERE activity_id = $1`, activityID).Scan(&lapCount); err != nil {
		t.Fatalf("count laps after rejected duplicate: %v", err)
	}
	if lapCount != len(act.Laps) {
		t.Fatalf("lap count after rejected duplicate = %d, want unchanged %d (no partial insert leaked)", lapCount, len(act.Laps))
	}
}

// A real device occasionally emits two Record messages that round to the
// same second (pause/resume, lap boundary). Before #700 that blew up the
// whole samples CopyFrom with a unique_violation on (activity_id, time),
// rejecting the entire ride rather than losing one duplicate second.
func TestStoreDedupesSamplesWithDuplicateTimestamp(t *testing.T) {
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
	err = pool.QueryRow(ctx,
		`INSERT INTO users (username, display_name) VALUES ($1, $2) RETURNING id`,
		fmt.Sprintf("ingest-dup-test-%d", stamp), "Ingest Dup Test",
	).Scan(&userID)
	if err != nil {
		t.Fatalf("insert test user: %v", err)
	}

	created := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	raw := fitfixture.DuplicateTimestampActivity(999889, created, 20)
	act, err := fitparse.Parse(raw)
	if err != nil {
		t.Fatalf("fitparse.Parse: %v", err)
	}
	if len(act.Samples) != 20 {
		t.Fatalf("fixture produced %d samples, want 20", len(act.Samples))
	}

	activityID, err := ingest.Store(ctx, pool, userID, act, ingest.ExternalUID(act.FileID, raw))
	if err != nil {
		t.Fatalf("Store: %v", err)
	}

	var sampleCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM samples WHERE activity_id = $1`, activityID).Scan(&sampleCount); err != nil {
		t.Fatalf("count samples: %v", err)
	}
	// 20 decoded samples, one pair sharing a timestamp -> 19 stored rows.
	if sampleCount != 19 {
		t.Fatalf("sample count in DB = %d, want 19 (one duplicate timestamp merged away)", sampleCount)
	}
}

func TestExternalUIDFallback(t *testing.T) {
	created := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	rawA := fitfixture.ValidActivity(0, created, 5) // SerialNumber 0 -> hash fallback
	rawB := fitfixture.ValidActivity(0, created, 6) // different content -> different hash

	actA, err := fitparse.Parse(rawA)
	if err != nil {
		t.Fatalf("Parse rawA: %v", err)
	}
	actB, err := fitparse.Parse(rawB)
	if err != nil {
		t.Fatalf("Parse rawB: %v", err)
	}

	uidA := ingest.ExternalUID(actA.FileID, rawA)
	uidARepeat := ingest.ExternalUID(actA.FileID, rawA)
	uidB := ingest.ExternalUID(actB.FileID, rawB)

	if uidA != uidARepeat {
		t.Fatalf("ExternalUID not deterministic: %q != %q", uidA, uidARepeat)
	}
	if uidA == uidB {
		t.Fatalf("ExternalUID collided for different content: %q", uidA)
	}
}

// A ride on a trainer (#1954) is stored as indoor, with its sub-sport and
// without a distance, even when the device wrote a distance of 0.
func TestStoreIndoor(t *testing.T) {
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
		fmt.Sprintf("indoor-test-%d", stamp), "Indoor Test",
	).Scan(&userID); err != nil {
		t.Fatalf("insert test user: %v", err)
	}

	created := time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)
	for i, c := range []struct {
		raw          []byte
		wantSubSport *string
	}{
		{fitfixture.HeartRateOnlyActivity(uint32(stamp%1e6), created, 60, typedef.SubSportIndoorCycling, false), strPtr("indoor_cycling")},
		{fitfixture.HeartRateOnlyActivity(uint32(stamp%1e6)+1, created.Add(time.Hour), 60, typedef.SubSportInvalid, true), nil},
	} {
		act, err := fitparse.Parse(c.raw)
		if err != nil {
			t.Fatalf("case %d: Parse: %v", i, err)
		}
		id, err := ingest.Store(ctx, pool, userID, act, ingest.ExternalUID(act.FileID, c.raw))
		if err != nil {
			t.Fatalf("case %d: Store: %v", i, err)
		}
		var (
			indoor   bool
			subSport *string
			distance *float64
		)
		if err := pool.QueryRow(ctx, `SELECT indoor, sub_sport, distance_meters FROM activities WHERE id = $1`, id).
			Scan(&indoor, &subSport, &distance); err != nil {
			t.Fatalf("case %d: read back: %v", i, err)
		}
		if !indoor || distance != nil {
			t.Errorf("case %d: indoor = %v, distance = %v; want true, NULL", i, indoor, distance)
		}
		if (subSport == nil) != (c.wantSubSport == nil) || (subSport != nil && *subSport != *c.wantSubSport) {
			t.Errorf("case %d: sub_sport = %v, want %v", i, subSport, c.wantSubSport)
		}
	}
}

func strPtr(s string) *string { return &s }

var unstorableRides = []struct {
	name  string
	spoil func(*fitparse.Activity)
}{
	{"a sample out of the column's range", func(a *fitparse.Activity) { a.Samples[3].PowerWatts = ptr(1 << 40) }},
	{"a lap out of the column's range", func(a *fitparse.Activity) { a.Laps[1].ElapsedSeconds = 1 << 40 }},
}

func TestStoreFailingPartWayReportsTheCauseAndLeavesNoActivity(t *testing.T) {
	pool := openTestPool(t)
	userID := createTestUser(t, pool, "rider-a")
	for i, c := range unstorableRides {
		t.Run(c.name, func(t *testing.T) {
			raw := fitfixture.ValidActivity(uint32(700+i), time.Date(2026, 7, 21, 8, 0, 0, 0, time.UTC), 10)
			act, err := fitparse.Parse(raw)
			if err != nil {
				t.Fatalf("fitparse.Parse: %v", err)
			}
			c.spoil(act)
			externalUID := ingest.ExternalUID(act.FileID, raw)

			_, err = ingest.Store(context.Background(), pool, userID, act, externalUID)
			if err == nil || !strings.Contains(err.Error(), "greater than maximum value for int4") {
				t.Fatalf("Store = %v, want the out-of-range error", err)
			}
			if n := countActivities(t, pool, userID, externalUID); n != 0 {
				t.Fatalf("activities after failed Store = %d, want 0", n)
			}
		})
	}
}

func openTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set — skipping live-Postgres integration test")
	}
	pool, err := db.Open(context.Background(), dbURL)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func createTestUser(t *testing.T, pool *pgxpool.Pool, prefix string) int64 {
	t.Helper()
	var userID int64
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO users (username, display_name) VALUES ($1, $2) RETURNING id`,
		fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano()), "Rider A",
	).Scan(&userID); err != nil {
		t.Fatalf("insert test user: %v", err)
	}
	return userID
}

func countActivities(t *testing.T, pool *pgxpool.Pool, userID int64, externalUID string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM activities WHERE user_id = $1 AND external_uid = $2`, userID, externalUID,
	).Scan(&n); err != nil {
		t.Fatalf("count activities: %v", err)
	}
	return n
}

func ptr[T any](v T) *T { return &v }
