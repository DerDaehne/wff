package activities_test

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/fitparse/fitfixture"
)

type shareStatusDTO struct {
	Active    bool       `json:"active"`
	Token     *string    `json:"token"`
	CreatedAt *time.Time `json:"created_at"`
}

// sharedRide is a ride of two riders plus the token of its share link once one was created.
type sharedRide struct {
	rideOfTwoRiders
	firstToken string
}

func TestARideShareLinkShowsStatsOnlyUntilRevoked(t *testing.T) {
	fit := fitfixture.ValidActivity(626262, time.Date(2026, 7, 23, 8, 0, 0, 0, time.UTC), 10)
	ride := &sharedRide{rideOfTwoRiders: uploadRideOfTwoRiders(t, "share", fit)}
	runSteps(t, ride, []step[*sharedRide]{
		{"a ride starts unshared", rideStartsUnshared},
		{"creating a share returns an active token", creatingAShareReturnsAToken},
		{"the list marks the ride as shared", listMarksTheRideShared},
		{"creating a share again returns the same token", creatingAShareAgainIsIdempotent},
		{"the public link shows exactly the stats fields and no position", publicLinkShowsStatsOnly},
		{"the public link works without any session", publicLinkWorksWithoutSession},
		{"another rider can neither see nor revoke the share", anotherRiderCannotManageTheShare},
		{"revoking turns the public link into a 404, not stale data", revokingEndsThePublicLink},
		{"a nonexistent token is not found", nonexistentTokenIsNotFound},
	})
}

func rideStartsUnshared(t *testing.T, ride *sharedRide) {
	var s shareStatusDTO
	json.Unmarshal([]byte(getBody(t, ride.owner, ride.url("/share"), http.StatusOK)), &s)
	if s.Active {
		t.Fatal("share reported active before one was ever created")
	}
}

func creatingAShareReturnsAToken(t *testing.T, ride *sharedRide) {
	var s shareStatusDTO
	json.Unmarshal([]byte(postAndGetBody(t, ride.owner, ride.url("/share"), http.StatusOK)), &s)
	if !s.Active || s.Token == nil || *s.Token == "" {
		t.Fatalf("share status after create = %+v, want active with a token", s)
	}
	ride.firstToken = *s.Token
}

func listMarksTheRideShared(t *testing.T, ride *sharedRide) {
	if !isSharedInList(t, ride.owner, ride.srv.url, ride.activityID) {
		t.Fatal("GET /api/activities: is_shared = false, want true after creating a share")
	}
}

func creatingAShareAgainIsIdempotent(t *testing.T, ride *sharedRide) {
	var s shareStatusDTO
	json.Unmarshal([]byte(postAndGetBody(t, ride.owner, ride.url("/share"), http.StatusOK)), &s)
	if s.Token == nil || *s.Token != ride.firstToken {
		t.Fatalf("second create returned a different token: %+v (want %q)", s, ride.firstToken)
	}
}

func publicLinkShowsStatsOnly(t *testing.T, ride *sharedRide) {
	publicBody := getBody(t, &http.Client{}, ride.srv.url+"/api/share/"+ride.firstToken, http.StatusOK)
	var raw map[string]any
	if err := json.Unmarshal([]byte(publicBody), &raw); err != nil {
		t.Fatalf("decode public share: %v (body: %s)", err, publicBody)
	}
	wantKeys := []string{"started_at", "sport", "moving_seconds", "distance_meters", "elevation_gain_meters", "training_stress_score"}
	if len(raw) != len(wantKeys) {
		t.Fatalf("public share has %d fields %v, want exactly %v", len(raw), keysOf(raw), wantKeys)
	}
	for _, k := range wantKeys {
		if _, ok := raw[k]; !ok {
			t.Errorf("public share missing field %q: %s", k, publicBody)
		}
	}
	if _, ok := raw["lat"]; ok {
		t.Error("public share exposes lat — GPS must never appear in the public DTO")
	}
}

func publicLinkWorksWithoutSession(t *testing.T, ride *sharedRide) {
	resp, err := (&http.Client{}).Get(ride.srv.url + "/api/share/" + ride.firstToken)
	if err != nil {
		t.Fatalf("GET public share: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("anonymous GET public share: status = %d, want 200", resp.StatusCode)
	}
}

func anotherRiderCannotManageTheShare(t *testing.T, ride *sharedRide) {
	resp, err := ride.other.Get(ride.url("/share"))
	if err != nil {
		t.Fatalf("GET share as other rider: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("other rider GET share: status = %d, want 404", resp.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodDelete, ride.url("/share"), nil)
	delResp, err := ride.other.Do(req)
	if err != nil {
		t.Fatalf("DELETE share as other rider: %v", err)
	}
	defer delResp.Body.Close()
	if delResp.StatusCode != http.StatusNotFound {
		t.Fatalf("other rider DELETE share: status = %d, want 404", delResp.StatusCode)
	}
}

func revokingEndsThePublicLink(t *testing.T, ride *sharedRide) {
	req, _ := http.NewRequest(http.MethodDelete, ride.url("/share"), nil)
	resp, err := ride.owner.Do(req)
	if err != nil {
		t.Fatalf("DELETE share: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE share: status = %d, want 200", resp.StatusCode)
	}

	var s shareStatusDTO
	json.Unmarshal([]byte(getBody(t, ride.owner, ride.url("/share"), http.StatusOK)), &s)
	if s.Active {
		t.Fatal("share still reports active after revoke")
	}
	if isSharedInList(t, ride.owner, ride.srv.url, ride.activityID) {
		t.Fatal("GET /api/activities: is_shared = true, want false after revoking")
	}

	publicResp, err := (&http.Client{}).Get(ride.srv.url + "/api/share/" + ride.firstToken)
	if err != nil {
		t.Fatalf("GET revoked public share: %v", err)
	}
	defer publicResp.Body.Close()
	if publicResp.StatusCode != http.StatusNotFound {
		t.Fatalf("revoked share: status = %d, want 404", publicResp.StatusCode)
	}
}

func nonexistentTokenIsNotFound(t *testing.T, ride *sharedRide) {
	resp, err := (&http.Client{}).Get(ride.srv.url + "/api/share/this-token-does-not-exist")
	if err != nil {
		t.Fatalf("GET nonexistent share: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("nonexistent token: status = %d, want 404", resp.StatusCode)
	}
}

func postAndGetBody(t *testing.T, client *http.Client, url string, wantStatus int) string {
	t.Helper()
	resp, err := client.Post(url, "application/json", nil)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		t.Fatalf("POST %s = %d, want %d, body: %s", url, resp.StatusCode, wantStatus, body)
	}
	return string(body)
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func isSharedInList(t *testing.T, client *http.Client, serverURL string, activityID int64) bool {
	t.Helper()
	var list []struct {
		ID       int64 `json:"id"`
		IsShared bool  `json:"is_shared"`
	}
	body := getBody(t, client, serverURL+"/api/activities", http.StatusOK)
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("decode list response: %v (body: %s)", err, body)
	}
	for _, a := range list {
		if a.ID == activityID {
			return a.IsShared
		}
	}
	t.Fatalf("activity %d not present in list: %s", activityID, body)
	return false
}
