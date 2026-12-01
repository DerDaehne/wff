package profile_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"
)

// refusedSettings are the plausibility checks a PATCH must fail with, each with the text the profile page shows.
var refusedSettings = []struct {
	name, body, wantText string
}{
	{"a body that is not JSON", `{"ftp_watts":`, "invalid request\n"},
	{"an FTP of zero", `{"ftp_watts":0}`, "ftp_watts must be positive\n"},
	{"a threshold heart rate of zero", `{"lthr_bpm":0}`, "lthr_bpm must be positive\n"},
	{"a weight below 20 kg", `{"weight_kg":19.9}`, "weight_kg must be between 20 and 300\n"},
	{"a weight above 300 kg", `{"weight_kg":300.1}`, "weight_kg must be between 20 and 300\n"},
	{"an unknown primary metric", `{"primary_metric":"watts"}`, "unknown primary_metric\n"},
	{"a birth year before 1900", `{"birth_year":1899}`, "birth_year is out of range\n"},
	{"a birth year less than ten years ago", fmt.Sprintf(`{"birth_year":%d}`, time.Now().Year()-9), "birth_year is out of range\n"},
	{"an unknown sex", `{"sex":"divers"}`, "unknown sex\n"},
	{"a valid FTP next to an invalid threshold", `{"ftp_watts":300,"lthr_bpm":-1}`, "lthr_bpm must be positive\n"},
}

// acceptedSettings sit exactly on the plausibility limits or use every allowed value kind.
var acceptedSettings = []struct {
	name, body, field string
	want              any
}{
	{"a weight of exactly 20 kg", `{"weight_kg":20}`, "weight_kg", 20.0},
	{"a weight of exactly 300 kg", `{"weight_kg":300}`, "weight_kg", 300.0},
	{"the birth year 1900", `{"birth_year":1900}`, "birth_year", 1900.0},
	{"a birth year exactly ten years ago", fmt.Sprintf(`{"birth_year":%d}`, time.Now().Year()-10), "birth_year", float64(time.Now().Year() - 10)},
	{"a known primary metric", `{"primary_metric":"elevation"}`, "primary_metric", "elevation"},
	{"a known sex", `{"sex":"female"}`, "sex", "female"},
}

func TestSettingsUpdateRefusesImplausibleValuesWithTheirReason(t *testing.T) {
	srv := startTestServer(t)
	client := srv.registerRider(t, fmt.Sprintf("settings-limits-%d", time.Now().UnixNano()), "Settings Limits")
	patchJSON(t, client, srv.url+"/api/me/settings", `{"ftp_watts":250,"lthr_bpm":165}`)

	for _, tc := range refusedSettings {
		t.Run(tc.name+" is refused and changes nothing", func(t *testing.T) {
			assertSettingsRefused(t, client, srv.url, tc.body, tc.wantText)
			got := getJSON(t, client, srv.url+"/api/me/settings")
			if got["ftp_watts"] != 250.0 || got["lthr_bpm"] != 165.0 {
				t.Errorf("settings after a refused PATCH = %v, want ftp 250 and lthr 165 unchanged", got)
			}
		})
	}
	for _, tc := range acceptedSettings {
		t.Run(tc.name+" is accepted", func(t *testing.T) {
			if got := patchJSON(t, client, srv.url+"/api/me/settings", tc.body)[tc.field]; got != tc.want {
				t.Errorf("%s after PATCH %s = %v, want %v", tc.field, tc.body, got, tc.want)
			}
		})
	}
}

// loadInputChanges say which PATCH must rescore rides that have no load yet; the others must leave them alone.
var loadInputChanges = []struct {
	name, body  string
	wantRescore bool
}{
	{"a new weight leaves rides without a load alone", `{"weight_kg":72}`, false},
	{"a new primary metric leaves rides without a load alone", `{"primary_metric":"speed"}`, false},
	{"a new FTP rescores rides without a load", `{"ftp_watts":250}`, true},
	{"a new threshold heart rate rescores rides without a load", `{"lthr_bpm":165}`, true},
	{"a new birth year rescores rides without a load", `{"birth_year":1985}`, true},
}

func TestSettingsThatMoveTheLoadRescoreRidesWithoutOne(t *testing.T) {
	srv := startTestServer(t)
	username := fmt.Sprintf("settings-rescore-%d", time.Now().UnixNano())
	client := srv.registerRider(t, username, "Settings Rescore")
	// Set behind the handler's back, so the seeded ride stays unscored until a PATCH rescores it.
	srv.execSQL(t, `UPDATE users SET ftp_watts = 250 WHERE username = $1`, username)
	rideID := seedPowerRideWithoutLoad(t, srv, username)

	for _, tc := range loadInputChanges {
		t.Run(tc.name, func(t *testing.T) {
			srv.execSQL(t, `UPDATE activities SET training_stress_score = NULL WHERE id = $1`, rideID)
			patchJSON(t, client, srv.url+"/api/me/settings", tc.body)
			if scored := hasLoad(t, srv, rideID); scored != tc.wantRescore {
				t.Errorf("ride scored after PATCH %s = %v, want %v", tc.body, scored, tc.wantRescore)
			}
		})
	}
}

// seedPowerRideWithoutLoad writes a ten-minute ride at a steady 200 W whose load was never computed.
func seedPowerRideWithoutLoad(t *testing.T, srv *testServer, username string) int64 {
	t.Helper()
	ctx := context.Background()
	var rideID int64
	if err := srv.pool.QueryRow(ctx, `
		INSERT INTO activities (user_id, external_uid, sport, started_at, elapsed_seconds, moving_seconds)
		SELECT id, 'unscored', 'cycling', '2026-07-20T08:00:00Z', 600, 600 FROM users WHERE username = $1
		RETURNING id`, username,
	).Scan(&rideID); err != nil {
		t.Fatalf("seed ride: %v", err)
	}
	srv.execSQL(t, `
		INSERT INTO samples (activity_id, time, power_watts)
		SELECT $1, '2026-07-20T08:00:00Z'::timestamptz + make_interval(secs => i), 200
		FROM generate_series(0, 599) AS i`, rideID)
	return rideID
}

func hasLoad(t *testing.T, srv *testServer, rideID int64) bool {
	t.Helper()
	var scored bool
	if err := srv.pool.QueryRow(context.Background(),
		`SELECT training_stress_score IS NOT NULL FROM activities WHERE id = $1`, rideID,
	).Scan(&scored); err != nil {
		t.Fatalf("query training_stress_score: %v", err)
	}
	return scored
}

func assertSettingsRefused(t *testing.T, client *http.Client, baseURL, body, wantText string) {
	t.Helper()
	resp, err := client.Do(mustPatchRequest(t, baseURL+"/api/me/settings", body))
	if err != nil {
		t.Fatalf("PATCH settings: %v", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusBadRequest || string(respBody) != wantText {
		t.Errorf("PATCH %s = %d %q, want 400 %q", body, resp.StatusCode, respBody, wantText)
	}
}
