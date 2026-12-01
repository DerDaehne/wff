package activities_test

// End-to-end tests against a real Postgres instance, a real HTTP server, a real passkey login and real files
// on disk; they skip when DATABASE_URL is unset (see backend/README.md).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/fitparse/fitfixture"
)

func TestUploadStoresAValidRideAndRejectsTheRest(t *testing.T) {
	srv := startTestServer(t, noWeatherYet)
	client := srv.registerRider(t, fmt.Sprintf("upload-test-%d", time.Now().UnixNano()), "Upload Test")
	created := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	validFIT := fitfixture.ValidActivity(555111, created, 15)

	t.Run("an upload without a session is rejected", func(t *testing.T) {
		uploadMultipart(t, &http.Client{}, srv.url, validFIT, http.StatusUnauthorized)
	})
	rawPath := uploadKeepingRawFile(t, srv, client, validFIT)
	t.Run("a duplicate is rejected without leaving an orphaned raw file", func(t *testing.T) {
		duplicateLeavesNoOrphan(t, srv, client, validFIT, rawPath)
	})
	t.Run("a truncated file is rejected", func(t *testing.T) {
		corrupted := fitfixture.Truncate(fitfixture.ValidActivity(1, created, 5))
		_, corruptStatus := doUploadMultipart(t, client, srv.url, corrupted)
		if corruptStatus != http.StatusBadRequest {
			t.Fatalf("corrupt upload: status = %d, want 400", corruptStatus)
		}
	})
	t.Run("an empty file is rejected", func(t *testing.T) {
		_, emptyStatus := doUploadMultipart(t, client, srv.url, nil)
		if emptyStatus != http.StatusBadRequest {
			t.Fatalf("empty upload: status = %d, want 400", emptyStatus)
		}
	})
}

// uploadKeepingRawFile uploads a valid ride and checks that its raw file landed in the rider's upload directory.
func uploadKeepingRawFile(t *testing.T, srv *testServer, client *http.Client, validFIT []byte) string {
	t.Helper()
	body, status := doUploadMultipart(t, client, srv.url, validFIT)
	if status != http.StatusCreated {
		t.Fatalf("upload valid file: status = %d, body: %s", status, body)
	}
	var created201 struct {
		ActivityID int64 `json:"activity_id"`
	}
	if err := json.Unmarshal(body, &created201); err != nil {
		t.Fatalf("decode response: %v (body: %s)", err, body)
	}
	if created201.ActivityID == 0 {
		t.Fatalf("activity_id = 0, want non-zero")
	}

	rawPath := rawFilePathOf(t, srv, created201.ActivityID)
	if _, err := os.Stat(rawPath); err != nil {
		t.Fatalf("raw file missing on disk at %q: %v", rawPath, err)
	}
	if filepath.Dir(filepath.Dir(rawPath)) != filepath.Clean(srv.uploadDir) {
		t.Fatalf("raw file %q not under upload dir %q", rawPath, srv.uploadDir)
	}
	return rawPath
}

func duplicateLeavesNoOrphan(t *testing.T, srv *testServer, client *http.Client, validFIT []byte, rawPath string) {
	filesBefore, _ := os.ReadDir(filepath.Dir(rawPath))
	_, dupStatus := doUploadMultipart(t, client, srv.url, validFIT)
	if dupStatus != http.StatusConflict {
		t.Fatalf("duplicate upload: status = %d, want 409", dupStatus)
	}
	filesAfter, _ := os.ReadDir(filepath.Dir(rawPath))
	if len(filesAfter) != len(filesBefore) {
		t.Fatalf("duplicate upload left an orphaned file: before=%d after=%d", len(filesBefore), len(filesAfter))
	}
}

// weatherForTheRideHour already holds the uploaded ride's hour, so the enrichment an upload starts completes.
const weatherForTheRideHour = `{"hourly":{"time":["2026-07-20T08:00"],"temperature_2m":[19.5],"wind_speed_10m":[4.0],` +
	`"wind_direction_10m":[90],"precipitation":[0.2]}}`

