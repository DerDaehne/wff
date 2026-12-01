package bikes_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/fitparse/fitfixture"
)

type bike struct {
	ID                  int64      `json:"id"`
	Name                string     `json:"name"`
	Active              bool       `json:"active"`
	RetiredAt           *time.Time `json:"retired_at"`
	DistanceKm          float64    `json:"distance_km"`
	ChainIntervalKm     float64    `json:"chain_interval_km"`
	ChainDueKm          float64    `json:"chain_due_km"`
	RideCount           int        `json:"ride_count"`
	MovingSeconds       int64      `json:"moving_seconds"`
	ElevationGainMeters float64    `json:"elevation_gain_meters"`
	AvgSpeedKmh         float64    `json:"avg_speed_kmh"`
}

// garage is one rider's bikes as the lifecycle steps create and change them.
type garage struct {
	srv          *testServer
	client       *http.Client
	stamp        int64
	gravel, road bike
}

// step is one named part of the lifecycle; runSteps stops at the first failure because each builds on the last.
type step struct {
	name string
	run  func(*testing.T, *garage)
}

func runSteps(t *testing.T, g *garage, steps []step) {
	t.Helper()
	for _, s := range steps {
		if !t.Run(s.name, func(t *testing.T) { s.run(t, g) }) {
			return
		}
	}
}

func TestBikesTrackRidesChainWearAndTheActiveBikeUntilRetirement(t *testing.T) {
	srv := startTestServer(t)
	stamp := time.Now().UnixNano()
	g := &garage{srv: srv, stamp: stamp, client: srv.registerRider(t, fmt.Sprintf("bikes-test-%d", stamp), "Bikes Test")}
	runSteps(t, g, []step{
		{"a rider's first bike becomes active", firstBikeBecomesActive},
		{"a second bike leaves the first one active", secondBikeLeavesTheFirstActive},
		{"an uploaded ride counts towards the active bike only, with consistent totals", rideCountsOnTheActiveBike},
		{"the chain falls due below its interval once the bike has distance", chainFallsDueWithDistance},
		{"marking the chain replaced resets it to the full interval", chainReplacedResetsTheInterval},
		{"activating another bike moves the active status to it", activatingMovesTheActiveStatus},
		{"retiring the active bike clears its active status", retiringClearsTheActiveStatus},
		{"a retired bike refuses to be activated", retiredBikeRefusesActivation},
		{"another rider cannot activate this rider's bike", anotherRiderCannotActivate},
	})
}

func firstBikeBecomesActive(t *testing.T, g *garage) {
	g.gravel = createBike(t, g.client, g.srv.url, "Gravelbike")
	if !g.gravel.Active {
		t.Fatal("first bike created was not made active automatically")
	}
}

func secondBikeLeavesTheFirstActive(t *testing.T, g *garage) {
	g.road = createBike(t, g.client, g.srv.url, "Rennrad")
	if g.road.Active {
		t.Fatal("second bike was made active automatically — should have left the first one alone")
	}
}

func rideCountsOnTheActiveBike(t *testing.T, g *garage) {
	created := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	if _, status := doUploadMultipart(t, g.client, g.srv.url, fitfixture.ValidActivity(313131, created, 10)); status != http.StatusCreated {
		t.Fatalf("upload: status = %d", status)
	}

	list := listBikes(t, g.client, g.srv.url)
	gravelAfter := findBike(t, list, g.gravel.ID)
	if gravelAfter.DistanceKm <= 0 {
		t.Errorf("Gravelbike distance_km = %v, want > 0 after a ride was uploaded to it", gravelAfter.DistanceKm)
	}
	roadAfter := findBike(t, list, g.road.ID)
	if roadAfter.DistanceKm != 0 {
		t.Errorf("Rennrad distance_km = %v, want 0 — the ride went to the active bike, not this one", roadAfter.DistanceKm)
	}
	if roadAfter.RideCount != 0 || roadAfter.MovingSeconds != 0 || roadAfter.AvgSpeedKmh != 0 {
		t.Errorf("untouched Rennrad aggregates = %+v, want all zero", roadAfter)
	}
	if gravelAfter.RideCount != 1 {
		t.Errorf("Gravelbike ride_count = %d, want 1", gravelAfter.RideCount)
	}
	if gravelAfter.MovingSeconds <= 0 {
		t.Errorf("Gravelbike moving_seconds = %d, want > 0", gravelAfter.MovingSeconds)
	}
	// Checked against the bike's own figures: what matters is the unit conversion, not the fixture's speed.
	wantAvgSpeed := gravelAfter.DistanceKm / (float64(gravelAfter.MovingSeconds) / 3600.0)
	if got, want := gravelAfter.AvgSpeedKmh, wantAvgSpeed; got < want-0.01 || got > want+0.01 {
		t.Errorf("Gravelbike avg_speed_kmh = %v, want ≈ %v (distance_km/moving_hours)", got, want)
	}
}

func chainFallsDueWithDistance(t *testing.T, g *garage) {
	gravelAfter := findBike(t, listBikes(t, g.client, g.srv.url), g.gravel.ID)
	if gravelAfter.ChainDueKm >= gravelAfter.ChainIntervalKm {
		t.Errorf("ChainDueKm = %v, want less than the interval (%v) once the bike has ridden distance",
			gravelAfter.ChainDueKm, gravelAfter.ChainIntervalKm)
	}
}

func chainReplacedResetsTheInterval(t *testing.T, g *garage) {
	gravelReset := findBike(t, patchAction(t, g.client, g.srv.url, g.gravel.ID, "chain-replaced"), g.gravel.ID)
	if got, want := gravelReset.ChainDueKm, gravelReset.ChainIntervalKm; got < want-0.01 || got > want+0.01 {
		t.Errorf("ChainDueKm after chain-replaced = %v, want ≈ %v (the full interval)", got, want)
	}
}

