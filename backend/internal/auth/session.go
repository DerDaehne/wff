package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	sessionCookieName = "wff_session"
	sessionTTL        = 30 * 24 * time.Hour
)

type contextKey int

const userIDContextKey contextKey = 0

// cookieSecure is true unless COOKIE_SECURE=false, which only plain-HTTP local development may set.
func cookieSecure() bool {
	return os.Getenv("COOKIE_SECURE") != "false"
}

func createSession(ctx context.Context, pool *pgxpool.Pool, w http.ResponseWriter, userID int64) error {
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		return err
	}
	hash := sha256.Sum256(token)
	expiresAt := time.Now().Add(sessionTTL)
	if _, err := pool.Exec(ctx,
		`INSERT INTO sessions (id, user_id, expires_at) VALUES ($1, $2, $3)`,
		hash[:], userID, expiresAt,
	); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    base64.RawURLEncoding.EncodeToString(token),
		Path:     "/",
		HttpOnly: true,
		Secure:   cookieSecure(),
		SameSite: http.SameSiteLaxMode,
		Expires:  expiresAt,
	})
	return nil
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   cookieSecure(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func Logout(ctx context.Context, pool *pgxpool.Pool, r *http.Request, w http.ResponseWriter) {
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		if token, err := base64.RawURLEncoding.DecodeString(cookie.Value); err == nil {
			hash := sha256.Sum256(token)
			pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, hash[:])
		}
	}
	clearSessionCookie(w)
}

// sessionUserID slides the session's expiry forward; it leaves answering to the caller, which may fall back.
func sessionUserID(r *http.Request, pool *pgxpool.Pool) (int64, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return 0, false
	}
	token, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil {
		return 0, false
	}
	hash := sha256.Sum256(token)

	var userID int64
	var expiresAt time.Time
	err = pool.QueryRow(r.Context(),
		`SELECT user_id, expires_at FROM sessions WHERE id = $1`, hash[:],
	).Scan(&userID, &expiresAt)
	if err != nil || time.Now().After(expiresAt) {
		return 0, false
	}

	newExpiry := time.Now().Add(sessionTTL)
	pool.Exec(r.Context(),
		`UPDATE sessions SET last_seen_at = now(), expires_at = $2 WHERE id = $1`,
		hash[:], newExpiry,
	)
	return userID, true
}

// RequireAuth accepts sessions only; with no row-level security, every query behind it must filter by UserID.
func RequireAuth(pool *pgxpool.Pool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			userID, ok := sessionUserID(r, pool)
			if !ok {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			ctx := context.WithValue(r.Context(), userIDContextKey, userID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func UserID(ctx context.Context) (int64, bool) {
	id, ok := ctx.Value(userIDContextKey).(int64)
	return id, ok
}