func TestUploadEnrichesTheRideWithoutWaitingForThePoller(t *testing.T) {
	srv := startTestServer(t, weatherForTheRideHour)
	client := srv.registerRider(t, fmt.Sprintf("enrich-trigger-test-%d", time.Now().UnixNano()), "Enrich Trigger Test")
	created := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)

	body, status := doUploadMultipart(t, client, srv.url, fitfixture.ValidActivity(777222, created, 15))
	if status != http.StatusCreated {
		t.Fatalf("upload: status = %d, body: %s", status, body)
	}
	var created201 struct {
		ActivityID int64 `json:"activity_id"`
	}
	if err := json.Unmarshal(body, &created201); err != nil {
		t.Fatalf("decode response: %v (body: %s)", err, body)
	}

	// Enrichment runs in the background after the response, so the row is awaited, not expected at once.
	if rowCount := awaitEnrichmentRows(t, srv, created201.ActivityID, 2*time.Second); rowCount == 0 {
		t.Fatalf("no enrichment row appeared within 2s of upload — immediate background attempt did not run (or did not complete)")
	}
}

// awaitEnrichmentRows polls until the ride has enrichment rows or the deadline passes, and returns their count.
func awaitEnrichmentRows(t *testing.T, srv *testServer, activityID int64, within time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(within)
	var rowCount int
	for time.Now().Before(deadline) {
		if err := srv.pool.QueryRow(context.Background(),
			`SELECT count(*) FROM enrichment WHERE activity_id = $1`, activityID,
		).Scan(&rowCount); err != nil {
			t.Fatalf("count enrichment rows: %v", err)
		}
		if rowCount > 0 {
			return rowCount
		}
		time.Sleep(20 * time.Millisecond)
	}
	return rowCount
}

// rideOfTwoRiders is one uploaded ride with the clients of its owner and of another rider.
type rideOfTwoRiders struct {
	srv        *testServer
	owner      *http.Client
	other      *http.Client
	activityID int64
	stamp      int64
}

func uploadRideOfTwoRiders(t *testing.T, prefix string, fit []byte) rideOfTwoRiders {
	t.Helper()
	srv := startTestServer(t, noWeatherYet)
	stamp := time.Now().UnixNano()
	ownerName := fmt.Sprintf("%s-rider-%d", prefix, stamp)
	otherName := fmt.Sprintf("%s-other-%d", prefix, stamp)
	ride := rideOfTwoRiders{srv: srv, stamp: stamp}
	ride.owner = srv.registerRider(t, ownerName, ownerName)
	ride.other = srv.registerRider(t, otherName, otherName)
	ride.activityID = srv.uploadRide(t, ride.owner, fit)
	return ride
}

func twentySecondRide() []byte {
	return fitfixture.ValidActivity(999333, time.Date(2026, 7, 21, 8, 0, 0, 0, time.UTC), 20)
}

func (r rideOfTwoRiders) url(suffix string) string {
	return fmt.Sprintf("%s/api/activities/%d%s", r.srv.url, r.activityID, suffix)
}

func TestRideListSamplesAndLapsAreOnlyTheOwners(t *testing.T) {
	runSteps(t, uploadRideOfTwoRiders(t, "list-samples", twentySecondRide()), []step[rideOfTwoRiders]{
		{"the list holds the rider's own ride with its sport, power and pulse", listHoldsTheOwnRide},
		{"the list is empty for a rider with no rides", listIsEmptyForAnotherRider},
		{"samples return the recorded time series to the owner", samplesReturnTheTimeSeries},
		{"samples are not found for another rider", samplesAreNotFoundForAnotherRider},
		{"samples are not found for a nonexistent ride", samplesAreNotFoundForANonexistentRide},
		{"laps return the fixture's two splits to the owner", lapsReturnTheTwoSplits},
		{"laps are not found for another rider", lapsAreNotFoundForAnotherRider},
	})
}

func listHoldsTheOwnRide(t *testing.T, ride rideOfTwoRiders) {
	listBody := getBody(t, ride.owner, ride.srv.url+"/api/activities", http.StatusOK)
	var list []listedRide
	if err := json.Unmarshal([]byte(listBody), &list); err != nil {
		t.Fatalf("decode list response: %v (body: %s)", err, listBody)
	}
	a, found := findListedRide(list, ride.activityID)
	if !found {
		t.Fatalf("uploaded activity %d not present in list: %s", ride.activityID, listBody)
	}
	if a.Sport != "cycling" {
		t.Fatalf("sport = %q, want cycling", a.Sport)
	}
	if a.AvgPowerWatts == nil || *a.AvgPowerWatts != 180 {
		t.Fatalf("avg_power_watts = %v, want 180", a.AvgPowerWatts)
	}
	if a.AvgHeartRate == nil || *a.AvgHeartRate != 140 {
		t.Fatalf("avg_heart_rate = %v, want 140", a.AvgHeartRate)
	}
}

