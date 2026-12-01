package activities_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/fitparse/fitfixture"
)

// deviceTokenUse is a rider's browser session plus a device token used from a phone without one.
type deviceTokenUse struct {
	srv     *testServer
	browser *http.Client
	phone   *http.Client
	tokenID int64
	token   string
}

// A device token sits in cleartext in an iOS Shortcut on a phone that syncs through iCloud, so the checks
// that matter are the negative ones: everything but an upload is 401, and a revoked token stops at once.
func TestDeviceTokenOnlyUploadsAndStopsWhenRevoked(t *testing.T) {
	srv := startTestServer(t, noWeatherYet)
	username := fmt.Sprintf("device-token-test-%d", time.Now().UnixNano())
	use := deviceTokenUse{srv: srv, browser: srv.registerRider(t, username, "Device Token Test")}
	// The phone has no cookie jar at all, only the Authorization header a Shortcut sends.
	use.phone = &http.Client{}
	use.tokenID, use.token = createDeviceToken(t, use)

	runSteps(t, use, []step[deviceTokenUse]{
		{"the cleartext token is shown only at creation", tokenListingHidesTheCleartext},
		{"a phone with only the token can upload a ride", tokenUploadsARide},
		{"the token cannot read the rides it uploads", tokenCannotReadRides},
		{"the token cannot mint another token", tokenCannotMintTokens},
		{"the token cannot revoke tokens", tokenCannotRevokeTokens},
		{"a made-up token is refused", madeUpTokenIsRefused},
		{"revoking stops the upload immediately", revokingStopsUploads},
	})
}

func createDeviceToken(t *testing.T, use deviceTokenUse) (int64, string) {
	t.Helper()
	var created struct {
		ID    int64  `json:"id"`
		Name  string `json:"name"`
		Token string `json:"token"`
	}
	createResp, err := use.browser.Post(use.srv.url+"/api/device-tokens", "application/json",
		strings.NewReader(`{"name":"iPhone"}`))
	if err != nil {
		t.Fatalf("create device token: %v", err)
	}
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("create device token = %d, want 201", createResp.StatusCode)
	}
	if err := json.NewDecoder(createResp.Body).Decode(&created); err != nil {
		t.Fatalf("decode created token: %v", err)
	}
	createResp.Body.Close()
	if !strings.HasPrefix(created.Token, "wff_") {
		t.Fatalf("token = %q, want a recognisable wff_ prefix", created.Token)
	}
	return created.ID, created.Token
}

func tokenListingHidesTheCleartext(t *testing.T, use deviceTokenUse) {
	listed := getBody(t, use.browser, use.srv.url+"/api/device-tokens", http.StatusOK)
	if strings.Contains(string(listed), use.token) {
		t.Error("listing device tokens returned the cleartext token — it must exist exactly once")
	}
	if !strings.Contains(string(listed), "iPhone") {
		t.Errorf("listing = %s, want the device name so the right one can be revoked", listed)
	}
}

func tokenUploadsARide(t *testing.T, use deviceTokenUse) {
	resp := uploadWithToken(t, use, fitfixture.ValidActivity(515151, time.Date(2026, 7, 22, 9, 0, 0, 0, time.UTC), 15))
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201 — this is the one thing the token is for", resp.StatusCode)
	}
}

func tokenCannotReadRides(t *testing.T, use deviceTokenUse) {
	resp := requestWithToken(t, use.phone, http.MethodGet, use.srv.url+"/api/activities", use.token, "")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 — upload-only means upload-only", resp.StatusCode)
	}
}

func tokenCannotMintTokens(t *testing.T, use deviceTokenUse) {
	resp := requestWithToken(t, use.phone, http.MethodPost, use.srv.url+"/api/device-tokens", use.token, `{"name":"stolen"}`)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 — otherwise a leaked token renews itself forever", resp.StatusCode)
	}
}

func tokenCannotRevokeTokens(t *testing.T, use deviceTokenUse) {
	resp := requestWithToken(t, use.phone, http.MethodDelete,
		use.srv.url+"/api/device-tokens/"+strconv.FormatInt(use.tokenID, 10), use.token, "")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 — a leaked token must not lock the owner out", resp.StatusCode)
	}
}

func madeUpTokenIsRefused(t *testing.T, use deviceTokenUse) {
	resp := requestWithToken(t, use.phone, http.MethodPost, use.srv.url+"/api/activities", "wff_not-a-real-token", "")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", resp.StatusCode)
	}
}

func revokingStopsUploads(t *testing.T, use deviceTokenUse) {
	req, _ := http.NewRequest(http.MethodDelete, use.srv.url+"/api/device-tokens/"+strconv.FormatInt(use.tokenID, 10), nil)
	resp, err := use.browser.Do(req)
	if err != nil {
		t.Fatalf("revoke: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("revoke status = %d, want 204", resp.StatusCode)
	}

	after := uploadWithToken(t, use, fitfixture.ValidActivity(525252, time.Date(2026, 7, 23, 9, 0, 0, 0, time.UTC), 15))
	defer after.Body.Close()
	if after.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 — revocation has to take effect at once", after.StatusCode)
	}
}

func uploadWithToken(t *testing.T, use deviceTokenUse, fitBytes []byte) *http.Response {
	t.Helper()
	contentType, form := buildMultipartUpload(t, fitBytes)
	req, _ := http.NewRequest(http.MethodPost, use.srv.url+"/api/activities", form)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+use.token)
	resp, err := use.phone.Do(req)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	return resp
}

// requestWithToken sends what a Shortcut sends: no cookie, a bearer token, and a JSON body when there is one.
func requestWithToken(t *testing.T, phone *http.Client, method, url, token, jsonBody string) *http.Response {
	t.Helper()
	var req *http.Request
	var err error
	if jsonBody == "" {
		req, err = http.NewRequest(method, url, nil)
	} else {
		req, err = http.NewRequest(method, url, strings.NewReader(jsonBody))
		req.Header.Set("Content-Type", "application/json")
	}
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := phone.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	return resp
}
