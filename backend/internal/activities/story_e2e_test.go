package activities_test

import (
	"encoding/json"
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

// The long ride starts 2026-06-20 08:00 UTC; each viewer reads its start on their own clock.
func TestRideStorySubtitleIsToldInTheViewersTimeZone(t *testing.T) {
	pinLocalTimeZone(t, time.UTC)
	srv := startTestServer(t, noWeatherYet)
	rider := seedRiderWithHistory(t, srv, "story-zone-rider")
	url := storyURL(srv, rider.rides["long-ride"])

	cases := []struct{ query, want string }{
		{"", "Samstag, 20. Juni · 08:00"},
		{"?tz=Europe/Berlin", "Samstag, 20. Juni · 10:00"},
		{"?tz=Asia/Tokyo", "Samstag, 20. Juni · 17:00"},
		{"?tz=Pacific/Honolulu", "Freitag, 19. Juni · 22:00"},
	}
	for _, c := range cases {
		var story struct {
			Subtitle string `json:"subtitle"`
		}
		if err := json.Unmarshal([]byte(getBody(t, rider.client, url+c.query, http.StatusOK)), &story); err != nil {
			t.Fatalf("decode story%s: %v", c.query, err)
		}
		if story.Subtitle != c.want {
			t.Errorf("subtitle with %q = %q, want %q", c.query, story.Subtitle, c.want)
		}
	}
	assertErrorResponse(t, rider.client, url+"?tz=Mars/Olympus", http.StatusBadRequest, "invalid time zone\n")
}

func storyURL(srv *testServer, activityID int64) string {
	return fmt.Sprintf("%s/api/activities/%d/story", srv.url, activityID)
}

// pinLocalTimeZone fixes the zone the subtitle renders the start time in, so golden files hold on any host.
func pinLocalTimeZone(t *testing.T, loc *time.Location) {
	previous := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = previous })
}
