package auth_test

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/DerDaehne/wff/internal/auth"
	"github.com/descope/virtualwebauthn"
)

// pendingRegistration is a started invite ceremony: its client holds the ceremony cookie.
type pendingRegistration struct {
	client  *http.Client
	options *virtualwebauthn.AttestationOptions
}

func beginRegistration(t *testing.T, s *authServer, token string) pendingRegistration {
	t.Helper()
	client := newJarClient(t)
	body := mustGetBody(t, client, s.url+"/auth/invite/"+token, http.StatusOK)
	options, err := virtualwebauthn.ParseAttestationOptions(body)
	if err != nil {
		t.Fatalf("ParseAttestationOptions: %v", err)
	}
	return pendingRegistration{client: client, options: options}
}

// attestation signs the pending ceremony's challenge with a fresh credential.
func (p pendingRegistration) attestation(s *authServer) string {
	authenticator := virtualwebauthn.NewAuthenticatorWithOptions(virtualwebauthn.AuthenticatorOptions{
		UserHandle:     []byte(p.options.UserID),
		BackupEligible: true,
	})
	credential := virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)
	return virtualwebauthn.CreateAttestationResponse(s.rp, authenticator, credential, *p.options)
}

func createInvite(t *testing.T, s *authServer, username string) string {
	t.Helper()
	token, err := auth.CreateInvite(context.Background(), s.pool, username, "Rider A")
	if err != nil {
		t.Fatalf("CreateInvite(%s): %v", username, err)
	}
	return token
}

func TestInviteRedemptionWithoutCeremonyIsRejected(t *testing.T) {
	s := startAuthServer(t)
	token := createInvite(t, s, uniqueName("rider-a"))
	attestation := beginRegistration(t, s, token).attestation(s)

	t.Run("no ceremony cookie", func(t *testing.T) {
		body := mustPostBody(t, &http.Client{}, s.url+"/auth/invite/"+token, attestation, http.StatusBadRequest)
		if body != "missing or expired ceremony\n" {
			t.Fatalf("body = %q, want %q", body, "missing or expired ceremony\n")
		}
	})

	t.Run("unknown ceremony cookie", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, s.url+"/auth/invite/"+token, nil)
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.AddCookie(&http.Cookie{Name: "wff_ceremony", Value: "unknown"})
		status, body := doRequest(t, req)
		if status != http.StatusBadRequest || body != "missing or expired ceremony\n" {
			t.Fatalf("status, body = %d, %q; want 400, %q", status, body, "missing or expired ceremony\n")
		}
	})
}

func TestInviteRedemptionWithInvalidAttestationIsRejectedAndInviteStaysOpen(t *testing.T) {
	s := startAuthServer(t)
	token := createInvite(t, s, uniqueName("rider-a"))
	pending := beginRegistration(t, s, token)

	mustPost(t, pending.client, s.url+"/auth/invite/"+token, `{}`, http.StatusBadRequest)

	beginRegistration(t, s, token)
}

func TestInviteCanBeRedeemedOnlyOnce(t *testing.T) {
	s := startAuthServer(t)
	token := createInvite(t, s, uniqueName("rider-a"))
	first := beginRegistration(t, s, token)
	second := beginRegistration(t, s, token)

	mustPost(t, first.client, s.url+"/auth/invite/"+token, first.attestation(s), http.StatusCreated)
	body := mustPostBody(t, second.client, s.url+"/auth/invite/"+token, second.attestation(s), http.StatusConflict)
	if body != "invite already used\n" {
		t.Fatalf("body = %q, want %q", body, "invite already used\n")
	}
	mustGetStatus(t, second.client, s.url+"/api/me", http.StatusUnauthorized)
}

func TestInviteForTakenUsernameFailsAndStaysOpen(t *testing.T) {
	s := startAuthServer(t)
	username := uniqueName("rider-a")
	s.register(t, username, "Rider A")
	token := createInvite(t, s, username)
	pending := beginRegistration(t, s, token)

	mustPost(t, pending.client, s.url+"/auth/invite/"+token, pending.attestation(s), http.StatusInternalServerError)

	mustGetStatus(t, pending.client, s.url+"/api/me", http.StatusUnauthorized)
	beginRegistration(t, s, token)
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
