package auth

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const ceremonyCookieName = "wff_ceremony"

type Handlers struct {
	pool          *pgxpool.Pool
	wa            *webauthn.WebAuthn
	registrations *ceremonyStore[registrationCeremony]
	logins        *ceremonyStore[loginCeremony]
	addPasskeys   *ceremonyStore[addPasskeyCeremony]
}

func NewHandlers(pool *pgxpool.Pool, wa *webauthn.WebAuthn) *Handlers {
	return &Handlers{
		pool:          pool,
		wa:            wa,
		registrations: newCeremonyStore[registrationCeremony](),
		logins:        newCeremonyStore[loginCeremony](),
		addPasskeys:   newCeremonyStore[addPasskeyCeremony](),
	}
}

// Register wires the auth endpoints and a protected /api/me probe onto mux.
func (h *Handlers) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/invite/{token}", h.beginRegistration)
	mux.HandleFunc("POST /auth/invite/{token}", h.finishRegistration)
	mux.HandleFunc("POST /auth/login/begin", h.beginLogin)
	mux.HandleFunc("POST /auth/login/finish", h.finishLogin)
	mux.HandleFunc("POST /auth/logout", h.handleLogout)
	mux.Handle("GET /api/me", RequireAuth(h.pool)(http.HandlerFunc(h.whoAmI)))
	// Session only, on purpose: a device token must not be able to mint or
	// revoke device tokens (#617).
	mux.Handle("GET /api/device-tokens", RequireAuth(h.pool)(http.HandlerFunc(h.listDeviceTokens)))
	mux.Handle("POST /api/device-tokens", RequireAuth(h.pool)(http.HandlerFunc(h.createDeviceToken)))
	mux.Handle("DELETE /api/device-tokens/{id}", RequireAuth(h.pool)(http.HandlerFunc(h.revokeDeviceToken)))
	// Any registered person can invite another — there is no admin role
	// (#702). Session only, same reasoning as device tokens above: a device
	// token is scoped to uploads and must not be able to mint account access.
	mux.Handle("POST /api/invites", RequireAuth(h.pool)(http.HandlerFunc(h.createInvite)))
	// Passkey management (add/list/delete) — session only, same reasoning as
	// device tokens and invites above.
	mux.Handle("GET /api/passkeys", RequireAuth(h.pool)(http.HandlerFunc(h.listPasskeys)))
	mux.Handle("POST /api/passkeys/begin", RequireAuth(h.pool)(http.HandlerFunc(h.beginAddPasskey)))
	mux.Handle("POST /api/passkeys/finish", RequireAuth(h.pool)(http.HandlerFunc(h.finishAddPasskey)))
	mux.Handle("DELETE /api/passkeys/{id}", RequireAuth(h.pool)(http.HandlerFunc(h.deletePasskey)))
}

