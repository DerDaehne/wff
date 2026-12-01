package enrich_test

// Integration test against a real Postgres instance (migrations
// 000001-000006 applied) and a local fake Open-Meteo server. Skipped if
// DATABASE_URL is unset — see backend/README.md for the scratch-cluster
// invocation.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DerDaehne/wff/internal/enrich"
	"github.com/DerDaehne/wff/internal/openmeteo"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestActivityStoresAvailableWeatherOnceAcrossReruns(t *testing.T) {
	pool := openTestPool(t)
	activityID := storeOutdoorRide(t, pool)
	client := fakeOpenMeteo(t, func() string { return availableWeather })

	result, err := enrich.Activity(context.Background(), pool, client, activityID)
	if err != nil {
		t.Fatalf("enrich.Activity: %v", err)
	}
	if result.BucketsAttempted != 1 || result.BucketsEnriched != 1 || !result.Complete() {
		t.Fatalf("result = %+v, want 1/1 complete", result)
	}

	var temp, windSpeed, windDir, precip float64
	var headwind *float64
	if err := pool.QueryRow(context.Background(),
		`SELECT temperature_celsius, wind_speed_mps, wind_direction_deg, precipitation_mm, headwind_mps
		 FROM enrichment WHERE activity_id = $1`, activityID,
	).Scan(&temp, &windSpeed, &windDir, &precip, &headwind); err != nil {
		t.Fatalf("query enrichment row: %v", err)
	}
	if temp != 19.5 || windSpeed != 4.0 || windDir != 90 || precip != 0.2 {
		t.Fatalf("enrichment row = temp=%v wind=%v dir=%v precip=%v, want 19.5/4.0/90/0.2", temp, windSpeed, windDir, precip)
	}

	// Re-run: must upsert, not duplicate.
	if _, err := enrich.Activity(context.Background(), pool, client, activityID); err != nil {
		t.Fatalf("second enrich.Activity: %v", err)
	}
	var rowCount int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM enrichment WHERE activity_id = $1`, activityID).Scan(&rowCount); err != nil {
		t.Fatalf("count enrichment rows: %v", err)
	}
	if rowCount != 1 {
		t.Fatalf("enrichment row count after re-run = %d, want 1 (upsert, no duplicate)", rowCount)
	}
}

func TestActivityWithoutGPSIsSkipped(t *testing.T) {
	pool := openTestPool(t)
	activityID := insertRideWithoutGPS(t, pool)

	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.Write([]byte(`{}`))
	}))
	defer server.Close()

	result, err := enrich.Activity(context.Background(), pool, openmeteo.New(server.URL), activityID)
	if err != nil {
		t.Fatalf("enrich.Activity: %v", err)
	}
	if result.BucketsAttempted != 0 {
		t.Fatalf("result = %+v, want 0 buckets attempted for a GPS-less activity", result)
	}
	if called {
		t.Fatalf("openmeteo was called for a GPS-less activity, should have been skipped entirely")
	}
}

// insertRideWithoutGPS writes the rows directly, as every fixture file has GPS on two of three records.
func insertRideWithoutGPS(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	ctx := context.Background()
	userID := createTestUser(t, pool)
	var activityID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO activities (user_id, external_uid, sport, started_at, elapsed_seconds, moving_seconds)
		VALUES ($1, $2, 'cycling', now(), 600, 600) RETURNING id`,
		userID, fmt.Sprintf("indoor-%d", userID),
	).Scan(&activityID); err != nil {
		t.Fatalf("insert indoor activity: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO samples (activity_id, time, power_watts, heart_rate) VALUES ($1, now(), 200, 140)`,
		activityID,
	); err != nil {
		t.Fatalf("insert indoor sample: %v", err)
	}
	return activityID
}
