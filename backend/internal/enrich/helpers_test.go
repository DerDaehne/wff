package enrich_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/db"
	"github.com/DerDaehne/wff/internal/enrich"
	"github.com/DerDaehne/wff/internal/fitparse"
	"github.com/DerDaehne/wff/internal/fitparse/fitfixture"
	"github.com/DerDaehne/wff/internal/ingest"
	"github.com/DerDaehne/wff/internal/openmeteo"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	availableWeather = `{"hourly":{"time":["2026-07-20T08:00"],"temperature_2m":[19.5],"wind_speed_10m":[4.0],"wind_direction_10m":[90],"precipitation":[0.2]}}`
	pendingWeather   = `{"hourly":{"time":["2026-07-20T08:00"],"temperature_2m":[null],"wind_speed_10m":[null],"wind_direction_10m":[null],"precipitation":[null]}}`
)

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

func createTestUser(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	var userID int64
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO users (username, display_name) VALUES ($1, $2) RETURNING id`,
		fmt.Sprintf("rider-a-%d", time.Now().UnixNano()), "Rider A",
	).Scan(&userID); err != nil {
		t.Fatalf("insert test user: %v", err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID); err != nil {
			t.Logf("cleanup: could not delete test user %d: %v", userID, err)
		}
	})
	return userID
}

// storeOutdoorRide stores ten seconds of GPS records, all within the UTC hour 2026-07-20T08, for a new user.
func storeOutdoorRide(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	userID := createTestUser(t, pool)
	raw := fitfixture.ValidActivity(1, time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC), 10)
	act, err := fitparse.Parse(raw)
	if err != nil {
		t.Fatalf("fitparse.Parse: %v", err)
	}
	activityID, err := ingest.Store(context.Background(), pool, userID, act, ingest.ExternalUID(act.FileID, raw))
	if err != nil {
		t.Fatalf("ingest.Store: %v", err)
	}
	return activityID
}

// fakeOpenMeteo answers every request with the JSON that body returns at that moment.
func fakeOpenMeteo(t *testing.T, body func() string) *openmeteo.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body()))
	}))
	t.Cleanup(server.Close)
	return openmeteo.New(server.URL)
}

func isIncomplete(t *testing.T, pool *pgxpool.Pool, activityID int64) bool {
	t.Helper()
	candidates, err := enrich.FindIncomplete(context.Background(), pool)
	if err != nil {
		t.Fatalf("FindIncomplete: %v", err)
	}
	return slices.Contains(candidates, activityID)
}