type listedRide struct {
	ID            int64    `json:"id"`
	Sport         string   `json:"sport"`
	AvgPowerWatts *float64 `json:"avg_power_watts"`
	AvgHeartRate  *float64 `json:"avg_heart_rate"`
}

func findListedRide(list []listedRide, id int64) (listedRide, bool) {
	for _, a := range list {
		if a.ID == id {
			return a, true
		}
	}
	return listedRide{}, false
}

func listIsEmptyForAnotherRider(t *testing.T, ride rideOfTwoRiders) {
	listBody := getBody(t, ride.other, ride.srv.url+"/api/activities", http.StatusOK)
	var list []any
	if err := json.Unmarshal([]byte(listBody), &list); err != nil {
		t.Fatalf("decode list response: %v (body: %s)", err, listBody)
	}
	if len(list) != 0 {
		t.Fatalf("other rider's list = %v, want empty", list)
	}
}

func samplesReturnTheTimeSeries(t *testing.T, ride rideOfTwoRiders) {
	samplesBody := getBody(t, ride.owner, ride.url("/samples"), http.StatusOK)
	var samples []struct {
		Time       time.Time `json:"time"`
		Lat        *float64  `json:"lat"`
		PowerWatts *int      `json:"power_watts"`
	}
	if err := json.Unmarshal([]byte(samplesBody), &samples); err != nil {
		t.Fatalf("decode samples response: %v (body: %s)", err, samplesBody)
	}
	if len(samples) != 20 {
		t.Fatalf("len(samples) = %d, want 20", len(samples))
	}
	if samples[0].PowerWatts == nil {
		t.Fatalf("samples[0].PowerWatts is nil, want a value")
	}
}

