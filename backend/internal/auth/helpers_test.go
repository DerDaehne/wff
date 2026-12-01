package auth_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/auth"
	"github.com/DerDaehne/wff/internal/db"
	"github.com/descope/virtualwebauthn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The RP ID and origin only have to agree between server config and virtual authenticator.
const (
	testRPID   = "example.com"
	testOrigin = "https://wff.example.com"
)

type authServer struct {
	url       string
	pool      *pgxpool.Pool
	rp        virtualwebauthn.RelyingParty
	usernames []string
}

// startAuthServer serves the auth handlers over plain HTTP against DATABASE_URL, or skips the test.
func startAuthServer(t *testing.T) *authServer {
	t.Helper()
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set — skipping live-Postgres integration test")
	}
	pool, err := db.Open(context.Background(), dbURL)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(pool.Close)

	t.Setenv("WEBAUTHN_RPID", testRPID)
	t.Setenv("WEBAUTHN_ORIGIN", testOrigin)
	t.Setenv("COOKIE_SECURE", "false") // the test server speaks plain HTTP
	wa, err := auth.NewWebAuthn()
	if err != nil {
		t.Fatalf("NewWebAuthn: %v", err)
	}
	mux := http.NewServeMux()
	auth.NewHandlers(pool, wa).Register(mux)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	rp := virtualwebauthn.RelyingParty{Name: "WFF", ID: testRPID, Origin: testOrigin}
	srv := &authServer{url: server.URL, pool: pool, rp: rp}
	// Registered last, so it runs first, while the pool is still open.
	t.Cleanup(func() { srv.deleteRiders(t) })
	return srv
}

func uniqueName(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
}

func newJarClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar.New: %v", err)
	}
	return &http.Client{Jar: jar}
}

type registeredUser struct {
	id            int64
	username      string
	client        *http.Client
	authenticator virtualwebauthn.Authenticator
	credential    virtualwebauthn.Credential
}

func (s *authServer) invite(t *testing.T, username, displayName string) string {
	t.Helper()
	token, err := auth.CreateInvite(context.Background(), s.pool, username, displayName)
	if err != nil {
		t.Fatalf("CreateInvite(%s): %v", username, err)
	}
	s.usernames = append(s.usernames, username)
	return token
}

func (s *authServer) register(t *testing.T, username, displayName string) *registeredUser {
	t.Helper()
	return s.redeem(t, s.invite(t, username, displayName), username)
}

// redeem runs the registration ceremony for an invite token, wherever the token came from.
func (s *authServer) redeem(t *testing.T, token, username string) *registeredUser {
	t.Helper()
	pending := beginRegistration(t, s, token)
	authenticator, credential := newPasskey(pending.options)
	attestation := virtualwebauthn.CreateAttestationResponse(s.rp, authenticator, credential, *pending.options)
	mustPost(t, pending.client, s.url+"/auth/invite/"+token, attestation, http.StatusCreated)
	authenticator.AddCredential(credential)

	me := mustGetJSON(t, pending.client, s.url+"/api/me")
	id, ok := me["user_id"].(float64)
	if !ok {
		t.Fatalf("/api/me returned unexpected body: %v", me)
	}
	return &registeredUser{
		id: int64(id), username: username, client: pending.client,
		authenticator: authenticator, credential: credential,
	}
}

// newPasskey is discoverable and backup-eligible like real passkeys, so storing either wrongly fails login.
func newPasskey(options *virtualwebauthn.AttestationOptions) (virtualwebauthn.Authenticator, virtualwebauthn.Credential) {
	authenticator := virtualwebauthn.NewAuthenticatorWithOptions(virtualwebauthn.AuthenticatorOptions{
		UserHandle:     []byte(options.UserID),
		BackupEligible: true,
	})
	return authenticator, virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)
}

// signIn runs the passkey login ceremony for username with the given credential.
func signIn(t *testing.T, s *authServer, client *http.Client, username string, authenticator virtualwebauthn.Authenticator, credential virtualwebauthn.Credential) {
	t.Helper()
	request := fmt.Sprintf(`{"username":%q}`, username)
	options, err := virtualwebauthn.ParseAssertionOptions(mustPostBody(t, client, s.url+"/auth/login/begin", request, http.StatusOK))
	if err != nil {
		t.Fatalf("ParseAssertionOptions: %v", err)
	}
	assertion := virtualwebauthn.CreateAssertionResponse(s.rp, authenticator, credential, *options)
	mustPost(t, client, s.url+"/auth/login/finish", assertion, http.StatusOK)
}

func assertSignedInAs(t *testing.T, s *authServer, rider *registeredUser) {
	t.Helper()
	me := mustGetJSON(t, rider.client, s.url+"/api/me")
	if me["user_id"] != float64(rider.id) {
		t.Fatalf("/api/me for %s = %v, want user_id %d", rider.username, me, rider.id)
	}
}

func mustGetBody(t *testing.T, client *http.Client, url string, wantStatus int) string {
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

func mustGetStatus(t *testing.T, client *http.Client, url string, wantStatus int) {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET %s = %d, want %d, body: %s", url, resp.StatusCode, wantStatus, body)
	}
}

func mustGetJSON(t *testing.T, client *http.Client, url string) map[string]any {
	t.Helper()
	body := mustGetBody(t, client, url, http.StatusOK)
	var v map[string]any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decode JSON from %s: %v (body: %s)", url, err, body)
	}
	return v
}

func mustPost(t *testing.T, client *http.Client, url, body string, wantStatus int) {
	t.Helper()
	mustPostBody(t, client, url, body, wantStatus)
}

func mustPostBody(t *testing.T, client *http.Client, url, body string, wantStatus int) string {
	t.Helper()
	resp, err := client.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		t.Fatalf("POST %s = %d, want %d, body: %s", url, resp.StatusCode, wantStatus, respBody)
	}
	return string(respBody)
}

func doRequest(t *testing.T, req *http.Request) (int, string) {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, string(body)
}

// deleteRiders removes the riders this server signed up, with all they own, and their invites.
func (s *authServer) deleteRiders(t *testing.T) {
	for _, statement := range []string{
		`DELETE FROM users WHERE username = ANY($1)`,
		`DELETE FROM invites WHERE username = ANY($1)`,
	} {
		if _, err := s.pool.Exec(context.Background(), statement, s.usernames); err != nil {
			t.Logf("cleanup: %s: %v", statement, err)
		}
	}
}
