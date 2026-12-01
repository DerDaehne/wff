package activities_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/fitparse/fitfixture"
)

// shareTargetUse is a logged-in browser that does not follow redirects, because the Location header is what
// the share target answers; following it would only fetch the SPA shell.
type shareTargetUse struct {
	srv     *testServer
	browser *http.Client
	created time.Time
}

// Android performs a navigation, so where the share target sends the browser is the result a rider sees,
// failures included.
func TestShareTargetRedirectsEveryOutcomeToAReadablePage(t *testing.T) {
	srv := startTestServer(t, noWeatherYet)
	browser := srv.registerRider(t, fmt.Sprintf("share-test-%d", time.Now().UnixNano()), "Share Test")
	browser.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	runSteps(t, shareTargetUse{srv, browser, time.Date(2026, 7, 21, 9, 0, 0, 0, time.UTC)}, []step[shareTargetUse]{
		{"a shared ride lands on the ride", sharedRideLandsOnTheRide},
		{"sharing the same ride twice is not an error page", sharingTwiceIsNotAnErrorPage},
		{"something that isn't a ride says so", sharingANonRideSaysSo},
		{"a share from a logged-out browser is refused", shareWithoutSessionIsRefused},
	})
}

func sharedRideLandsOnTheRide(t *testing.T, use shareTargetUse) {
	status, location := shareFile(t, use.srv, use.browser, fitfixture.ValidActivity(424242, use.created, 15))
	if status != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303 (so a reload doesn't repost the file)", status)
	}
	if !strings.HasPrefix(location, "/rides/") {
		t.Errorf("Location = %q, want the newly created ride", location)
	}
}

func sharingTwiceIsNotAnErrorPage(t *testing.T, use shareTargetUse) {
	status, location := shareFile(t, use.srv, use.browser, fitfixture.ValidActivity(424242, use.created, 15))
	if status != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", status)
	}
	if location != "/upload?geteilt=schon-vorhanden" {
		t.Errorf("Location = %q, want the upload page saying it's already there", location)
	}
}

func sharingANonRideSaysSo(t *testing.T, use shareTargetUse) {
	status, location := shareFile(t, use.srv, use.browser, fitfixture.Truncate(fitfixture.ValidActivity(1, use.created, 5)))
	if status != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", status)
	}
	if location != "/upload?geteilt=keine-fit-datei" {
		t.Errorf("Location = %q, want the upload page saying it wasn't a .fit", location)
	}
}

func shareWithoutSessionIsRefused(t *testing.T, use shareTargetUse) {
	anon := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	status, _ := shareFile(t, use.srv, anon, fitfixture.ValidActivity(424242, use.created, 15))
	if status != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 — a share must not bypass auth", status)
	}
}

func shareFile(t *testing.T, srv *testServer, client *http.Client, fitBytes []byte) (int, string) {
	t.Helper()
	contentType, body := buildMultipartUpload(t, fitBytes)
	resp, err := client.Post(srv.url+"/share-target", contentType, body)
	if err != nil {
		t.Fatalf("POST /share-target: %v", err)
	}
	defer resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Location")
}
