// Package profile serves a rider's training settings, which are not versioned.
package profile

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/DerDaehne/wff/internal/analyze"
	"github.com/DerDaehne/wff/internal/auth"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Handlers struct {
	pool *pgxpool.Pool
}

func NewHandlers(pool *pgxpool.Pool) *Handlers {
	return &Handlers{pool: pool}
}

func (h *Handlers) Register(mux *http.ServeMux) {
	mux.Handle("GET /api/me/settings", auth.RequireAuth(h.pool)(http.HandlerFunc(h.get)))
	mux.Handle("PATCH /api/me/settings", auth.RequireAuth(h.pool)(http.HandlerFunc(h.update)))
}

type settings struct {
	FTPWatts      *int     `json:"ftp_watts"`
	LTHRBpm       *int     `json:"lthr_bpm"`
	WeightKg      *float64 `json:"weight_kg"`      // optional: only the climbing power and calorie estimates need it
	PrimaryMetric *string  `json:"primary_metric"` // the figure the rider wants to see first
	BirthYear     *int     `json:"birth_year"`     // a year, not an age, so it never goes stale
	Sex           *string  `json:"sex"`
	// CompareOptIn is symmetric: seeing other riders' trends requires sharing one's own.
	CompareOptIn *bool `json:"compare_opt_in"`
}

// allowedSexes are the Keytel formula's two coefficient sets; anything else would be silently ignored.
var allowedSexes = map[string]bool{
	analyze.SexMale:   true,
	analyze.SexFemale: true,
}

// allowedMetrics refuses what would silently fall back to the default order and look like an ignored setting.
var allowedMetrics = map[string]bool{
	analyze.MetricDistance:  true,
	analyze.MetricSpeed:     true,
	analyze.MetricDuration:  true,
	analyze.MetricElevation: true,
	analyze.MetricLoad:      true,
}

// settingsResponse's estimates are never applied: a value the rider entered is theirs.
type settingsResponse struct {
	settings
	// Read-only: there is no rename, but the profile page's header needs both.
	Username      string                 `json:"username"`
	DisplayName   string                 `json:"display_name"`
	Estimates     analyze.Estimates      `json:"estimates"`
	Gaps          []analyze.Gap          `json:"gaps"`
	ObservedMaxHR *analyze.ObservedMaxHR `json:"observed_max_hr"` // an observation, not a measured maximum
}

func (h *Handlers) get(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())

	var s settings
	var username, displayName string
	if err := h.pool.QueryRow(r.Context(),
		`SELECT username, display_name, ftp_watts, lthr_bpm, weight_kg, primary_metric, birth_year, sex, compare_opt_in
		 FROM users WHERE id = $1`, userID,
	).Scan(&username, &displayName, &s.FTPWatts, &s.LTHRBpm, &s.WeightKg, &s.PrimaryMetric, &s.BirthYear, &s.Sex, &s.CompareOptIn); err != nil {
		http.Error(w, "could not load settings", http.StatusInternalServerError)
		return
	}

	// Best effort: a rider with no rides yet still gets their settings page.
	estimates, err := analyze.EstimateThresholds(r.Context(), h.pool, userID)
	if err != nil {
		log.Printf("profile: could not estimate thresholds for user %d: %v", userID, err)
	}

	gaps, err := analyze.DataGaps(r.Context(), h.pool, userID, estimates)
	if err != nil {
		log.Printf("profile: could not determine data gaps for user %d: %v", userID, err)
	}

	observedMaxHR, err := analyze.ObservedMax(r.Context(), h.pool, userID)
	if err != nil {
		log.Printf("profile: could not load observed max heart rate for user %d: %v", userID, err)
	}

	writeJSON(w, settingsResponse{
		settings: s, Username: username, DisplayName: displayName,
		Estimates: estimates, Gaps: gaps, ObservedMaxHR: observedMaxHR,
	})
}

// update is a partial PATCH; a set field cannot be cleared to NULL, as FTP and LTHR only ever get corrected.
func (h *Handlers) update(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())

	var body settings
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	if refusal := settingsRefusal(body); refusal != "" {
		http.Error(w, refusal, http.StatusBadRequest)
		return
	}
	if err := h.saveSettings(r.Context(), userID, body); err != nil {
		http.Error(w, "could not update settings", http.StatusInternalServerError)
		return
	}

	// Best effort: rescore unscored rides and those on an assumed threshold, which these fields can replace.
	if body.FTPWatts != nil || body.LTHRBpm != nil || body.BirthYear != nil {
		h.recomputeMissingTSS(r.Context(), userID)
	}

	h.get(w, r)
}

// settingsRefusal is why a PATCH is refused, or "" when every field sent is plausible.
func settingsRefusal(body settings) string {
	switch {
	case body.FTPWatts != nil && *body.FTPWatts <= 0:
		return "ftp_watts must be positive"
	case body.LTHRBpm != nil && *body.LTHRBpm <= 0:
		return "lthr_bpm must be positive"
	// A plausibility range, not a judgement: it catches grams entered as kilograms.
	case body.WeightKg != nil && (*body.WeightKg < 20 || *body.WeightKg > 300):
		return "weight_kg must be between 20 and 300"
	case body.PrimaryMetric != nil && !allowedMetrics[*body.PrimaryMetric]:
		return "unknown primary_metric"
	// Wide enough for anyone on a bike, narrow enough to catch a typo before it skews the calorie estimate.
	case body.BirthYear != nil && (*body.BirthYear < 1900 || *body.BirthYear > time.Now().Year()-10):
		return "birth_year is out of range"
	case body.Sex != nil && !allowedSexes[*body.Sex]:
		return "unknown sex"
	}
	return ""
}

func (h *Handlers) saveSettings(ctx context.Context, userID int64, body settings) error {
	_, err := h.pool.Exec(ctx, `
		UPDATE users SET
			ftp_watts = COALESCE($2, ftp_watts),
			lthr_bpm = COALESCE($3, lthr_bpm),
			weight_kg = COALESCE($4, weight_kg),
			primary_metric = COALESCE($5, primary_metric),
			birth_year = COALESCE($6, birth_year),
			sex = COALESCE($7, sex),
			compare_opt_in = COALESCE($8, compare_opt_in)
		WHERE id = $1`,
		userID, body.FTPWatts, body.LTHRBpm, body.WeightKg, body.PrimaryMetric,
		body.BirthYear, body.Sex, body.CompareOptIn,
	)
	return err
}

func (h *Handlers) recomputeMissingTSS(ctx context.Context, userID int64) {
	rows, err := h.pool.Query(ctx,
		`SELECT id FROM activities WHERE user_id = $1 AND (training_stress_score IS NULL OR tss_assumed)`, userID)
	if err != nil {
		log.Printf("profile: recomputeMissingTSS: user_id=%d query failed: %v", userID, err)
		return
	}
	var activityIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			log.Printf("profile: recomputeMissingTSS: user_id=%d scan failed: %v", userID, err)
			return
		}
		activityIDs = append(activityIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		log.Printf("profile: recomputeMissingTSS: user_id=%d rows error: %v", userID, err)
		return
	}

	for _, id := range activityIDs {
		if err := analyze.Activity(ctx, h.pool, id); err != nil {
			log.Printf("profile: recomputeMissingTSS: user_id=%d activity_id=%d failed: %v", userID, id, err)
		}
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