func (h *Handlers) beginRegistration(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	invite, err := lookupInvite(r.Context(), h.pool, token)
	if err != nil {
		log.Printf("auth: beginRegistration: invite lookup failed: %v", err)
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	webAuthnID := randomBytes(16)
	user := &webauthnUser{id: webAuthnID, username: invite.username, displayName: invite.displayName}

	creation, session, err := h.wa.BeginRegistration(user)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	ceremonyID := h.registrations.put(registrationCeremony{
		session:     *session,
		inviteID:    invite.id,
		webAuthnID:  webAuthnID,
		username:    invite.username,
		displayName: invite.displayName,
	})
	setCeremonyCookie(w, ceremonyID)
	writeJSON(w, creation)
}

func (h *Handlers) finishRegistration(w http.ResponseWriter, r *http.Request) {
	ceremony, ok := takeCeremony(w, r, h.registrations)
	if !ok {
		return
	}

	user := &webauthnUser{id: ceremony.webAuthnID, username: ceremony.username, displayName: ceremony.displayName}
	cred, err := h.wa.FinishRegistration(user, ceremony.session, r)
	if err != nil {
		log.Printf("auth: finishRegistration: user=%s FinishRegistration failed: %v", ceremony.username, err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	userID, err := h.createInvitedUser(r.Context(), ceremony, cred)
	if errors.Is(err, errInviteUsed) {
		http.Error(w, "invite already used", http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if err := createSession(r.Context(), h.pool, w, userID); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	log.Printf("auth: finishRegistration: user=%s user_id=%d registered", ceremony.username, userID)
	w.WriteHeader(http.StatusCreated)
}

var errInviteUsed = errors.New("invite already used")

// createInvitedUser consumes the invite and creates the user with its first credential, all or nothing.
func (h *Handlers) createInvitedUser(ctx context.Context, ceremony registrationCeremony, cred *webauthn.Credential) (int64, error) {
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	// Race guard: two concurrent redemptions of the same invite must not both
	// succeed. The UPDATE only affects a row that is still unused.
	tag, err := tx.Exec(ctx,
		`UPDATE invites SET used_at = now() WHERE id = $1 AND used_at IS NULL`, ceremony.inviteID)
	if err != nil || tag.RowsAffected() != 1 {
		return 0, errInviteUsed
	}

	var userID int64
	if err := tx.QueryRow(ctx,
		`INSERT INTO users (username, display_name, webauthn_user_handle) VALUES ($1, $2, $3) RETURNING id`,
		ceremony.username, ceremony.displayName, ceremony.webAuthnID,
	).Scan(&userID); err != nil {
		return 0, err
	}

	if _, err := tx.Exec(ctx,
		`INSERT INTO webauthn_credentials (user_id, credential_id, public_key, attestation_type, aaguid, sign_count, transports, backup_eligible, backup_state)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		userID, cred.ID, cred.PublicKey, cred.AttestationType, cred.Authenticator.AAGUID, cred.Authenticator.SignCount,
		transportNames(cred.Transport), cred.Flags.BackupEligible, cred.Flags.BackupState,
	); err != nil {
		return 0, err
	}
	return userID, tx.Commit(ctx)
}

type loginBeginRequest struct {
	Username string `json:"username"`
}

func (h *Handlers) beginLogin(w http.ResponseWriter, r *http.Request) {
	var req loginBeginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}

	user, userID, ok := h.loginUser(w, r, req.Username)
	if !ok {
		return
	}

	assertion, session, err := h.wa.BeginLogin(user)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	ceremonyID := h.logins.put(loginCeremony{
		session:     *session,
		userID:      userID,
		webAuthnID:  user.id,
		username:    user.username,
		displayName: user.displayName,
		credentials: user.credentials,
	})
	setCeremonyCookie(w, ceremonyID)
	writeJSON(w, assertion)
}

// loginUser loads username with its credentials; when there is nobody to log in, it has answered the request.
func (h *Handlers) loginUser(w http.ResponseWriter, r *http.Request, username string) (*webauthnUser, int64, bool) {
	user := &webauthnUser{username: username}
	var userID int64
	err := h.pool.QueryRow(r.Context(),
		`SELECT id, display_name, webauthn_user_handle FROM users WHERE username = $1`, username,
	).Scan(&userID, &user.displayName, &user.id)
	if err != nil {
		log.Printf("auth: beginLogin: user=%s not found: %v", username, err)
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
		return nil, 0, false
	}

	user.credentials, err = loadCredentials(r.Context(), h.pool, userID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return nil, 0, false
	}
	if len(user.credentials) == 0 {
		log.Printf("auth: beginLogin: user=%s user_id=%d has no credentials", username, userID)
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
		return nil, 0, false
	}
	return user, userID, true
}

func (h *Handlers) finishLogin(w http.ResponseWriter, r *http.Request) {
	ceremony, ok := takeCeremony(w, r, h.logins)
	if !ok {
		return
	}

	user := &webauthnUser{
		id: ceremony.webAuthnID, username: ceremony.username,
		displayName: ceremony.displayName, credentials: ceremony.credentials,
	}
	cred, err := h.wa.FinishLogin(user, ceremony.session, r)
	if err != nil {
		log.Printf("auth: finishLogin: user=%s user_id=%d FinishLogin failed: %v", ceremony.username, ceremony.userID, err)
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}

	// BackupState (unlike BackupEligible) is allowed to change over a
	// credential's lifetime — e.g. a user enables sync on their password
	// manager after registering — so it's written back on every login,
	// same as sign_count.
	if _, err := h.pool.Exec(r.Context(),
		`UPDATE webauthn_credentials SET sign_count = $2, backup_state = $3, last_used_at = now() WHERE credential_id = $1`,
		cred.ID, cred.Authenticator.SignCount, cred.Flags.BackupState,
	); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if err := createSession(r.Context(), h.pool, w, ceremony.userID); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	log.Printf("auth: finishLogin: user=%s user_id=%d logged in", ceremony.username, ceremony.userID)
	w.WriteHeader(http.StatusOK)
}

func (h *Handlers) handleLogout(w http.ResponseWriter, r *http.Request) {
	Logout(r.Context(), h.pool, r, w)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) whoAmI(w http.ResponseWriter, r *http.Request) {
	userID, _ := UserID(r.Context())
	writeJSON(w, map[string]any{"user_id": userID})
}

// createInvite lets any signed-in person invite another — there is no admin
// role (#702), this used to be CLI-only (`wff invite create`). Checked
// against `users` up front rather than left to fail at redemption time: the
// invitee would otherwise hit a raw SQL error deep in finishRegistration
// with no way to know why.
func (h *Handlers) createInvite(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	username := strings.TrimSpace(body.Username)
	displayName := strings.TrimSpace(body.DisplayName)
	if username == "" || displayName == "" {
		http.Error(w, "username and display name are required", http.StatusBadRequest)
		return
	}

	var taken bool
	if err := h.pool.QueryRow(r.Context(),
		`SELECT EXISTS (SELECT 1 FROM users WHERE username = $1)`, username,
	).Scan(&taken); err != nil {
		http.Error(w, "could not check username", http.StatusInternalServerError)
		return
	}
	if taken {
		http.Error(w, "username already taken", http.StatusConflict)
		return
	}

	token, err := CreateInvite(r.Context(), h.pool, username, displayName)
	if err != nil {
		http.Error(w, "could not create invite", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}{Token: token, ExpiresAt: time.Now().Add(InviteTTL)})
}

func loadCredentials(ctx context.Context, pool *pgxpool.Pool, userID int64) ([]webauthn.Credential, error) {
	rows, err := pool.Query(ctx,
		`SELECT credential_id, public_key, attestation_type, aaguid, sign_count, transports, backup_eligible, backup_state
		 FROM webauthn_credentials WHERE user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var creds []webauthn.Credential
	for rows.Next() {
		var (
			credID, pubKey, aaguid      []byte
			attType                     string
			signCount                   int64
			transportStrs               []string
			backupEligible, backupState bool
		)
		if err := rows.Scan(&credID, &pubKey, &attType, &aaguid, &signCount, &transportStrs, &backupEligible, &backupState); err != nil {
			return nil, err
		}
		creds = append(creds, webauthn.Credential{
			ID:              credID,
			PublicKey:       pubKey,
			AttestationType: attType,
			Transport:       authenticatorTransports(transportStrs),
			Flags: webauthn.CredentialFlags{
				BackupEligible: backupEligible,
				BackupState:    backupState,
			},
			Authenticator: webauthn.Authenticator{
				AAGUID:    aaguid,
				SignCount: uint32(signCount),
			},
		})
	}
	return creds, rows.Err()
}

func transportNames(transports []protocol.AuthenticatorTransport) []string {
	names := make([]string, len(transports))
	for i, t := range transports {
		names[i] = string(t)
	}
	return names
}

func authenticatorTransports(names []string) []protocol.AuthenticatorTransport {
	transports := make([]protocol.AuthenticatorTransport, len(names))
	for i, name := range names {
		transports[i] = protocol.AuthenticatorTransport(name)
	}
	return transports
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func setCeremonyCookie(w http.ResponseWriter, id string) {
	http.SetCookie(w, &http.Cookie{
		Name:  ceremonyCookieName,
		Value: id,
		// Covers /auth (invite/login ceremonies) and /api (an existing user
		// adding a passkey) — a single short-lived (5 min), single-use
		// (ceremonyStore.take()) cookie shared by all three flows.
		Path:     "/",
		HttpOnly: true,
		Secure:   cookieSecure(),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(ceremonyTTL.Seconds()),
	})
}

// takeCeremony consumes the request's ceremony from store; when there is none, it has answered the request.
func takeCeremony[T any](w http.ResponseWriter, r *http.Request, store *ceremonyStore[T]) (T, bool) {
	var ceremony T
	ceremonyID, ok := ceremonyCookie(r)
	if ok {
		ceremony, ok = store.take(ceremonyID)
	}
	if !ok {
		http.Error(w, "missing or expired ceremony", http.StatusBadRequest)
		return ceremony, false
	}
	clearCeremonyCookie(w)
	return ceremony, true
}

func ceremonyCookie(r *http.Request) (string, bool) {
	c, err := r.Cookie(ceremonyCookieName)
	if err != nil || c.Value == "" {
		return "", false
	}
	return c.Value, true
}

func clearCeremonyCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     ceremonyCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   cookieSecure(),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}
