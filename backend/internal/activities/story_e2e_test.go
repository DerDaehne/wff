package activities_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestRideStoryOfALongRideUsesCourseWeatherPulseAndEarlierRides(t *testing.T) {
	pinLocalTimeZone(t, time.UTC)
	srv := startTestServer(t, noWeatherYet)
	rider := seedRiderWithHistory(t, srv, "story-rider")

	body := getBody(t, rider.client, storyURL(srv, rider.rides["long-ride"]), http.StatusOK)
	assertMatchesGolden(t, body, "testdata/story-long-ride.json")
}

func TestRideStoryWithoutAPowerMeterJudgesEnduranceFromSpeed(t *testing.T) {
	pinLocalTimeZone(t, time.UTC)
	srv := startTestServer(t, noWeatherYet)
	rider := seedRiderWithHistory(t, srv, "story-speed-rider")

	body := getBody(t, rider.client, storyURL(srv, rider.rides["no-power-meter"]), http.StatusOK)
	assertMatchesGolden(t, body, "testdata/story-no-power-meter.json")
}

func TestRideStoryOfARideWithoutSamplesComesFromItsSummary(t *testing.T) {
	pinLocalTimeZone(t, time.UTC)
	srv := startTestServer(t, noWeatherYet)
	rider := seedRiderWithHistory(t, srv, "story-summary-rider")

	body := getBody(t, rider.client, storyURL(srv, rider.rides["summary-only"]), http.StatusOK)
	assertMatchesGolden(t, body, "testdata/story-summary-only.json")
}

func TestRideStoryIsOnlyToldToTheOwner(t *testing.T) {
	srv := startTestServer(t, noWeatherYet)
	rider := seedRiderWithHistory(t, srv, "story-owner")
	other := srv.registerRider(t, fmt.Sprintf("story-other-%d", time.Now().UnixNano()), "Other Rider")

	t.Run("another rider's ride is not found", func(t *testing.T) {
		assertErrorResponse(t, other, storyURL(srv, rider.rides["long-ride"]), http.StatusNotFound, "activity not found\n")
	})
	t.Run("a nonexistent ride is not found", func(t *testing.T) {
		assertErrorResponse(t, rider.client, storyURL(srv, 999999999), http.StatusNotFound, "activity not found\n")
	})
	t.Run("an id that is not a number is a bad request", func(t *testing.T) {
		assertErrorResponse(t, rider.client, srv.url+"/api/activities/abc/story", http.StatusBadRequest, "invalid activity id\n")
	})
}

func storyURL(srv *testServer, activityID int64) string {
	return fmt.Sprintf("%s/api/activities/%d/story", srv.url, activityID)
}

// pinLocalTimeZone fixes the zone the story subtitle renders the start time in, so golden files hold on any host.
func pinLocalTimeZone(t *testing.T, loc *time.Location) {
	previous := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = previous })
}
