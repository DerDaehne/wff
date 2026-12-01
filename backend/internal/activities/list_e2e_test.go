package activities_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/fitparse/fitfixture"
)

func TestRideListShowsZonesSharingAndBikePerRide(t *testing.T) {
	pinLocalTimeZone(t, time.UTC)
	srv := startTestServer(t, noWeatherYet)
	rider := seedRiderWithHistory(t, srv, "list-rider")
	postAndGetBody(t, rider.client, fmt.Sprintf("%s/api/activities/%d/share", srv.url, rider.rides["history-2"]), http.StatusOK)
	bike := createTestBike(t, rider.client, srv.url, "Gravelbike")
	patchJSON(t, rider.client, srv.url+"/api/activities/bike-assignment",
		map[string]any{"activity_ids": []int64{rider.rides["long-ride"]}, "bike_id": bike}, http.StatusNoContent)
	listAsGolden := func(t *testing.T, goldenPath string) {
		body := withNamedIDs(getBody(t, rider.client, srv.url+"/api/activities", http.StatusOK), "id", rider.rides)
		assertMatchesGolden(t, withNamedIDs(body, "bike_id", map[string]int64{"gravelbike": bike}), goldenPath)
	}

	t.Run("zones stand on the observed maximum while no threshold is set", func(t *testing.T) {
		listAsGolden(t, "testdata/list-observed-max.json")
	})
	t.Run("a maximum implausible for the rider's age gives no zones", func(t *testing.T) {
		execSQL(t, srv, `UPDATE activities SET max_heart_rate = 200 WHERE id = $1`, rider.rides["later-ride"])
		listAsGolden(t, "testdata/list-implausible-max.json")
	})
	t.Run("a configured threshold replaces the observed maximum", func(t *testing.T) {
		execSQL(t, srv, `UPDATE users SET lthr_bpm = 150 WHERE username = $1`, rider.username)
		listAsGolden(t, "testdata/list-configured-threshold.json")
	})
}

func TestSamplesCarryEveryRecordedFieldAndAreNeverNull(t *testing.T) {
	pinLocalTimeZone(t, time.UTC)
	srv := startTestServer(t, noWeatherYet)
	rider := seedRiderWithHistory(t, srv, "samples-rider")
	uploaded := srv.uploadRide(t, rider.client, fitfixture.ValidActivity(737373, time.Date(2026, 7, 24, 8, 0, 0, 0, time.UTC), 3))

	t.Run("an uploaded ride's samples carry every field the device recorded", func(t *testing.T) {
		assertMatchesGolden(t, getBody(t, rider.client, samplesURL(srv, uploaded), http.StatusOK), "testdata/samples-three-records.json")
	})
	t.Run("a ride without samples answers an empty list, not null", func(t *testing.T) {
		if body := getBody(t, rider.client, samplesURL(srv, rider.rides["summary-only"]), http.StatusOK); body != "[]\n" {
			t.Errorf("body = %q, want %q", body, "[]\n")
		}
	})
	t.Run("an id that is not a number is a bad request", func(t *testing.T) {
		assertErrorResponse(t, rider.client, srv.url+"/api/activities/abc/samples", http.StatusBadRequest, "invalid activity id\n")
	})
}

func samplesURL(srv *testServer, activityID int64) string {
	return fmt.Sprintf("%s/api/activities/%d/samples", srv.url, activityID)
}

func execSQL(t *testing.T, srv *testServer, sql string, args ...any) {
	t.Helper()
	if _, err := srv.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}
