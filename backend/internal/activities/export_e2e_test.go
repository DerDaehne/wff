package activities_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/fitparse/fitfixture"
)

// exportedRide is a ride of two riders together with the exact bytes its owner uploaded.
type exportedRide struct {
	rideOfTwoRiders
	fit []byte
}

func TestExportsHandTheOwnerTheirOriginalFiles(t *testing.T) {
	fit := fitfixture.ValidActivity(444555, time.Date(2026, 7, 22, 8, 0, 0, 0, time.UTC), 10)
	runSteps(t, exportedRide{uploadRideOfTwoRiders(t, "export", fit), fit}, []step[exportedRide]{
		{"a single-ride export returns the original bytes as a download", singleExportReturnsTheOriginal},
		{"a single-ride export is not found for another rider", singleExportIsNotFoundForAnotherRider},
		{"a single-ride export is not found for a nonexistent ride", singleExportIsNotFoundForANonexistentRide},
		{"the account export is a ZIP with profile, rides and the raw file", accountExportHoldsEverything},
	})
}

func singleExportReturnsTheOriginal(t *testing.T, ride exportedRide) {
	resp, err := ride.owner.Get(ride.url("/export"))
	if err != nil {
		t.Fatalf("GET export: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if disp := resp.Header.Get("Content-Disposition"); disp == "" {
		t.Error("no Content-Disposition header — browser would not treat this as a download")
	}
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if !bytes.Equal(got, ride.fit) {
		t.Errorf("exported file (%d bytes) does not match the originally uploaded file (%d bytes)", len(got), len(ride.fit))
	}
}

func singleExportIsNotFoundForAnotherRider(t *testing.T, ride exportedRide) {
	resp, err := ride.other.Get(ride.url("/export"))
	if err != nil {
		t.Fatalf("GET export: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("other rider: status = %d, want 404", resp.StatusCode)
	}
}

func singleExportIsNotFoundForANonexistentRide(t *testing.T, ride exportedRide) {
	resp, err := ride.owner.Get(ride.srv.url + "/api/activities/999999999/export")
	if err != nil {
		t.Fatalf("GET export: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("nonexistent activity: status = %d, want 404", resp.StatusCode)
	}
}

func accountExportHoldsEverything(t *testing.T, ride exportedRide) {
	resp, err := ride.owner.Get(ride.srv.url + "/api/me/export")
	if err != nil {
		t.Fatalf("GET /api/me/export: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/zip" {
		t.Errorf("Content-Type = %q, want application/zip", ct)
	}

	names, files := readZip(t, resp.Body)
	if _, ok := files["profil.json"]; !ok {
		t.Error("ZIP has no profil.json")
	}
	assertRideListed(t, files, ride.activityID)
	rawName := fmt.Sprintf("fahrten/2026-07-22-%d.fit", ride.activityID)
	rawGot, ok := files[rawName]
	if !ok {
		t.Fatalf("ZIP has no %q — entries: %v", rawName, names)
	}
	if !bytes.Equal(rawGot, ride.fit) {
		t.Errorf("%s (%d bytes) does not match the originally uploaded file (%d bytes)", rawName, len(rawGot), len(ride.fit))
	}
}

func assertRideListed(t *testing.T, files map[string][]byte, activityID int64) {
	t.Helper()
	fahrtenJSON, ok := files["fahrten.json"]
	if !ok {
		t.Fatal("ZIP has no fahrten.json")
	}
	var listed []struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(fahrtenJSON, &listed); err != nil {
		t.Fatalf("decode fahrten.json: %v", err)
	}
	for _, a := range listed {
		if a.ID == activityID {
			return
		}
	}
	t.Errorf("uploaded activity %d not present in fahrten.json", activityID)
}

func TestAccountExportBundlesProfileEveryRideAndTheRawFilesStillOnDisk(t *testing.T) {
	pinLocalTimeZone(t, time.UTC)
	srv := startTestServer(t, noWeatherYet)
	username := fmt.Sprintf("export-all-%d", time.Now().UnixNano())
	rider := srv.registerRider(t, username, username)
	execSQL(t, srv, `UPDATE users SET ftp_watts = 250, lthr_bpm = 165, weight_kg = 72, primary_metric = 'speed',
		birth_year = 1985, sex = 'female' WHERE username = $1`, username)
	keptFIT := fitfixture.ValidActivity(818181, time.Date(2026, 7, 25, 8, 0, 0, 0, time.UTC), 10)
	rides := map[string]int64{
		"kept":  srv.uploadRide(t, rider, keptFIT),
		"lost":  srv.uploadRide(t, rider, fitfixture.ValidActivity(828282, time.Date(2026, 7, 26, 8, 0, 0, 0, time.UTC), 10)),
		"never": seedRideWithoutRawFile(t, srv, srv.userID(t, username)),
	}
	removeRawFile(t, srv, rides["lost"])

	resp, err := rider.Get(srv.url + "/api/me/export")
	if err != nil {
		t.Fatalf("GET /api/me/export: %v", err)
	}
	defer resp.Body.Close()
	if got, want := resp.Header.Get("Content-Disposition"), `attachment; filename="wff-export-`+username+`.zip"`; got != want {
		t.Errorf("Content-Disposition = %q, want %q", got, want)
	}
	names, files := readZip(t, resp.Body)
	keptName := fmt.Sprintf("fahrten/2026-07-25-%d.fit", rides["kept"])
	if want := []string{"profil.json", "fahrten.json", keptName}; !slices.Equal(names, want) {
		t.Errorf("ZIP entries = %v, want %v", names, want)
	}
	wantProfile := `{"ftp_watts":250,"lthr_bpm":165,"weight_kg":72,"primary_metric":"speed","birth_year":1985,"sex":"female"}` + "\n"
	if got := string(files["profil.json"]); got != wantProfile {
		t.Errorf("profil.json = %q, want %q", got, wantProfile)
	}
	assertMatchesGolden(t, withNamedIDs(string(files["fahrten.json"]), "id", rides), "testdata/export-rides.json")
	if !bytes.Equal(files[keptName], keptFIT) {
		t.Errorf("%s does not hold the uploaded bytes", keptName)
	}
}

func TestSingleRideExportNamesWhatIsMissing(t *testing.T) {
	srv := startTestServer(t, noWeatherYet)
	username := fmt.Sprintf("export-missing-%d", time.Now().UnixNano())
	rider := srv.registerRider(t, username, username)
	never := seedRideWithoutRawFile(t, srv, srv.userID(t, username))

	t.Run("a ride without a stored file says so", func(t *testing.T) {
		url := fmt.Sprintf("%s/api/activities/%d/export", srv.url, never)
		assertErrorResponse(t, rider, url, http.StatusNotFound, "no raw file stored for this activity\n")
	})
	t.Run("an id that is not a number is a bad request", func(t *testing.T) {
		assertErrorResponse(t, rider, srv.url+"/api/activities/abc/export", http.StatusBadRequest, "invalid activity id\n")
	})
}

func seedRideWithoutRawFile(t *testing.T, srv *testServer, userID int64) int64 {
	t.Helper()
	var id int64
	if err := srv.pool.QueryRow(context.Background(), `
		INSERT INTO activities (user_id, external_uid, sport, started_at, elapsed_seconds, moving_seconds, distance_meters)
		VALUES ($1, 'never-stored', 'cycling', '2026-07-27T08:00:00Z', 600, 590, 4000) RETURNING id`, userID,
	).Scan(&id); err != nil {
		t.Fatalf("seed ride without raw file: %v", err)
	}
	return id
}

func removeRawFile(t *testing.T, srv *testServer, activityID int64) {
	t.Helper()
	if err := os.Remove(rawFilePathOf(t, srv, activityID)); err != nil {
		t.Fatalf("remove raw file: %v", err)
	}
}

// readZip returns the archive's entry names in order and each entry's content.
func readZip(t *testing.T, body io.Reader) ([]string, map[string][]byte) {
	t.Helper()
	zipBytes, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("not a valid ZIP: %v", err)
	}
	var names []string
	files := map[string][]byte{}
	for _, f := range zr.File {
		names = append(names, f.Name)
		files[f.Name] = readZipEntry(t, f)
	}
	return names, files
}

func readZipEntry(t *testing.T, f *zip.File) []byte {
	t.Helper()
	rc, err := f.Open()
	if err != nil {
		t.Fatalf("open %s: %v", f.Name, err)
	}
	defer rc.Close()
	content, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read %s: %v", f.Name, err)
	}
	return content
}
