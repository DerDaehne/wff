package analyze_test

// Real HTTP end to end: the load must be computed at upload, not only in unit tests.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/activities"
	"github.com/DerDaehne/wff/internal/analyze"
	"github.com/DerDaehne/wff/internal/auth"
	"github.com/DerDaehne/wff/internal/fitparse/fitfixture"
	"github.com/DerDaehne/wff/internal/openmeteo"
	"github.com/DerDaehne/wff/internal/profile"
	"github.com/descope/virtualwebauthn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestUploadComputesMetricsAndTrainingLoadReflectsThem(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	serverURL := startAnalyzeServer(t, pool)
	client := registerPasskeyRider(t, ctx, pool, serverURL)

	// FTP must be set before the upload, or the power path computes no load at all.
	patchJSON(t, client, serverURL+"/api/me/settings", `{"ftp_watts":250}`)
	activityID := uploadFixtureRide(t, client, serverURL)

	// The upload handler computes the load synchronously, so it is stored before the response: no polling.
	if tss := storedTSS(t, ctx, pool, activityID); tss == nil || *tss <= 0 {
		t.Fatalf("training_stress_score = %v, want a positive value computed automatically at upload", tss)
	}
	checkTrainingLoadShowsTheRide(t, client, serverURL)
}

// startAnalyzeServer serves the app's routes on a localhost origin that the passkey ceremony accepts.
func startAnalyzeServer(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	uploadDir := t.TempDir()
	listener, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := httptest.NewUnstartedServer(nil)
	server.Listener.Close()
	server.Listener = listener

	t.Setenv("WEBAUTHN_RPID", "localhost")
	t.Setenv("WEBAUTHN_ORIGIN", "http://"+listener.Addr().String())
	t.Setenv("COOKIE_SECURE", "false")
	wa, err := auth.NewWebAuthn()
	if err != nil {
		t.Fatalf("NewWebAuthn: %v", err)
	}

	// A weather server without data keeps the enrichment goroutine fast and deterministic.
	weatherServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"hourly":{"time":[],"temperature_2m":[],"wind_speed_10m":[],"wind_direction_10m":[],"precipitation":[]}}`))
	}))
	t.Cleanup(weatherServer.Close)

	mux := http.NewServeMux()
	auth.NewHandlers(pool, wa).Register(mux)
	profile.NewHandlers(pool).Register(mux)
	activities.NewHandlers(pool, uploadDir, openmeteo.New(weatherServer.URL)).Register(mux)
	analyze.NewHandlers(pool).Register(mux)
	server.Config.Handler = mux
	server.Start()
	t.Cleanup(server.Close)
	return server.URL
}

// registerPasskeyRider redeems a fresh invite with a virtual passkey and returns the signed-in client.
func registerPasskeyRider(t *testing.T, ctx context.Context, pool *pgxpool.Pool, serverURL string) *http.Client {
	t.Helper()
	username := fmt.Sprintf("analyze-e2e-%d", time.Now().UnixNano())
	token, err := auth.CreateInvite(ctx, pool, username, "Analyze E2E Test")
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	t.Cleanup(func() {
		for _, statement := range []string{`DELETE FROM users WHERE username = $1`, `DELETE FROM invites WHERE username = $1`} {
			if _, err := pool.Exec(ctx, statement, username); err != nil {
				t.Logf("cleanup: %s: %v", statement, err)
			}
		}
	})
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	attestationBody := getBody(t, client, serverURL+"/auth/invite/"+token, http.StatusOK)
	attestationOptions, err := virtualwebauthn.ParseAttestationOptions(attestationBody)
	if err != nil {
		t.Fatalf("ParseAttestationOptions: %v", err)
	}
	rp := virtualwebauthn.RelyingParty{Name: "WFF", ID: "localhost", Origin: serverURL}
	authenticator := virtualwebauthn.NewAuthenticator()
	credential := virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)
	attestationResponse := virtualwebauthn.CreateAttestationResponse(rp, authenticator, credential, *attestationOptions)
	postRaw(t, client, serverURL+"/auth/invite/"+token, attestationResponse, http.StatusCreated)
	return client
}

// uploadFixtureRide uploads a one-hour fitfixture ride with power and returns its activity id.
func uploadFixtureRide(t *testing.T, client *http.Client, serverURL string) int64 {
	t.Helper()
	created := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	validFIT := fitfixture.ValidActivity(888444, created, 3600)
	uploadBody, status := doUploadMultipart(t, client, serverURL, validFIT)
	if status != http.StatusCreated {
		t.Fatalf("upload: status = %d, body: %s", status, uploadBody)
	}
	var uploaded struct {
		ActivityID int64 `json:"activity_id"`
	}
	if err := json.Unmarshal(uploadBody, &uploaded); err != nil {
		t.Fatalf("decode upload response: %v (body: %s)", err, uploadBody)
	}
	return uploaded.ActivityID
}

// checkTrainingLoadShowsTheRide: /api/training-load starts on the ride's day, with its TSS, and gives a tip.
func checkTrainingLoadShowsTheRide(t *testing.T, client *http.Client, serverURL string) {
	t.Helper()
	loadResp := getJSON(t, client, serverURL+"/api/training-load")
	series, ok := loadResp["series"].([]any)
	if !ok || len(series) == 0 {
		t.Fatalf("training-load series = %v, want at least one day", loadResp["series"])
	}
	// series[0] is the fixture ride's day; the days after it up to today are rest days with tss 0.
	rideDay, ok := series[0].(map[string]any)
	if !ok {
		t.Fatalf("series entries have unexpected shape: %v", series[0])
	}
	rideDayTSS, ok := rideDay["tss"].(float64)
	if !ok || rideDayTSS <= 0 {
		t.Fatalf("ride day tss = %v, want it to reflect the uploaded ride's TSS", rideDay["tss"])
	}

	insights, ok := loadResp["insights"].([]any)
	if !ok || len(insights) == 0 {
		t.Fatalf("training-load insights = %v, want at least one tip", loadResp["insights"])
	}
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

func getJSON(t *testing.T, client *http.Client, url string) map[string]any {
	t.Helper()
	body := getBody(t, client, url, http.StatusOK)
	var v map[string]any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decode JSON from %s: %v (body: %s)", url, err, body)
	}
	return v
}

func postRaw(t *testing.T, client *http.Client, url, body string, wantStatus int) {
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

func patchJSON(t *testing.T, client *http.Client, url, body string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPatch, url, bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("build PATCH request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("PATCH %s: %v", url, err)
	}
	defer resp.Body.Close()
	body2, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH %s = %d, want 200, body: %s", url, resp.StatusCode, body2)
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
