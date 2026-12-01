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

func TestStoreSavesRideOnceAndRejectsItsDuplicate(t *testing.T) {
	pool := openTestPool(t)
	userID := createTestUser(t, pool, "rider-a")
	raw := fitfixture.ValidActivity(999888, time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC), 20)
	act := parse(t, raw)
	externalUID := ingest.ExternalUID(act.FileID, raw)

	activityID, err := ingest.Store(context.Background(), pool, userID, act, externalUID)
	if err != nil {
		t.Fatalf("Store: %v", err)
	}
	if activityID == 0 {
		t.Fatalf("Store returned activityID = 0")
	}
	assertStoredRows(t, pool, activityID, act, "after Store")

	_, err = ingest.Store(context.Background(), pool, userID, act, externalUID)
	if !errors.Is(err, ingest.ErrDuplicateActivity) {
		t.Fatalf("second Store() = %v, want ErrDuplicateActivity", err)
	}
	if n := countActivities(t, pool, userID, externalUID); n != 1 {
		t.Fatalf("activities row count = %d, want 1 (no duplicate row)", n)
	}
	assertStoredRows(t, pool, activityID, act, "after rejected duplicate (no partial insert leaked)")
}

// assertStoredRows checks that activityID has exactly act's samples and laps in the database.
func assertStoredRows(t *testing.T, pool *pgxpool.Pool, activityID int64, act *fitparse.Activity, when string) {
	t.Helper()
	if n := countRows(t, pool, "samples", activityID); n != len(act.Samples) {
		t.Fatalf("sample count %s = %d, want %d", when, n, len(act.Samples))
	}
	if n := countRows(t, pool, "laps", activityID); n != len(act.Laps) {
		t.Fatalf("lap count %s = %d, want %d", when, n, len(act.Laps))
	}
}

// A real device occasionally emits two Record messages that round to the
// same second (pause/resume, lap boundary). Before #700 that blew up the
// whole samples CopyFrom with a unique_violation on (activity_id, time),
// rejecting the entire ride rather than losing one duplicate second.
func TestStoreDedupesSamplesWithDuplicateTimestamp(t *testing.T) {
	pool := openTestPool(t)
	userID := createTestUser(t, pool, "rider-a")
	raw := fitfixture.DuplicateTimestampActivity(999889, time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC), 20)
	act := parse(t, raw)
	if len(act.Samples) != 20 {
		t.Fatalf("fixture produced %d samples, want 20", len(act.Samples))
	}

	activityID, err := ingest.Store(context.Background(), pool, userID, act, ingest.ExternalUID(act.FileID, raw))
	if err != nil {
		t.Fatalf("Store: %v", err)
	}

	// 20 decoded samples, one pair sharing a timestamp -> 19 stored rows.
	if n := countRows(t, pool, "samples", activityID); n != 19 {
		t.Fatalf("sample count in DB = %d, want 19 (one duplicate timestamp merged away)", n)
	}
}

func TestExternalUIDWithoutSerialNumberIsDeterministicPerContent(t *testing.T) {
	created := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	rawA := fitfixture.ValidActivity(0, created, 5) // SerialNumber 0 -> hash fallback
	rawB := fitfixture.ValidActivity(0, created, 6) // different content -> different hash
	actA := parse(t, rawA)
	actB := parse(t, rawB)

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

var indoorStart = time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)

var indoorRides = []struct {
	name         string
	raw          []byte
	wantSubSport *string
}{
	{"trainer with sub-sport", fitfixture.HeartRateOnlyActivity(101, indoorStart, 60, typedef.SubSportIndoorCycling, false), ptr("indoor_cycling")},
	{"trainer without sub-sport, distance 0", fitfixture.HeartRateOnlyActivity(102, indoorStart.Add(time.Hour), 60, typedef.SubSportInvalid, true), nil},
}

// A ride on a trainer (#1954) is stored as indoor, with its sub-sport and
// without a distance, even when the device wrote a distance of 0.
func TestStoreSavesTrainerRideAsIndoorWithSubSportAndNoDistance(t *testing.T) {
	pool := openTestPool(t)
	userID := createTestUser(t, pool, "rider-a")
	for _, c := range indoorRides {
		t.Run(c.name, func(t *testing.T) {
			act := parse(t, c.raw)
			id, err := ingest.Store(context.Background(), pool, userID, act, ingest.ExternalUID(act.FileID, c.raw))
			if err != nil {
				t.Fatalf("Store: %v", err)
			}
			var (
				indoor   bool
				subSport *string
				distance *float64
			)
			if err := pool.QueryRow(context.Background(), `SELECT indoor, sub_sport, distance_meters FROM activities WHERE id = $1`, id).
				Scan(&indoor, &subSport, &distance); err != nil {
				t.Fatalf("read back: %v", err)
			}
			if !indoor || distance != nil {
				t.Errorf("indoor = %v, distance = %v; want true, NULL", indoor, distance)
			}
			if (subSport == nil) != (c.wantSubSport == nil) || (subSport != nil && *subSport != *c.wantSubSport) {
				t.Errorf("sub_sport = %v, want %v", subSport, c.wantSubSport)
			}
		})
	}
}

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
			act := parse(t, raw)
			c.spoil(act)
			externalUID := ingest.ExternalUID(act.FileID, raw)

			_, err := ingest.Store(context.Background(), pool, userID, act, externalUID)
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

// countRows counts table's rows of activityID; table is one of the test's own constants.
func countRows(t *testing.T, pool *pgxpool.Pool, table string, activityID int64) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM `+table+` WHERE activity_id = $1`, activityID,
	).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func parse(t *testing.T, raw []byte) *fitparse.Activity {
	t.Helper()
	act, err := fitparse.Parse(raw)
	if err != nil {
		t.Fatalf("fitparse.Parse: %v", err)
	}
	return act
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
