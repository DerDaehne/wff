package activities_test

// End-to-end test against a real Postgres instance and a real HTTP server:
// real upload, real files on disk, real ZIP decoding. Skipped if
// DATABASE_URL is unset — see backend/README.md for the scratch-cluster
// invocation.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/activities"
	"github.com/DerDaehne/wff/internal/auth"
	"github.com/DerDaehne/wff/internal/db"
	"github.com/DerDaehne/wff/internal/fitparse/fitfixture"
	"github.com/DerDaehne/wff/internal/openmeteo"
	"github.com/descope/virtualwebauthn"
)

func TestExportEndpoints(t *testing.T) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set — skipping live-Postgres integration test")
	}

	ctx := context.Background()
	pool, err := db.Open(ctx, dbURL)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer pool.Close()

	listener, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := httptest.NewUnstartedServer(nil)
	server.Listener.Close()
	server.Listener = listener

	os.Setenv("WEBAUTHN_RPID", "localhost")
	os.Setenv("WEBAUTHN_ORIGIN", "http://"+listener.Addr().String())
	os.Setenv("COOKIE_SECURE", "false")

	wa, err := auth.NewWebAuthn()
	if err != nil {
		t.Fatalf("NewWebAuthn: %v", err)
	}

	weatherServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"hourly":{"time":[],"temperature_2m":[],"wind_speed_10m":[],"wind_direction_10m":[],"precipitation":[]}}`))
	}))
	defer weatherServer.Close()

	mux := http.NewServeMux()
	auth.NewHandlers(pool, wa).Register(mux)
	activities.NewHandlers(pool, t.TempDir(), openmeteo.New(weatherServer.URL)).Register(mux)
	server.Config.Handler = mux
	server.Start()
	defer server.Close()

	rp := virtualwebauthn.RelyingParty{Name: "WFF", ID: "localhost", Origin: server.URL}
	stamp := time.Now().UnixNano()

	register := func(username string) *http.Client {
		token, err := auth.CreateInvite(ctx, pool, username, username)
		if err != nil {
			t.Fatalf("CreateInvite: %v", err)
		}
		jar, _ := cookiejar.New(nil)
		client := &http.Client{Jar: jar}
		attestationBody := getBody(t, client, server.URL+"/auth/invite/"+token, http.StatusOK)
		attestationOptions, err := virtualwebauthn.ParseAttestationOptions(attestationBody)
		if err != nil {
			t.Fatalf("ParseAttestationOptions: %v", err)
		}
		authenticator := virtualwebauthn.NewAuthenticator()
		credential := virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)
		attestationResponse := virtualwebauthn.CreateAttestationResponse(rp, authenticator, credential, *attestationOptions)
		postMultipart(t, client, server.URL+"/auth/invite/"+token, "application/json", []byte(attestationResponse), http.StatusCreated)
		return client
	}

	rider := register(fmt.Sprintf("export-rider-%d", stamp))
	otherRider := register(fmt.Sprintf("export-other-%d", stamp))

	created := time.Date(2026, 7, 22, 8, 0, 0, 0, time.UTC)
	validFIT := fitfixture.ValidActivity(444555, created, 10)

	body, status := doUploadMultipart(t, rider, server.URL, validFIT)
	if status != http.StatusCreated {
		t.Fatalf("upload: status = %d, body: %s", status, body)
	}
	var uploaded struct {
		ActivityID int64 `json:"activity_id"`
	}
	if err := json.Unmarshal(body, &uploaded); err != nil {
		t.Fatalf("decode upload response: %v", err)
	}

	t.Run("single-ride export returns the original bytes", func(t *testing.T) {
		exportURL := fmt.Sprintf("%s/api/activities/%d/export", server.URL, uploaded.ActivityID)
		resp, err := rider.Get(exportURL)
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
		if !bytes.Equal(got, validFIT) {
			t.Errorf("exported file (%d bytes) does not match the originally uploaded file (%d bytes)", len(got), len(validFIT))
		}
	})

	t.Run("single-ride export 404s for another rider's activity", func(t *testing.T) {
		exportURL := fmt.Sprintf("%s/api/activities/%d/export", server.URL, uploaded.ActivityID)
		resp, err := otherRider.Get(exportURL)
		if err != nil {
			t.Fatalf("GET export: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("other rider: status = %d, want 404", resp.StatusCode)
		}
	})

	t.Run("single-ride export 404s for a nonexistent activity", func(t *testing.T) {
		resp, err := rider.Get(server.URL + "/api/activities/999999999/export")
		if err != nil {
			t.Fatalf("GET export: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("nonexistent activity: status = %d, want 404", resp.StatusCode)
		}
	})

	t.Run("full account export is a ZIP with profile, activities and the raw file", func(t *testing.T) {
		resp, err := rider.Get(server.URL + "/api/me/export")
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

		zipBytes, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
		if err != nil {
			t.Fatalf("not a valid ZIP: %v", err)
		}

		files := map[string]*zip.File{}
		for _, f := range zr.File {
			files[f.Name] = f
		}
		if _, ok := files["profil.json"]; !ok {
			t.Error("ZIP has no profil.json")
		}
		fahrtenJSON, ok := files["fahrten.json"]
		if !ok {
			t.Fatal("ZIP has no fahrten.json")
		}
		rc, err := fahrtenJSON.Open()
		if err != nil {
			t.Fatalf("open fahrten.json: %v", err)
		}
		var listed []struct {
			ID int64 `json:"id"`
		}
		if err := json.NewDecoder(rc).Decode(&listed); err != nil {
			t.Fatalf("decode fahrten.json: %v", err)
		}
		rc.Close()
		found := false
		for _, a := range listed {
			if a.ID == uploaded.ActivityID {
				found = true
			}
		}
		if !found {
			t.Errorf("uploaded activity %d not present in fahrten.json", uploaded.ActivityID)
		}

		rawName := fmt.Sprintf("fahrten/2026-07-22-%d.fit", uploaded.ActivityID)
		rawFile, ok := files[rawName]
		if !ok {
			var names []string
			for name := range files {
				names = append(names, name)
			}
			t.Fatalf("ZIP has no %q — entries: %v", rawName, names)
		}
		rrc, err := rawFile.Open()
		if err != nil {
			t.Fatalf("open %s: %v", rawName, err)
		}
		rawGot, err := io.ReadAll(rrc)
		rrc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", rawName, err)
		}
		if !bytes.Equal(rawGot, validFIT) {
			t.Errorf("%s (%d bytes) does not match the originally uploaded file (%d bytes)", rawName, len(rawGot), len(validFIT))
		}
	})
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
	var rawPath string
	if err := srv.pool.QueryRow(context.Background(),
		`SELECT raw_file_path FROM activities WHERE id = $1`, activityID,
	).Scan(&rawPath); err != nil {
		t.Fatalf("query raw_file_path: %v", err)
	}
	if err := os.Remove(rawPath); err != nil {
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
