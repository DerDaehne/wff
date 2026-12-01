// Package profile exposes per-user training settings (FTP, LTHR) that the
// analysis pipeline (internal/analyze) reads to compute IF/TSS. No FTP
// history/versioning: the current value applies to future calculations
// only, past activities keep whatever they were computed with (see
// arch-wff-analyze).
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
	FTPWatts *int `json:"ftp_watts"`
	LTHRBpm  *int `json:"lthr_bpm"`
	// WeightKg turns climbing speed into a power estimate (#610); optional,
	// because everything else works without it.
	WeightKg *float64 `json:"weight_kg"`
	// PrimaryMetric is the figure the rider wants to see first (#616).
	PrimaryMetric *string `json:"primary_metric"`
	// BirthYear and Sex are what the energy estimate needs beyond the weight
	// (#625). Year rather than age, so it does not go stale.
	BirthYear *int    `json:"birth_year"`
	Sex       *string `json:"sex"`
	// CompareOptIn shares this rider's relative training-success trend with
	// every other rider who has also opted in (#642) — symmetric: seeing
	// requires being seen, no per-person visibility in v1.
	CompareOptIn *bool `json:"compare_opt_in"`
}

// allowedSexes mirrors the two coefficient sets the Keytel formula publishes.
// Anything else is rejected rather than stored and silently ignored.
var allowedSexes = map[string]bool{
	analyze.SexMale:   true,
	analyze.SexFemale: true,
}

// allowedMetrics guards the one settings field that is a free-form string.
// Anything outside this set would silently fall back to the default order,
// which looks like the setting being ignored — better to reject it.
var allowedMetrics = map[string]bool{
	analyze.MetricDistance:  true,
	analyze.MetricSpeed:     true,
	analyze.MetricDuration:  true,
	analyze.MetricElevation: true,
	analyze.MetricLoad:      true,
}

// settingsResponse carries the stored values plus what the rider's own rides
// suggest they should be (#609). Suggestions are never applied automatically —
// a value the rider entered is theirs, and an estimate silently overwriting it
// would be worse than no estimate at all.
type settingsResponse struct {
	settings
	// Username/DisplayName are read-only here (settings has no field for
	// them — there's no rename flow yet) — the profile page's identity
	// header needs them and this is the endpoint it already calls.
	Username    string            `json:"username"`
	DisplayName string            `json:"display_name"`
	Estimates   analyze.Estimates `json:"estimates"`
	// Gaps say what the app still cannot tell this rider, and which ride would
	// change that (#612).
	Gaps []analyze.Gap `json:"gaps"`
	// ObservedMaxHR is the hardest pulse any ride has recorded, with its date
	// — an observation, not a measured maximum (#624).
	ObservedMaxHR *analyze.ObservedMaxHR `json:"observed_max_hr"`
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

// update is a partial PATCH: omitted fields keep their current value. There
// is currently no way to clear a field back to NULL once set — acceptable
// for this MVP (FTP/LTHR practically only ever get corrected, not removed).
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

	// Setting FTP/LTHR for the first time shouldn't strand every activity
	// uploaded before that moment without a TSS forever — recompute the
	// ones that don't have one yet, and the ones scored on an assumed
	// threshold (#1955), which a real one (or a birth year that changes what
	// counts as plausible) replaces. Best-effort: a failure here doesn't fail
	// the settings update itself, just logs (the next poller/upload-triggered
	// analyze call would eventually catch new activities anyway; this is
	// specifically for the backlog of already-uploaded ones).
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
	// A plausibility range, not a validation of the person: it exists to catch
	// grams entered as kilograms, which would make every W/kg figure absurd.
	case body.WeightKg != nil && (*body.WeightKg < 20 || *body.WeightKg > 300):
		return "weight_kg must be between 20 and 300"
	case body.PrimaryMetric != nil && !allowedMetrics[*body.PrimaryMetric]:
		return "unknown primary_metric"
	// A window wide enough for anybody who rides a bike, narrow enough to catch
	// a mistyped year — which would otherwise feed a confident wrong number
	// into the calorie estimate.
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
