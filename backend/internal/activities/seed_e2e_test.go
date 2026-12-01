package activities_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"testing"
	"time"
)

// seededRider is a rider whose rides were written straight into the database, keyed by external_uid.
type seededRider struct {
	username string
	client   *http.Client
	rides    map[string]int64
}

// Three earlier rides form the history, long-ride has every kind of sample plus weather, later-ride must
// never leak into an earlier ride's baseline.
const seedRidesSQL = `
	INSERT INTO activities (user_id, external_uid, sport, started_at, elapsed_seconds, moving_seconds,
	                        distance_meters, elevation_gain_meters, avg_power_watts, normalized_power_watts,
	                        avg_heart_rate, max_heart_rate, intensity_factor, training_stress_score)
	VALUES ($1, 'history-1', 'cycling', '2026-06-01T08:00:00Z', 3100, 3000, 20000, 100, NULL, NULL, 130, 160, NULL, 40),
	       ($1, 'history-2', 'cycling', '2026-06-08T08:00:00Z', 3700, 3600, 25000, 150, NULL, NULL, 132, 165, NULL, 55),
	       ($1, 'history-3', 'cycling', '2026-06-15T08:00:00Z', 4000, 3900, 28000, 200, NULL, NULL, 134, 168, NULL, 60),
	       ($1, 'long-ride', 'cycling', '2026-06-20T08:00:00Z', 3700, 3500, 30000, 126, 179.5, 182, 137, 172, 0.73, 51),
	       ($1, 'no-power-meter', 'cycling', '2026-06-22T18:00:00Z', 2000, 2000, 14000, NULL, NULL, NULL, NULL, 150, NULL, NULL),
	       ($1, 'summary-only', 'cycling', '2026-06-25T17:30:00Z', 1800, 1750, 12000, 60, NULL, NULL, NULL, NULL, NULL, NULL),
	       ($1, 'later-ride', 'cycling', '2026-07-01T08:00:00Z', 15000, 14400, 100000, 900, NULL, NULL, 140, 150, NULL, 200)
	RETURNING external_uid, id`

// long-ride heads north at 30 km/h, climbs 126 m at 5 % from second 1200 and stops for 100 s at half time;
// power stays steady while the pulse drifts up by 5 bpm.
const seedLongRideSamplesSQL = `
	INSERT INTO samples (activity_id, time, lat, lon, altitude_meters, power_watts, heart_rate, cadence, speed_mps)
	SELECT $1, '2026-06-20T08:00:00Z'::timestamptz + make_interval(secs => i), 52.0 + i * 0.000075, 13.0,
	       40 + least(greatest(i - 1200, 0), 300) * 0.42, 170 + i % 20, 135 + i / 600, 85, 8.34
	FROM generate_series(0, 3599) AS i
	WHERE i NOT BETWEEN 1800 AND 1899`

// no-power-meter rides 2000 s at a steady 25 km/h without GPS or power while the pulse drifts up by 3 bpm.
const seedNoPowerMeterSamplesSQL = `
	INSERT INTO samples (activity_id, time, heart_rate, speed_mps)
	SELECT $1, '2026-06-22T18:00:00Z'::timestamptz + make_interval(secs => i), 130 + i / 500, 7.0
	FROM generate_series(0, 1999) AS i`

// A hot north wind blows straight into long-ride ($1); summary-only ($2) has only the hourly headwind
// and a cold morning to go by.
const seedWeatherSQL = `
	INSERT INTO enrichment (activity_id, hour_bucket, lat, lon, temperature_celsius, wind_speed_mps,
	                        wind_direction_deg, headwind_mps)
	VALUES ($1, '2026-06-20T08:00:00Z', 52.0, 13.0, 27, 5, 0, 5),
	       ($1, '2026-06-20T09:00:00Z', 52.2, 13.0, 29, 5, 10, 4.9),
	       ($2, '2026-06-25T17:00:00Z', 52.0, 13.0, 4, 3.5, 200, 3.2)`