func samplesAreNotFoundForAnotherRider(t *testing.T, ride rideOfTwoRiders) {
	resp, err := ride.other.Get(ride.url("/samples"))
	if err != nil {
		t.Fatalf("GET samples: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("other rider GET samples: status = %d, want 404", resp.StatusCode)
	}
}

func samplesAreNotFoundForANonexistentRide(t *testing.T, ride rideOfTwoRiders) {
	resp, err := ride.owner.Get(fmt.Sprintf("%s/api/activities/999999999/samples", ride.srv.url))
	if err != nil {
		t.Fatalf("GET samples: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("nonexistent activity: status = %d, want 404", resp.StatusCode)
	}
}

func lapsReturnTheTwoSplits(t *testing.T, ride rideOfTwoRiders) {
	lapsBody := getBody(t, ride.owner, ride.url("/laps"), http.StatusOK)
	var laps []struct {
		LapIndex       int      `json:"lap_index"`
		ElapsedSeconds int      `json:"elapsed_seconds"`
		AvgPowerWatts  *float64 `json:"avg_power_watts"`
	}
	if err := json.Unmarshal([]byte(lapsBody), &laps); err != nil {
		t.Fatalf("decode laps response: %v (body: %s)", err, lapsBody)
	}
	if len(laps) != 2 {
		t.Fatalf("len(laps) = %d, want 2", len(laps))
	}
	if laps[0].ElapsedSeconds != 10 || laps[0].AvgPowerWatts == nil || *laps[0].AvgPowerWatts != 170 {
		t.Fatalf("laps[0] = %+v, want elapsed=10 avg_power=170", laps[0])
	}
	if laps[1].ElapsedSeconds != 20 {
		t.Fatalf("laps[1].ElapsedSeconds = %d, want 20", laps[1].ElapsedSeconds)
	}
}

func lapsAreNotFoundForAnotherRider(t *testing.T, ride rideOfTwoRiders) {
	resp, err := ride.other.Get(ride.url("/laps"))
	if err != nil {
		t.Fatalf("GET laps: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("other rider GET laps: status = %d, want 404", resp.StatusCode)
	}
}

// rideWithBikes adds two bikes of the ride's owner, created after the ride was uploaded.
type rideWithBikes struct {
	rideOfTwoRiders
	gravel, road int64
}

func TestARidesBikeIsAssignedOnlyByItsOwner(t *testing.T) {
	ride := uploadRideOfTwoRiders(t, "ride-bike", twentySecondRide())
	t.Run("a ride uploaded before any bike existed has none", func(t *testing.T) {
		if bikeID := assignedBike(t, ride); bikeID != nil {
			t.Fatalf("bike_id = %v, want nil", *bikeID)
		}
	})
	runSteps(t, rideWithBikes{
		rideOfTwoRiders: ride,
		gravel:          createTestBike(t, ride.owner, ride.srv.url, fmt.Sprintf("Gravelbike-%d", ride.stamp)),
		road:            createTestBike(t, ride.owner, ride.srv.url, fmt.Sprintf("Rennrad-%d", ride.stamp)),
	}, []step[rideWithBikes]{
		{"a single ride can be assigned a bike after the fact", singleRideGetsABike},
		{"a single ride cannot be assigned another rider's bike", singleRideRefusesAnotherRidersBike},
		{"another rider cannot assign a bike to the ride", anotherRiderCannotAssignABike},
		{"a ride's bike can be cleared back to none", rideBikeCanBeCleared},
		{"bulk assignment backfills rides at once", bulkAssignmentBackfillsRides},
		{"bulk assignment refuses another rider's bike", bulkAssignmentRefusesAnotherRidersBike},
		{"bulk assignment refuses an empty ride list", bulkAssignmentRefusesAnEmptyList},
	})
}

func singleRideGetsABike(t *testing.T, ride rideWithBikes) {
	patchJSON(t, ride.owner, ride.url("/bike"), map[string]any{"bike_id": ride.gravel}, http.StatusOK)
	if got := assignedBike(t, ride.rideOfTwoRiders); got == nil || *got != ride.gravel {
		t.Fatalf("bike_id = %v, want %d", got, ride.gravel)
	}
}

func singleRideRefusesAnotherRidersBike(t *testing.T, ride rideWithBikes) {
	otherBike := createTestBike(t, ride.other, ride.srv.url, fmt.Sprintf("Not-Yours-%d", ride.stamp))
	patchJSON(t, ride.owner, ride.url("/bike"), map[string]any{"bike_id": otherBike}, http.StatusNotFound)
}

func anotherRiderCannotAssignABike(t *testing.T, ride rideWithBikes) {
	patchJSON(t, ride.other, ride.url("/bike"), map[string]any{"bike_id": ride.road}, http.StatusNotFound)
}

func rideBikeCanBeCleared(t *testing.T, ride rideWithBikes) {
	patchJSON(t, ride.owner, ride.url("/bike"), map[string]any{"bike_id": nil}, http.StatusOK)
	if bikeID := assignedBike(t, ride.rideOfTwoRiders); bikeID != nil {
		t.Fatalf("bike_id after clearing = %v, want nil", *bikeID)
	}
}

func bulkAssignmentBackfillsRides(t *testing.T, ride rideWithBikes) {
	patchJSON(t, ride.owner, ride.srv.url+"/api/activities/bike-assignment",
		map[string]any{"activity_ids": []int64{ride.activityID}, "bike_id": ride.road}, http.StatusNoContent)
	if got := assignedBike(t, ride.rideOfTwoRiders); got == nil || *got != ride.road {
		t.Fatalf("bike_id after bulk assignment = %v, want %d", got, ride.road)
	}
}

func bulkAssignmentRefusesAnotherRidersBike(t *testing.T, ride rideWithBikes) {
	otherBike := createTestBike(t, ride.other, ride.srv.url, fmt.Sprintf("Still-Not-Yours-%d", ride.stamp))
	patchJSON(t, ride.owner, ride.srv.url+"/api/activities/bike-assignment",
		map[string]any{"activity_ids": []int64{ride.activityID}, "bike_id": otherBike}, http.StatusNotFound)
}

func bulkAssignmentRefusesAnEmptyList(t *testing.T, ride rideWithBikes) {
	patchJSON(t, ride.owner, ride.srv.url+"/api/activities/bike-assignment",
		map[string]any{"activity_ids": []int64{}, "bike_id": ride.road}, http.StatusBadRequest)
}

func assignedBike(t *testing.T, ride rideOfTwoRiders) *int64 {
	t.Helper()
	bikeBody := getBody(t, ride.owner, ride.url("/bike"), http.StatusOK)
	var got struct {
		BikeID *int64 `json:"bike_id"`
	}
	if err := json.Unmarshal([]byte(bikeBody), &got); err != nil {
		t.Fatalf("decode bike response: %v (body: %s)", err, bikeBody)
	}
	return got.BikeID
}

func TestDeletingARideRemovesItWithEverythingDerivedFromIt(t *testing.T) {
	runSteps(t, uploadRideOfTwoRiders(t, "delete", twentySecondRide()), []step[rideOfTwoRiders]{
		{"another rider's delete is not found and leaves the ride intact", deleteByAnotherRiderLeavesTheRide},
		{"the owner's delete removes the ride, its samples, its raw file and its list entry", deleteRemovesEverything},
		{"deleting an already deleted ride is not found", deleteTwiceIsNotFound},
	})
}

func deleteByAnotherRiderLeavesTheRide(t *testing.T, ride rideOfTwoRiders) {
	if status := deleteStatus(t, ride.other, ride.url("")); status != http.StatusNotFound {
		t.Fatalf("other rider DELETE activity: status = %d, want 404", status)
	}
	getBody(t, ride.owner, ride.url("/samples"), http.StatusOK)
}

func deleteRemovesEverything(t *testing.T, ride rideOfTwoRiders) {
	rawPath := rawFilePathOf(t, ride.srv, ride.activityID)
	if _, err := os.Stat(rawPath); err != nil {
		t.Fatalf("raw file %s missing before delete: %v", rawPath, err)
	}
	if status := deleteStatus(t, ride.owner, ride.url("")); status != http.StatusNoContent {
		t.Fatalf("DELETE activity: status = %d, want 204", status)
	}

	if n := countRows(t, ride.srv, `SELECT count(*) FROM activities WHERE id = $1`, ride.activityID); n != 0 {
		t.Fatalf("activities row count after delete = %d, want 0", n)
	}
	if n := countRows(t, ride.srv, `SELECT count(*) FROM samples WHERE activity_id = $1`, ride.activityID); n != 0 {
		t.Fatalf("samples row count after delete = %d, want 0 (cascade)", n)
	}
	if _, err := os.Stat(rawPath); !os.IsNotExist(err) {
		t.Fatalf("raw file %s still present after delete (err = %v)", rawPath, err)
	}
	assertNotListed(t, ride)
}

// assertNotListed checks that a deleted ride is gone from the list, not just from its own endpoints.
func assertNotListed(t *testing.T, ride rideOfTwoRiders) {
	t.Helper()
	listBody := getBody(t, ride.owner, ride.srv.url+"/api/activities", http.StatusOK)
	var list []listedRide
	if err := json.Unmarshal([]byte(listBody), &list); err != nil {
		t.Fatalf("decode list response: %v (body: %s)", err, listBody)
	}
	if _, found := findListedRide(list, ride.activityID); found {
		t.Fatalf("deleted activity %d still present in list", ride.activityID)
	}
}

func deleteTwiceIsNotFound(t *testing.T, ride rideOfTwoRiders) {
	if status := deleteStatus(t, ride.owner, ride.url("")); status != http.StatusNotFound {
		t.Fatalf("second DELETE activity: status = %d, want 404", status)
	}
}

func deleteStatus(t *testing.T, client *http.Client, url string) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodDelete, url, nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("DELETE %s: %v", url, err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func rawFilePathOf(t *testing.T, srv *testServer, activityID int64) string {
	t.Helper()
	var rawPath string
	if err := srv.pool.QueryRow(context.Background(),
		`SELECT raw_file_path FROM activities WHERE id = $1`, activityID,
	).Scan(&rawPath); err != nil {
		t.Fatalf("query raw_file_path: %v", err)
	}
	return rawPath
}

func countRows(t *testing.T, srv *testServer, sql string, activityID int64) int {
	t.Helper()
	var n int
	if err := srv.pool.QueryRow(context.Background(), sql, activityID).Scan(&n); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return n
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

func createTestBike(t *testing.T, client *http.Client, baseURL, name string) int64 {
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
	var list []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(respBody, &list); err != nil {
		t.Fatalf("decode create-bike response: %v (body: %s)", err, respBody)
	}
	for _, b := range list {
		if b.Name == name {
			return b.ID
		}
	}
	t.Fatalf("created bike %q not found in response: %s", name, respBody)
	return 0
}

func patchJSON(t *testing.T, client *http.Client, url string, payload any, wantStatus int) {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal PATCH body: %v", err)
	}
	req, err := http.NewRequest(http.MethodPatch, url, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("build PATCH request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("PATCH %s: %v", url, err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		t.Fatalf("PATCH %s: status = %d, want %d, body: %s", url, resp.StatusCode, wantStatus, respBody)
	}
}

func postMultipart(t *testing.T, client *http.Client, url, contentType string, body []byte, wantStatus int) {
	t.Helper()
	resp, err := client.Post(url, contentType, bytes.NewReader(body))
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

func uploadMultipart(t *testing.T, client *http.Client, baseURL string, fitBytes []byte, wantStatus int) {
	t.Helper()
	_, status := doUploadMultipart(t, client, baseURL, fitBytes)
	if status != wantStatus {
		t.Fatalf("upload: status = %d, want %d", status, wantStatus)
	}
}
