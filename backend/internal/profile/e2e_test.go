package profile_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"
)

// rider is a logged-in client of the test server.
type rider struct {
	srv    *testServer
	client *http.Client
}

// step is one named part of a test; runSteps stops at the first failure because each builds on the last.
type step struct {
	name string
	run  func(*testing.T, rider)
}

func runSteps(t *testing.T, r rider, steps []step) {
	t.Helper()
	for _, s := range steps {
		if !t.Run(s.name, func(t *testing.T) { s.run(t, r) }) {
			return
		}
	}
}

func TestSettingsStartEmptyAndUpdatePartially(t *testing.T) {
	srv := startTestServer(t)
	username := fmt.Sprintf("settings-test-%d", time.Now().UnixNano())
	runSteps(t, rider{srv, srv.registerRider(t, username, "Settings Test")}, []step{
		{"a new rider's FTP, threshold and observed maximum are null", newRiderSettingsAreNull},
		{"settings are refused without a session", settingsNeedASession},
		{"setting only the FTP leaves the threshold null", settingOnlyFTP},
		{"setting the threshold keeps the FTP", settingThresholdKeepsFTP},
		{"a negative FTP is refused", negativeFTPIsRefused},
	})
}

// newRiderSettingsAreNull: the analyze pipeline relies on null to skip its calculation cleanly.
func newRiderSettingsAreNull(t *testing.T, r rider) {
	initial := getJSON(t, r.client, r.srv.url+"/api/me/settings")
	if initial["ftp_watts"] != nil || initial["lthr_bpm"] != nil {
		t.Fatalf("initial settings = %v, want both fields null", initial)
	}
	if initial["observed_max_hr"] != nil {
		t.Fatalf("observed_max_hr = %v, want null for a rider with no rides yet", initial["observed_max_hr"])
	}
}

func settingsNeedASession(t *testing.T, r rider) {
	resp, err := (&http.Client{}).Get(r.srv.url + "/api/me/settings")
	if err != nil {
		t.Fatalf("GET as anon: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET as anon: status = %d, want 401", resp.StatusCode)
	}
}

func settingOnlyFTP(t *testing.T, r rider) {
	updated := patchJSON(t, r.client, r.srv.url+"/api/me/settings", `{"ftp_watts":250}`)
	if v, ok := updated["ftp_watts"].(float64); !ok || v != 250 {
		t.Fatalf("after setting ftp_watts: got %v, want 250", updated["ftp_watts"])
	}
	if updated["lthr_bpm"] != nil {
		t.Fatalf("after setting only ftp_watts: lthr_bpm = %v, want still null", updated["lthr_bpm"])
	}
}

func settingThresholdKeepsFTP(t *testing.T, r rider) {
	updated := patchJSON(t, r.client, r.srv.url+"/api/me/settings", `{"lthr_bpm":165}`)
	if v, ok := updated["ftp_watts"].(float64); !ok || v != 250 {
		t.Fatalf("ftp_watts not preserved across partial PATCH: got %v, want 250", updated["ftp_watts"])
	}
	if v, ok := updated["lthr_bpm"].(float64); !ok || v != 165 {
		t.Fatalf("lthr_bpm = %v, want 165", updated["lthr_bpm"])
	}
}

func negativeFTPIsRefused(t *testing.T, r rider) {
	resp2, err := r.client.Do(mustPatchRequest(t, r.srv.url+"/api/me/settings", `{"ftp_watts":-5}`))
	if err != nil {
		t.Fatalf("PATCH invalid ftp_watts: %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusBadRequest {
		t.Fatalf("PATCH negative ftp_watts: status = %d, want 400", resp2.StatusCode)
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

func mustPatchRequest(t *testing.T, url, body string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodPatch, url, bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("build PATCH request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	return req
}

func patchJSON(t *testing.T, client *http.Client, url, body string) map[string]any {
	t.Helper()
	resp, err := client.Do(mustPatchRequest(t, url, body))
	if err != nil {
		t.Fatalf("PATCH %s: %v", url, err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH %s = %d, want 200, body: %s", url, resp.StatusCode, respBody)
	}
	var v map[string]any
	if err := json.Unmarshal(respBody, &v); err != nil {
		t.Fatalf("decode JSON from PATCH %s: %v (body: %s)", url, err, respBody)
	}
	return v
}
