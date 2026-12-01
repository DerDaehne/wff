package bikes_test

import (
	"context"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/DerDaehne/wff/internal/activities"
	"github.com/DerDaehne/wff/internal/auth"
	"github.com/DerDaehne/wff/internal/bikes"
	"github.com/DerDaehne/wff/internal/db"
	"github.com/DerDaehne/wff/internal/openmeteo"
	"github.com/descope/virtualwebauthn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// noWeatherYet is an Open-Meteo answer without data, so an upload's enrichment never leaves the test.
const noWeatherYet = `{"hourly":{"time":[],"temperature_2m":[],"wind_speed_10m":[],"wind_direction_10m":[],"precipitation":[]}}`

// testServer is a real HTTP server with the auth, activities and bikes routes on the live test database.
type testServer struct {
	pool      *pgxpool.Pool
	url       string
	rp        virtualwebauthn.RelyingParty
	usernames []string
}

// startTestServer skips the test without DATABASE_URL.
func startTestServer(t *testing.T) *testServer {
	t.Helper()
	pool := openTestDB(t)
	listener, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := httptest.NewUnstartedServer(nil)
	server.Listener.Close()
	server.Listener = listener

	// The passkey origin must be the server's own address, which exists only once the listener does.
	t.Setenv("WEBAUTHN_RPID", "localhost")
	t.Setenv("WEBAUTHN_ORIGIN", "http://"+listener.Addr().String())
	t.Setenv("COOKIE_SECURE", "false")
	wa, err := auth.NewWebAuthn()
	if err != nil {
		t.Fatalf("NewWebAuthn: %v", err)
	}

	mux := http.NewServeMux()
	auth.NewHandlers(pool, wa).Register(mux)
	activities.NewHandlers(pool, t.TempDir(), openmeteo.New(fakeWeather(t))).Register(mux)
	bikes.NewHandlers(pool).Register(mux)
	server.Config.Handler = mux
	server.Start()
	t.Cleanup(server.Close)

	rp := virtualwebauthn.RelyingParty{Name: "WFF", ID: "localhost", Origin: server.URL}
	srv := &testServer{pool: pool, url: server.URL, rp: rp}
	// Registered last, so it runs first, while the pool is still open.
	t.Cleanup(func() { srv.deleteRiders(t) })
	return srv
}

func openTestDB(t *testing.T) *pgxpool.Pool {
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
	return pool
}

// fakeWeather stands in for Open-Meteo, so the enrichment an upload starts never reaches the internet.
func fakeWeather(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(noWeatherYet))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// registerRider signs a rider up through the real invite and passkey flow and returns their logged-in client.
func (s *testServer) registerRider(t *testing.T, username, displayName string) *http.Client {
	t.Helper()
	token, err := auth.CreateInvite(context.Background(), s.pool, username, displayName)
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	s.usernames = append(s.usernames, username)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	inviteURL := s.url + "/auth/invite/" + token
	attestationOptions, err := virtualwebauthn.ParseAttestationOptions(getBody(t, client, inviteURL, http.StatusOK))
	if err != nil {
		t.Fatalf("ParseAttestationOptions: %v", err)
	}
	authenticator := virtualwebauthn.NewAuthenticator()
	credential := virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)
	attestationResponse := virtualwebauthn.CreateAttestationResponse(s.rp, authenticator, credential, *attestationOptions)
	postJSON(t, client, inviteURL, attestationResponse, http.StatusCreated)
	return client
}

// deleteRiders removes the riders this server signed up, with all they own, and their invites.
func (s *testServer) deleteRiders(t *testing.T) {
	for _, statement := range []string{
		`DELETE FROM users WHERE username = ANY($1)`,
		`DELETE FROM invites WHERE username = ANY($1)`,
	} {
		if _, err := s.pool.Exec(context.Background(), statement, s.usernames); err != nil {
			t.Logf("cleanup: %s: %v", statement, err)
		}
	}
}
