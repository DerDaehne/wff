package activities

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/DerDaehne/wff/internal/auth"
)

// export serves the uploaded bytes rather than a regenerated GPX/TCX: every recorded field, no format code.
func (h *Handlers) export(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())

	activityID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid activity id", http.StatusBadRequest)
		return
	}

	var ownerID int64
	var startedAt time.Time
	var rawPath *string
	err = h.pool.QueryRow(r.Context(),
		`SELECT user_id, started_at, raw_file_path FROM activities WHERE id = $1`, activityID,
	).Scan(&ownerID, &startedAt, &rawPath)
	if err != nil || ownerID != userID {
		// Same 404 for "not yours" and "doesn't exist" — see samples().
		http.Error(w, "activity not found", http.StatusNotFound)
		return
	}
	if rawPath == nil {
		http.Error(w, "no raw file stored for this activity", http.StatusNotFound)
		return
	}

	filename := fmt.Sprintf("fahrt-%s.fit", startedAt.Format("2006-01-02"))
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	http.ServeFile(w, r, *rawPath)
}

type exportSettings struct {
	FTPWatts      *int     `json:"ftp_watts"`
	LTHRBpm       *int     `json:"lthr_bpm"`
	WeightKg      *float64 `json:"weight_kg"`
	PrimaryMetric *string  `json:"primary_metric"`
	BirthYear     *int     `json:"birth_year"`
	Sex           *string  `json:"sex"`
}

// exportActivity is every stored ride figure but user_id and raw_file_path; the raw file travels alongside.
type exportActivity struct {
	ID                   int64     `json:"id"`
	ExternalUID          string    `json:"external_uid"`
	Sport                string    `json:"sport"`
	StartedAt            time.Time `json:"started_at"`
	ElapsedSeconds       int       `json:"elapsed_seconds"`
	MovingSeconds        int       `json:"moving_seconds"`
	DistanceMeters       *float64  `json:"distance_meters"`
	ElevationGainMeters  *float64  `json:"elevation_gain_meters"`
	AvgPowerWatts        *float64  `json:"avg_power_watts"`
	MaxPowerWatts        *float64  `json:"max_power_watts"`
	NormalizedPowerWatts *float64  `json:"normalized_power_watts"`
	AvgHeartRate         *float64  `json:"avg_heart_rate"`
	MaxHeartRate         *float64  `json:"max_heart_rate"`
	AvgCadence           *float64  `json:"avg_cadence"`
	MaxCadence           *float64  `json:"max_cadence"`
	IntensityFactor      *float64  `json:"intensity_factor"`
	TrainingStressScore  *float64  `json:"training_stress_score"`
	rawFilePath          *string
}

// meExport zips profile, ride figures and raw files; samples live in the raw files, not again as JSON.
func (h *Handlers) meExport(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())

	username, settings, err := h.exportProfile(r.Context(), userID)
	if err != nil {
		http.Error(w, "could not load profile", http.StatusInternalServerError)
		return
	}
	activities, err := h.exportActivities(r.Context(), userID)
	if err != nil {
		http.Error(w, "could not load activities", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="wff-export-%s.zip"`, username))
	writeExportZip(w, settings, activities)
}

func (h *Handlers) exportProfile(ctx context.Context, userID int64) (string, exportSettings, error) {
	var username string
	var settings exportSettings
	err := h.pool.QueryRow(ctx, `
		SELECT username, ftp_watts, lthr_bpm, weight_kg, primary_metric, birth_year, sex
		FROM users WHERE id = $1`, userID,
	).Scan(&username, &settings.FTPWatts, &settings.LTHRBpm, &settings.WeightKg,
		&settings.PrimaryMetric, &settings.BirthYear, &settings.Sex,
	)
	return username, settings, err
}

func (h *Handlers) exportActivities(ctx context.Context, userID int64) ([]exportActivity, error) {
	rows, err := h.pool.Query(ctx, `
		SELECT id, external_uid, sport, started_at, elapsed_seconds, moving_seconds,
		       distance_meters, elevation_gain_meters, avg_power_watts, max_power_watts,
		       normalized_power_watts, avg_heart_rate, max_heart_rate, avg_cadence, max_cadence,
		       intensity_factor, training_stress_score, raw_file_path
		FROM activities WHERE user_id = $1 ORDER BY started_at`,
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var activities []exportActivity
	for rows.Next() {
		var a exportActivity
		if err := rows.Scan(&a.ID, &a.ExternalUID, &a.Sport, &a.StartedAt, &a.ElapsedSeconds, &a.MovingSeconds,
			&a.DistanceMeters, &a.ElevationGainMeters, &a.AvgPowerWatts, &a.MaxPowerWatts,
			&a.NormalizedPowerWatts, &a.AvgHeartRate, &a.MaxHeartRate, &a.AvgCadence, &a.MaxCadence,
			&a.IntensityFactor, &a.TrainingStressScore, &a.rawFilePath,
		); err != nil {
			return nil, err
		}
		activities = append(activities, a)
	}
	return activities, rows.Err()
}

func writeExportZip(w io.Writer, settings exportSettings, activities []exportActivity) {
	zw := zip.NewWriter(w)
	defer zw.Close()

	if f, err := zw.Create("profil.json"); err == nil {
		json.NewEncoder(f).Encode(settings)
	}
	if f, err := zw.Create("fahrten.json"); err == nil {
		json.NewEncoder(f).Encode(activities)
	}
	for _, a := range activities {
		addRawFile(zw, a)
	}
}

func addRawFile(zw *zip.Writer, a exportActivity) {
	if a.rawFilePath == nil {
		return
	}
	raw, err := os.ReadFile(*a.rawFilePath)
	if err != nil {
		return // best-effort: a file missing on disk must not sink the whole export
	}
	name := fmt.Sprintf("fahrten/%s-%d.fit", a.StartedAt.Format("2006-01-02"), a.ID)
	if f, err := zw.Create(name); err == nil {
		f.Write(raw)
	}
}
