package auth_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/descope/virtualwebauthn"
)

type passkeyJSON struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt *string `json:"last_used_at"`
}

func TestAddPasskeyRequiresSession(t *testing.T) {
	s := startAuthServer(t)
	body := mustPostBody(t, &http.Client{}, s.url+"/api/passkeys/begin", `{"name":"Laptop"}`, http.StatusUnauthorized)
	if body != "unauthorized\n" {
		t.Fatalf("body = %q, want %q", body, "unauthorized\n")
	}
}

func TestAddPasskeyWithMalformedBodyIsRejected(t *testing.T) {
	s := startAuthServer(t)
	rider := s.register(t, uniqueName("rider-a"), "Rider A")
	body := mustPostBody(t, rider.client, s.url+"/api/passkeys/begin", `{"name":`, http.StatusBadRequest)
	if body != "invalid request body\n" {
		t.Fatalf("body = %q, want %q", body, "invalid request body\n")
	}
}

var passkeyNameCases = []struct {
	name       string
	passkey    string
	wantStatus int
}{
	{"blank name is rejected", "   ", http.StatusBadRequest},
	{"61 characters are rejected", strings.Repeat("ö", 61), http.StatusBadRequest},
	{"60 multi-byte characters are accepted", strings.Repeat("ö", 60), http.StatusOK},
}

func TestAddPasskeyNameMustBeOneToSixtyCharacters(t *testing.T) {
	s := startAuthServer(t)
	rider := s.register(t, uniqueName("rider-a"), "Rider A")
	for _, tc := range passkeyNameCases {
		t.Run(tc.name, func(t *testing.T) {
			request := fmt.Sprintf(`{"name":%q}`, tc.passkey)
			body := mustPostBody(t, rider.client, s.url+"/api/passkeys/begin", request, tc.wantStatus)
			if tc.wantStatus == http.StatusBadRequest && body != "name must be 1..60 characters\n" {
				t.Fatalf("body = %q, want %q", body, "name must be 1..60 characters\n")
			}
		})
	}
}

func TestAddedPasskeySignsInToTheSameAccount(t *testing.T) {
	s := startAuthServer(t)
	rider := s.register(t, uniqueName("rider-a"), "Rider A")

	created, laptop, credential := addPasskey(t, s, rider, "  Laptop  ")
	if created.ID == 0 || created.Name != "Laptop" || created.CreatedAt == "" || created.LastUsedAt != nil {
		t.Fatalf("created passkey = %+v, want an id, name Laptop, created_at, no last_used_at", created)
	}

	var listed []passkeyJSON
	if err := json.Unmarshal([]byte(mustGetBody(t, rider.client, s.url+"/api/passkeys", http.StatusOK)), &listed); err != nil {
		t.Fatalf("decode passkey list: %v", err)
	}
	if len(listed) != 2 || listed[0].Name != "Passkey" || listed[1].ID != created.ID || listed[1].Name != "Laptop" {
		t.Fatalf("passkeys = %+v, want the registration's Passkey, then Laptop id %d", listed, created.ID)
	}

	mustPost(t, rider.client, s.url+"/auth/logout", "", http.StatusNoContent)
	signIn(t, s, rider.client, rider.username, laptop, credential)
	me := mustGetJSON(t, rider.client, s.url+"/api/me")
	if me["user_id"] != float64(rider.id) {
		t.Fatalf("after signing in with the added passkey: /api/me = %v, want user_id %d", me, rider.id)
	}
}

// addPasskey runs the add-passkey ceremony on a new authenticator and checks the options it was offered.
func addPasskey(t *testing.T, s *authServer, rider *registeredUser, name string) (passkeyJSON, virtualwebauthn.Authenticator, virtualwebauthn.Credential) {
	t.Helper()
	request := fmt.Sprintf(`{"name":%q}`, name)
	options, err := virtualwebauthn.ParseAttestationOptions(
		mustPostBody(t, rider.client, s.url+"/api/passkeys/begin", request, http.StatusOK))
	if err != nil {
		t.Fatalf("ParseAttestationOptions: %v", err)
	}
	if options.UserID != string(rider.authenticator.Options.UserHandle) {
		t.Fatalf("add-passkey options carry user handle %x, want the account's %x", options.UserID, rider.authenticator.Options.UserHandle)
	}
	if !rider.credential.IsExcludedForAttestation(*options) {
		t.Fatalf("add-passkey options do not exclude the existing passkey: %v", options.ExcludeCredentials)
	}

	authenticator := virtualwebauthn.NewAuthenticatorWithOptions(virtualwebauthn.AuthenticatorOptions{
		UserHandle:     []byte(options.UserID),
		BackupEligible: true,
	})
	credential := virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)
	attestation := virtualwebauthn.CreateAttestationResponse(s.rp, authenticator, credential, *options)
	var created passkeyJSON
	if err := json.Unmarshal([]byte(mustPostBody(t, rider.client, s.url+"/api/passkeys/finish", attestation, http.StatusCreated)), &created); err != nil {
		t.Fatalf("decode created passkey: %v", err)
	}
	authenticator.AddCredential(credential)
	return created, authenticator, credential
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

func TestAddPasskeyFinishWithoutCeremonyIsRejected(t *testing.T) {
	s := startAuthServer(t)
	rider := s.register(t, uniqueName("rider-a"), "Rider A")
	body := mustPostBody(t, rider.client, s.url+"/api/passkeys/finish", `{}`, http.StatusBadRequest)
	if body != "missing or expired ceremony\n" {
		t.Fatalf("body = %q, want %q", body, "missing or expired ceremony\n")
	}
}