// seedRiderWithHistory registers a rider with weight, birth year and sex but no threshold, so the pulse
// zones stand on the observed maximum, and seeds the rides of seedRidesSQL.
func seedRiderWithHistory(t *testing.T, srv *testServer, usernamePrefix string) seededRider {
	t.Helper()
	ctx := context.Background()
	username := fmt.Sprintf("%s-%d", usernamePrefix, time.Now().UnixNano())
	client := srv.registerRider(t, username, username)
	userID := srv.userID(t, username)
	if _, err := srv.pool.Exec(ctx,
		`UPDATE users SET weight_kg = 72, birth_year = 1985, sex = 'female' WHERE id = $1`, userID,
	); err != nil {
		t.Fatalf("seed profile: %v", err)
	}
	rides := seedRides(t, srv, userID)
	if _, err := srv.pool.Exec(ctx, seedLongRideSamplesSQL, rides["long-ride"]); err != nil {
		t.Fatalf("seed samples: %v", err)
	}
	if _, err := srv.pool.Exec(ctx, seedNoPowerMeterSamplesSQL, rides["no-power-meter"]); err != nil {
		t.Fatalf("seed samples: %v", err)
	}
	if _, err := srv.pool.Exec(ctx, seedWeatherSQL, rides["long-ride"], rides["summary-only"]); err != nil {
		t.Fatalf("seed weather: %v", err)
	}
	return seededRider{username: username, client: client, rides: rides}
}

func seedRides(t *testing.T, srv *testServer, userID int64) map[string]int64 {
	t.Helper()
	rows, err := srv.pool.Query(context.Background(), seedRidesSQL, userID)
	if err != nil {
		t.Fatalf("seed rides: %v", err)
	}
	defer rows.Close()
	rides := map[string]int64{}
	for rows.Next() {
		var uid string
		var id int64
		if err := rows.Scan(&uid, &id); err != nil {
			t.Fatalf("scan seeded ride: %v", err)
		}
		rides[uid] = id
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("seed rides: %v", err)
	}
	return rides
}

// assertMatchesGolden compares a JSON response byte for byte with the compacted form of a readable golden file.
func assertMatchesGolden(t *testing.T, body, goldenPath string) {
	t.Helper()
	golden, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden file: %v", err)
	}
	var want bytes.Buffer
	if err := json.Compact(&want, bytes.TrimSpace(golden)); err != nil {
		t.Fatalf("compact golden file %s: %v", goldenPath, err)
	}
	want.WriteByte('\n')
	if body != want.String() {
		t.Errorf("response differs from %s\n got: %s\nwant: %s", goldenPath, body, want.String())
	}
}

// withNamedIDs swaps the ids in one JSON field for stable names, so a golden file can pin the rest of the body.
func withNamedIDs(body, field string, names map[string]int64) string {
	nameOf := map[string]string{}
	for name, id := range names {
		nameOf[strconv.FormatInt(id, 10)] = name
	}
	pattern := regexp.MustCompile(`"` + field + `":(\d+)([,}])`)
	return pattern.ReplaceAllStringFunc(body, func(match string) string {
		m := pattern.FindStringSubmatch(match)
		name, ok := nameOf[m[1]]
		if !ok {
			return match
		}
		return `"` + field + `":"` + name + `"` + m[2]
	})
}

// assertErrorResponse checks a GET's status and its exact error text, which the frontend shows to riders.
func assertErrorResponse(t *testing.T, client *http.Client, url string, wantStatus int, wantText string) {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	var body bytes.Buffer
	body.ReadFrom(resp.Body)
	if resp.StatusCode != wantStatus || body.String() != wantText {
		t.Errorf("GET %s = %d %q, want %d %q", url, resp.StatusCode, body.String(), wantStatus, wantText)
	}
}
