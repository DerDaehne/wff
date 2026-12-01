package auth_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestLoginBeginWithMalformedBodyIsRejected(t *testing.T) {
	s := startAuthServer(t)
	body := mustPostBody(t, &http.Client{}, s.url+"/auth/login/begin", `{"username":`, http.StatusBadRequest)
	if body != "invalid request\n" {
		t.Fatalf("body = %q, want %q", body, "invalid request\n")
	}
}

func TestLoginBeginForUnknownUsernameIsRejected(t *testing.T) {
	s := startAuthServer(t)
	request := `{"username":"` + uniqueName("nobody") + `"}`
	body := mustPostBody(t, &http.Client{}, s.url+"/auth/login/begin", request, http.StatusUnauthorized)
	if body != "invalid credentials\n" {
		t.Fatalf("body = %q, want %q", body, "invalid credentials\n")
	}
}

func TestLoginBeginForRiderWithoutPasskeyIsRejected(t *testing.T) {
	s := startAuthServer(t)
	username := uniqueName("rider-b")
	if _, err := s.pool.Exec(context.Background(),
		`INSERT INTO users (username, display_name) VALUES ($1, 'Rider B')`, username); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	s.usernames = append(s.usernames, username)
	request := `{"username":"` + username + `"}`
	body := mustPostBody(t, &http.Client{}, s.url+"/auth/login/begin", request, http.StatusUnauthorized)
	if body != "invalid credentials\n" {
		t.Fatalf("body = %q, want %q", body, "invalid credentials\n")
	}
}

type allowedCredential struct {
	ID         string   `json:"id"`
	Transports []string `json:"transports"`
}

func TestLoginBeginOffersTheRidersPasskeyWithItsTransports(t *testing.T) {
	s := startAuthServer(t)
	rider := s.register(t, uniqueName("rider-a"), "Rider A")
	client := newJarClient(t)

	resp, err := client.Post(s.url+"/auth/login/begin", "application/json",
		strings.NewReader(`{"username":"`+rider.username+`"}`))
	if err != nil {
		t.Fatalf("POST /auth/login/begin: %v", err)
	}
	defer resp.Body.Close()
	var options struct {
		PublicKey struct {
			AllowCredentials []allowedCredential `json:"allowCredentials"`
		} `json:"publicKey"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&options); err != nil {
		t.Fatalf("decode login options: %v", err)
	}

	want := []allowedCredential{{
		ID:         base64.RawURLEncoding.EncodeToString(rider.credential.ID),
		Transports: []string{"internal"},
	}}
	got := options.PublicKey.AllowCredentials
	if resp.StatusCode != http.StatusOK || !slices.EqualFunc(got, want, sameAllowedCredential) {
		t.Fatalf("status, allowCredentials = %d, %+v; want 200, %+v", resp.StatusCode, got, want)
	}
	assertCeremonyCookie(t, resp)
}

func sameAllowedCredential(a, b allowedCredential) bool {
	return a.ID == b.ID && slices.Equal(a.Transports, b.Transports)
}

func assertCeremonyCookie(t *testing.T, resp *http.Response) {
	t.Helper()
	for _, c := range resp.Cookies() {
		if c.Name != "wff_ceremony" {
			continue
		}
		if c.Value == "" || c.Path != "/" || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.MaxAge != 300 {
			t.Fatalf("ceremony cookie = %+v, want non-empty, Path=/, HttpOnly, SameSite=Strict, MaxAge=300", c)
		}
		return
	}
	t.Fatalf("response sets no wff_ceremony cookie: %v", resp.Header.Values("Set-Cookie"))
}

func TestLoginFinishWithoutCeremonyIsRejected(t *testing.T) {
	s := startAuthServer(t)
	body := mustPostBody(t, &http.Client{}, s.url+"/auth/login/finish", `{}`, http.StatusBadRequest)
	if body != "missing or expired ceremony\n" {
		t.Fatalf("body = %q, want %q", body, "missing or expired ceremony\n")
	}
}
