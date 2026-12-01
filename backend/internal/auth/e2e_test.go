package auth_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestRiderLogsBackInWithPasskeyAndSessionsStayIsolated(t *testing.T) {
	s := startAuthServer(t)
	riderA := s.register(t, uniqueName("rider-a"), "Rider A")
	riderB := s.register(t, uniqueName("rider-b"), "Rider B")
	if riderA.id == riderB.id {
		t.Fatalf("two distinct registrations produced the same user_id %d", riderA.id)
	}

	mustPost(t, riderA.client, s.url+"/auth/logout", "", http.StatusNoContent)
	mustGetStatus(t, riderA.client, s.url+"/api/me", http.StatusUnauthorized)
	signIn(t, s, riderA.client, riderA.username, riderA.authenticator, riderA.credential)
	assertSignedInAs(t, s, riderA)
	assertSignedInAs(t, s, riderB)
}

func TestSignedInRidersInviteNewUsernames(t *testing.T) {
	s := startAuthServer(t)
	inviter := s.register(t, uniqueName("inviter"), "Inviter")
	newUsername := uniqueName("invitee")
	var inviteToken string

	t.Run("unauthenticated request is rejected", func(t *testing.T) {
		anon := &http.Client{}
		mustGetStatus(t, anon, s.url+"/api/me", http.StatusUnauthorized) // sanity: anon really isn't logged in
		request := fmt.Sprintf(`{"username":%q,"display_name":"Anon"}`, uniqueName("anon"))
		mustPost(t, anon, s.url+"/api/invites", request, http.StatusUnauthorized)
	})

	t.Run("a signed-in rider can invite someone new", func(t *testing.T) {
		inviteToken = inviteThroughAPI(t, s, inviter, newUsername)
	})

	t.Run("the minted token actually redeems into a working account", func(t *testing.T) {
		invitee := s.redeem(t, inviteToken, newUsername)
		if invitee.id == inviter.id {
			t.Fatalf("invitee got the inviter's own user_id")
		}
	})

	t.Run("a second invite for the now-taken username is rejected up front", func(t *testing.T) {
		request := fmt.Sprintf(`{"username":%q,"display_name":"Invitee Two"}`, newUsername)
		mustPost(t, inviter.client, s.url+"/api/invites", request, http.StatusConflict)
	})

	t.Run("missing fields are rejected", func(t *testing.T) {
		mustPost(t, inviter.client, s.url+"/api/invites", `{"username":"","display_name":""}`, http.StatusBadRequest)
	})
}

func inviteThroughAPI(t *testing.T, s *authServer, inviter *registeredUser, username string) string {
	t.Helper()
	request := fmt.Sprintf(`{"username":%q,"display_name":"Invitee"}`, username)
	body := mustPostBody(t, inviter.client, s.url+"/api/invites", request, http.StatusCreated)
	s.usernames = append(s.usernames, username)
	var decoded struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("decode invite response: %v (body: %s)", err, body)
	}
	if decoded.Token == "" {
		t.Fatalf("invite response has no token: %s", body)
	}
	if decoded.ExpiresAt == "" {
		t.Fatalf("invite response has no expires_at: %s", body)
	}
	return decoded.Token
}