func activatingMovesTheActiveStatus(t *testing.T, g *garage) {
	afterActivate := patchAction(t, g.client, g.srv.url, g.road.ID, "activate")
	roadNowActive := findBike(t, afterActivate, g.road.ID)
	gravelNowInactive := findBike(t, afterActivate, g.gravel.ID)
	if !roadNowActive.Active || gravelNowInactive.Active {
		t.Fatalf("activate did not switch the active bike: road=%v gravel=%v", roadNowActive.Active, gravelNowInactive.Active)
	}
}

func retiringClearsTheActiveStatus(t *testing.T, g *garage) {
	roadRetired := findBike(t, patchBike(t, g.client, g.srv.url, g.road.ID, map[string]any{"retired": true}), g.road.ID)
	if roadRetired.RetiredAt == nil {
		t.Fatal("retired bike has no retired_at set")
	}
	if roadRetired.Active {
		t.Fatal("a retired bike is still marked active")
	}
}

func retiredBikeRefusesActivation(t *testing.T, g *garage) {
	resp, err := g.client.Post(fmt.Sprintf("%s/api/bikes/%d/activate", g.srv.url, g.road.ID), "application/json", nil)
	if err != nil {
		t.Fatalf("POST activate: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("activating a retired bike: status = %d, want 400", resp.StatusCode)
	}
}

func anotherRiderCannotActivate(t *testing.T, g *garage) {
	otherClient := g.srv.registerRider(t, fmt.Sprintf("bikes-other-%d", g.stamp), "Other Rider")
	otherResp, err := otherClient.Post(fmt.Sprintf("%s/api/bikes/%d/activate", g.srv.url, g.gravel.ID), "application/json", nil)
	if err != nil {
		t.Fatalf("POST activate as other rider: %v", err)
	}
	otherResp.Body.Close()
	if otherResp.StatusCode != http.StatusNotFound {
		t.Fatalf("other rider activating this rider's bike: status = %d, want 404", otherResp.StatusCode)
	}
}

func createBike(t *testing.T, client *http.Client, baseURL, name string) bike {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"name": name})
	resp, err := client.Post(baseURL+"/api/bikes", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST /api/bikes: %v", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create bike: status = %d, body: %s", resp.StatusCode, respBody)
	}
	var list []bike
	if err := json.Unmarshal(respBody, &list); err != nil {
		t.Fatalf("decode create-bike response: %v (body: %s)", err, respBody)
	}
	for _, b := range list {
		if b.Name == name {
			return b
		}
	}
	t.Fatalf("created bike %q not found in response: %s", name, respBody)
	return bike{}
}

func listBikes(t *testing.T, client *http.Client, baseURL string) []bike {
	t.Helper()
	body := getBody(t, client, baseURL+"/api/bikes", http.StatusOK)
	var list []bike
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("decode bikes list: %v (body: %s)", err, body)
	}
	return list
}

func patchAction(t *testing.T, client *http.Client, baseURL string, bikeID int64, action string) []bike {
	t.Helper()
	resp, err := client.Post(fmt.Sprintf("%s/api/bikes/%d/%s", baseURL, bikeID, action), "application/json", nil)
	if err != nil {
		t.Fatalf("POST action %s: %v", action, err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("action %s: status = %d, body: %s", action, resp.StatusCode, respBody)
	}
	var list []bike
	if err := json.Unmarshal(respBody, &list); err != nil {
		t.Fatalf("decode response for action %s: %v (body: %s)", action, err, respBody)
	}
	return list
}

func patchBike(t *testing.T, client *http.Client, baseURL string, bikeID int64, patch map[string]any) []bike {
	t.Helper()
	body, _ := json.Marshal(patch)
	req, err := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/bikes/%d", baseURL, bikeID), bytes.NewReader(body))
	if err != nil {
		t.Fatalf("build PATCH request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("PATCH bike: %v", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH bike: status = %d, body: %s", resp.StatusCode, respBody)
	}
	var list []bike
	if err := json.Unmarshal(respBody, &list); err != nil {
		t.Fatalf("decode PATCH response: %v (body: %s)", err, respBody)
	}
	return list
}

func findBike(t *testing.T, list []bike, id int64) bike {
	t.Helper()
	for _, b := range list {
		if b.ID == id {
			return b
		}
	}
	t.Fatalf("bike %d not found in list", id)
	return bike{}
}

func getBody(t *testing.T, client *http.Client, url string, wantStatus int) string {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		t.Fatalf("GET %s = %d, want %d, body: %s", url, resp.StatusCode, wantStatus, body)
	}
	return string(body)
}

func postJSON(t *testing.T, client *http.Client, url, body string, wantStatus int) {
	t.Helper()
	resp, err := client.Post(url, "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		t.Fatalf("POST %s = %d, want %d, body: %s", url, resp.StatusCode, wantStatus, respBody)
	}
}

func buildMultipartUpload(t *testing.T, fitBytes []byte) (contentType string, body *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", "activity.fit")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := part.Write(fitBytes); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return w.FormDataContentType(), &buf
}

func doUploadMultipart(t *testing.T, client *http.Client, baseURL string, fitBytes []byte) ([]byte, int) {
	t.Helper()
	contentType, body := buildMultipartUpload(t, fitBytes)
	resp, err := client.Post(baseURL+"/api/activities", contentType, body)
	if err != nil {
		t.Fatalf("POST /api/activities: %v", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	return respBody, resp.StatusCode
}
