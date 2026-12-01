package bikes_test

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// A virtual ride is indoor yet has km; a bike's speed is measured over the time outside, so those km stay out.
func TestKmRiddenIndoorsDoNotSpeedUpABikesAverage(t *testing.T) {
	srv := startTestServer(t)
	username := fmt.Sprintf("bike-virtual-%d", time.Now().UnixNano())
	rider := srv.registerRider(t, username, "Bike Virtual")
	road := createBike(t, rider, srv.url, "Rennrad")

	ctx := context.Background()
	var userID int64
	if err := srv.pool.QueryRow(ctx, `SELECT id FROM users WHERE username = $1`, username).Scan(&userID); err != nil {
		t.Fatalf("look up rider: %v", err)
	}
	for i, indoor := range []bool{false, true} {
		if _, err := srv.pool.Exec(ctx, `
			INSERT INTO activities (user_id, external_uid, sport, started_at, elapsed_seconds, moving_seconds,
			                        distance_meters, indoor, bike_id)
			VALUES ($1, $2, 'cycling', $3, 3600, 3600, 30000, $4, $5)`,
			userID, fmt.Sprintf("virtual-%d", i), time.Date(2026, 7, 20+i, 8, 0, 0, 0, time.UTC), indoor, road.ID,
		); err != nil {
			t.Fatalf("insert ride: %v", err)
		}
	}

	got := findBike(t, listBikes(t, rider, srv.url), road.ID)
	if got.DistanceKm != 60 {
		t.Errorf("distance = %v km, want 60: the bike's distance still counts every km", got.DistanceKm)
	}
	if got.AvgSpeedKmh != 30 {
		t.Errorf("avg speed = %v km/h, want 30: 30 km outside in one hour", got.AvgSpeedKmh)
	}
}
