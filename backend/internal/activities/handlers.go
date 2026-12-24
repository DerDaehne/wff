// Package activities serves a rider's rides over HTTP: upload, list, ride detail, story, export and sharing.
package activities

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
	_ "time/tzdata" // the runtime images ship no zoneinfo, and ?tz= may name any IANA zone

	"github.com/DerDaehne/wff/internal/analyze"
	"github.com/DerDaehne/wff/internal/auth"
	"github.com/DerDaehne/wff/internal/bikes"
	"github.com/DerDaehne/wff/internal/enrich"
	"github.com/DerDaehne/wff/internal/fitparse"
	"github.com/DerDaehne/wff/internal/ingest"
	"github.com/DerDaehne/wff/internal/openmeteo"
	"github.com/jackc/pgx/v5/pgxpool"
)

// maxUploadBytes is generous: even a multi-hour ride recorded at 1 Hz is a few MB of .fit.
const maxUploadBytes = 50 << 20

type Handlers struct {
	pool      *pgxpool.Pool
	uploadDir string
	weather   *openmeteo.Client
}

func NewHandlers(pool *pgxpool.Pool, uploadDir string, weather *openmeteo.Client) *Handlers {
	return &Handlers{pool: pool, uploadDir: uploadDir, weather: weather}
}

func (h *Handlers) Register(mux *http.ServeMux) {
	// The only route that also takes a device token, so an iOS Shortcut can post a ride without a session.
	mux.Handle("POST /api/activities", auth.RequireUploadAuth(h.pool)(http.HandlerFunc(h.upload)))
	mux.Handle("GET /api/activities", auth.RequireAuth(h.pool)(http.HandlerFunc(h.list)))
	mux.Handle("DELETE /api/activities/{id}", auth.RequireAuth(h.pool)(http.HandlerFunc(h.deleteActivity)))
	mux.Handle("GET /api/activities/{id}/bike", auth.RequireAuth(h.pool)(http.HandlerFunc(h.getActivityBike)))
	mux.Handle("PATCH /api/activities/{id}/bike", auth.RequireAuth(h.pool)(http.HandlerFunc(h.updateActivityBike)))
	mux.Handle("PATCH /api/activities/bike-assignment", auth.RequireAuth(h.pool)(http.HandlerFunc(h.bulkAssignBike)))
	mux.Handle("GET /api/activities/{id}/samples", auth.RequireAuth(h.pool)(http.HandlerFunc(h.samples)))
	mux.Handle("GET /api/activities/{id}/laps", auth.RequireAuth(h.pool)(http.HandlerFunc(h.laps)))
	mux.Handle("GET /api/activities/{id}/weather", auth.RequireAuth(h.pool)(http.HandlerFunc(h.weatherSummary)))
	mux.Handle("GET /api/activities/{id}/story", auth.RequireAuth(h.pool)(http.HandlerFunc(h.story)))
	mux.Handle("GET /api/activities/{id}/export", auth.RequireAuth(h.pool)(http.HandlerFunc(h.export)))
	mux.Handle("GET /api/me/export", auth.RequireAuth(h.pool)(http.HandlerFunc(h.meExport)))
	mux.Handle("GET /api/activities/{id}/share", auth.RequireAuth(h.pool)(http.HandlerFunc(h.getShare)))
	mux.Handle("POST /api/activities/{id}/share", auth.RequireAuth(h.pool)(http.HandlerFunc(h.createShare)))
	mux.Handle("DELETE /api/activities/{id}/share", auth.RequireAuth(h.pool)(http.HandlerFunc(h.revokeShare)))
	// Public: the only route in the app answered without a session.
	mux.Handle("GET /api/share/{token}", http.HandlerFunc(h.publicShare))
	// Android's share sheet navigates here, so it lives outside /api and answers with a redirect, not JSON.
	mux.Handle("POST /share-target", auth.RequireAuth(h.pool)(http.HandlerFunc(h.shareTarget)))
}

// story explains the ride in plain language; the wording and its thresholds live in analyze.RideStory.
func (h *Handlers) story(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())

	activityID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid activity id", http.StatusBadRequest)
		return
	}

	location, err := viewerLocation(r.URL.Query().Get("tz"))
	if err != nil {
		http.Error(w, "invalid time zone", http.StatusBadRequest)
		return
	}

	ride, err := h.loadRideForStory(r.Context(), activityID)
	if err != nil || ride.ownerID != userID {
		// Same 404 for "not yours" and "doesn't exist" — see samples().
		http.Error(w, "activity not found", http.StatusNotFound)
		return
	}
	h.addWeather(r.Context(), &ride)
	for _, step := range rideStorySteps {
		if err := step.add(h, r.Context(), &ride); err != nil {
			http.Error(w, step.failure, http.StatusInternalServerError)
			return
		}
	}

	ride.facts.StartedAt = ride.facts.StartedAt.In(location)
	writeActivitiesJSON(w, analyze.RideStory(ride.facts))
}

// viewerLocation is the IANA zone the viewer's browser sent, or the server's own when it sent none.
func viewerLocation(name string) (*time.Location, error) {
	if name == "" {
		return time.Local, nil
	}
	return time.LoadLocation(name)
}

// rideForStory is a ride's analyze.RideFacts plus what the story steps need to fill in the rest.
type rideForStory struct {
	activityID, ownerID       int64
	facts                     analyze.RideFacts
	normalizedPower, avgPower *float64
	lthrBpm                   *int
	observedMax               *analyze.ObservedMaxHR
}

// rideStorySteps run in order after the ride itself is loaded; each failure answers 500 with its own text.
var rideStorySteps = []struct {
	add     func(*Handlers, context.Context, *rideForStory) error
	failure string
}{
	{(*Handlers).addPriorRides, "could not load ride history"},
	{(*Handlers).addCourse, "could not load ride course"},
	{(*Handlers).addMilestones, "could not load ride history"},
	{(*Handlers).addEndurance, "could not evaluate endurance"},
	{(*Handlers).addObservedMax, "could not load observed maximum heart rate"},
	{(*Handlers).addZones, "could not compute heart-rate zones"},
}

func (h *Handlers) loadRideForStory(ctx context.Context, activityID int64) (rideForStory, error) {
	ride := rideForStory{activityID: activityID}
	f := &ride.facts
	err := h.pool.QueryRow(ctx, `
		SELECT a.user_id, a.started_at, a.elapsed_seconds, a.moving_seconds, a.distance_meters,
		       a.elevation_gain_meters, a.intensity_factor, a.training_stress_score, a.normalized_power_watts,
		       a.avg_power_watts, u.weight_kg, coalesce(u.primary_metric, ''), u.lthr_bpm,
		       a.avg_heart_rate, u.birth_year, u.sex, a.indoor, a.tss_assumed
		FROM activities a JOIN users u ON u.id = a.user_id
		WHERE a.id = $1`,
		activityID,
	).Scan(&ride.ownerID, &f.StartedAt, &f.ElapsedSeconds, &f.MovingSeconds, &f.DistanceMeters,
		&f.ElevationGainMeters, &f.IntensityFactor, &f.TSS, &ride.normalizedPower,
		&ride.avgPower, &f.WeightKg, &f.PrimaryMetric, &ride.lthrBpm,
		&f.AvgHeartRate, &f.BirthYear, &f.Sex, &f.Indoor, &f.LoadAssumed)
	f.FromPower = ride.normalizedPower != nil
	return ride, err
}

// addWeather is best effort: an unenriched ride simply gets no wind or temperature statement.
func (h *Handlers) addWeather(ctx context.Context, ride *rideForStory) {
	_ = h.pool.QueryRow(ctx, `
		SELECT avg(headwind_mps), avg(temperature_celsius)
		FROM enrichment WHERE activity_id = $1`,
		ride.activityID,
	).Scan(&ride.facts.HeadwindMps, &ride.facts.TemperatureCelsius)
}

// addPriorRides loads earlier rides only, as this ride in its own baseline would flatten the difference.
func (h *Handlers) addPriorRides(ctx context.Context, ride *rideForStory) error {
	// ponytail: the last 30 rides suffice for a median; widen the window if it must become season-aware.
	rows, err := h.pool.Query(ctx, `
		SELECT training_stress_score,
		       CASE WHEN NOT indoor AND moving_seconds > 0 AND distance_meters > 0
		            THEN distance_meters / moving_seconds * 3.6 END
		FROM activities
		WHERE user_id = $1 AND started_at < $2
		ORDER BY started_at DESC LIMIT 30`,
		ride.ownerID, ride.facts.StartedAt,
	)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var tss, speedKmh *float64
		if err := rows.Scan(&tss, &speedKmh); err != nil {
			return err
		}
		if tss != nil {
			ride.facts.PriorTSS = append(ride.facts.PriorTSS, *tss)
		}
		// Speed is the only baseline for riders without power or pulse, whose TSS is always NULL.
		if speedKmh != nil {
			ride.facts.PriorSpeedsKmh = append(ride.facts.PriorSpeedsKmh, *speedKmh)
		}
	}
	return rows.Err()
}

func (h *Handlers) addCourse(ctx context.Context, ride *rideForStory) error {
	course, err := h.courseStats(ctx, ride.activityID)
	ride.facts.Course = course
	return err
}

func (h *Handlers) addMilestones(ctx context.Context, ride *rideForStory) error {
	var err error
	ride.facts.Milestones, err = analyze.PriorBests(ctx, h.pool, ride.ownerID, ride.facts.StartedAt)
	return err
}

// addEndurance only supplies samples and steadiness inputs; analyze decides whether the ride says anything.
func (h *Handlers) addEndurance(ctx context.Context, ride *rideForStory) error {
	endurance, err := h.enduranceOf(ctx, ride.activityID, ride.facts.IntensityFactor, ride.avgPower, ride.normalizedPower)
	ride.facts.Endurance = endurance
	return err
}

func (h *Handlers) addObservedMax(ctx context.Context, ride *rideForStory) error {
	var err error
	ride.observedMax, err = analyze.ObservedMax(ctx, h.pool, ride.ownerID)
	return err
}

// addZones shows where the pulse sat; without a set threshold, a plausible observed maximum stands in.
func (h *Handlers) addZones(ctx context.Context, ride *rideForStory) error {
	effectiveLthr, assumedLthr := analyze.EffectiveLTHR(ride.lthrBpm, ride.observedMax, ride.facts.BirthYear)
	zones, err := analyze.ActivityZones(ctx, h.pool, ride.activityID, effectiveLthr, assumedLthr)
	ride.facts.Zones = zones
	return err
}

// courseStats is nil without usable GPS: then there is no course to talk about, which is not an error.
func (h *Handlers) courseStats(ctx context.Context, activityID int64) (*analyze.CourseStats, error) {
	samples, err := h.courseSamples(ctx, activityID)
	if err != nil || len(samples) < 2 {
		return nil, err
	}
	winds, err := h.windBuckets(ctx, activityID)
	if err != nil {
		return nil, err
	}
	stats := analyze.Course(samples, winds)
	if stats.DistanceMeters <= 0 {
		return nil, nil
	}
	return &stats, nil
}

func (h *Handlers) courseSamples(ctx context.Context, activityID int64) ([]analyze.CourseSample, error) {
	rows, err := h.pool.Query(ctx, `
		SELECT time, lat, lon, altitude_meters, speed_mps
		FROM samples WHERE activity_id = $1 ORDER BY time`,
		activityID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var samples []analyze.CourseSample
	for rows.Next() {
		var s analyze.CourseSample
		if err := rows.Scan(&s.Time, &s.Lat, &s.Lon, &s.AltitudeMeters, &s.SpeedMps); err != nil {
			return nil, err
		}
		samples = append(samples, s)
	}
	return samples, rows.Err()
}

func (h *Handlers) windBuckets(ctx context.Context, activityID int64) ([]analyze.WindBucket, error) {
	rows, err := h.pool.Query(ctx, `
		SELECT hour_bucket, wind_speed_mps, wind_direction_deg
		FROM enrichment WHERE activity_id = $1`,
		activityID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var winds []analyze.WindBucket
	for rows.Next() {
		var b analyze.WindBucket
		if err := rows.Scan(&b.Hour, &b.SpeedMps, &b.DirectionDeg); err != nil {
			return nil, err
		}
		winds = append(winds, b)
	}
	return winds, rows.Err()
}

type activitySummary struct {
	ID int64 `json:"id"`
	// Title is the name the ride has on its own page.
	Title               string    `json:"title"`
	StartedAt           time.Time `json:"started_at"`
	Sport               string    `json:"sport"`
	ElapsedSeconds      int       `json:"elapsed_seconds"`
	MovingSeconds       int       `json:"moving_seconds"`
	DistanceMeters      *float64  `json:"distance_meters"`
	TrainingStressScore *float64  `json:"training_stress_score"`
	// Carried on every row, so comparing two rides needs no extra request per ride.
	AvgPowerWatts *float64 `json:"avg_power_watts"`
	AvgHeartRate  *float64 `json:"avg_heart_rate"`
	IsShared      bool     `json:"is_shared"`
	Indoor        bool     `json:"indoor"` // a ride on a trainer
	// Zones is nil without enough recorded pulse, the same rule as on the ride detail.
	Zones *analyze.ZoneShares `json:"zones,omitempty"`
	// BikeID is nil for rides uploaded without an active bike; the bulk assignment backfills exactly these.
	BikeID *int64 `json:"bike_id"`

	intensityFactor, normalizedPower, elevationGainMeters *float64
}

// title needs Zones filled in: they tell an interval ride from a steady one.
func (a activitySummary) title() string {
	facts := analyze.RideFacts{
		DistanceMeters: a.DistanceMeters, ElevationGainMeters: a.elevationGainMeters,
		IntensityFactor: a.intensityFactor, FromPower: a.normalizedPower != nil, Indoor: a.Indoor,
	}
	if a.Zones != nil {
		facts.Zones = a.Zones.Distribution()
	}
	return analyze.RideTitle(facts)
}

func (h *Handlers) list(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())

	activities, err := h.activitySummaries(r.Context(), userID)
	if err != nil {
		http.Error(w, "could not load activities", http.StatusInternalServerError)
		return
	}
	if err := h.addZoneShares(r.Context(), userID, activities); err != nil {
		http.Error(w, "could not load activities", http.StatusInternalServerError)
		return
	}

	for i := range activities {
		activities[i].Title = activities[i].title()
	}

	writeActivitiesJSON(w, activities)
}

func (h *Handlers) activitySummaries(ctx context.Context, userID int64) ([]activitySummary, error) {
	rows, err := h.pool.Query(ctx,
		`SELECT id, started_at, sport, elapsed_seconds, moving_seconds, distance_meters, training_stress_score,
		        avg_power_watts, avg_heart_rate, indoor,
		        EXISTS (SELECT 1 FROM ride_shares s WHERE s.activity_id = a.id AND s.revoked_at IS NULL),
		        bike_id, intensity_factor, normalized_power_watts, elevation_gain_meters
		 FROM activities a WHERE user_id = $1 ORDER BY started_at DESC`,
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	activities := []activitySummary{} // never null in the JSON response
	for rows.Next() {
		var a activitySummary
		if err := rows.Scan(
			&a.ID, &a.StartedAt, &a.Sport, &a.ElapsedSeconds, &a.MovingSeconds, &a.DistanceMeters, &a.TrainingStressScore,
			&a.AvgPowerWatts, &a.AvgHeartRate, &a.Indoor, &a.IsShared, &a.BikeID,
			&a.intensityFactor, &a.normalizedPower, &a.elevationGainMeters,
		); err != nil {
			return nil, err
		}
		activities = append(activities, a)
	}
	return activities, rows.Err()
}

// addZoneShares shares the threshold path of ride detail and dashboard, so the views agree.
func (h *Handlers) addZoneShares(ctx context.Context, userID int64, activities []activitySummary) error {
	var lthrBpm, birthYear *int
	if err := h.pool.QueryRow(ctx,
		`SELECT lthr_bpm, birth_year FROM users WHERE id = $1`, userID,
	).Scan(&lthrBpm, &birthYear); err != nil {
		return err
	}
	observedMax, err := analyze.ObservedMax(ctx, h.pool, userID)
	if err != nil {
		return err
	}
	effectiveLthr, assumedLthr := analyze.EffectiveLTHR(lthrBpm, observedMax, birthYear)
	zonesByActivity, err := analyze.ActivityZoneShares(ctx, h.pool, activityIDs(activities), effectiveLthr, assumedLthr)
	if err != nil {
		return err
	}
	for i := range activities {
		if z, ok := zonesByActivity[activities[i].ID]; ok {
			activities[i].Zones = &z
		}
	}
	return nil
}

func activityIDs(activities []activitySummary) []int64 {
	var ids []int64
	for _, a := range activities {
		ids = append(ids, a.ID)
	}
	return ids
}

// deleteActivity needs one statement: samples, laps, weather, shares and power curve cascade via their FKs.
func (h *Handlers) deleteActivity(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())
	activityID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || !h.ownsActivity(r.Context(), userID, activityID) {
		// Same 404 for "not yours" and "doesn't exist" — see samples().
		http.Error(w, "activity not found", http.StatusNotFound)
		return
	}

	var rawPath *string
	if err := h.pool.QueryRow(r.Context(),
		`DELETE FROM activities WHERE id = $1 RETURNING raw_file_path`, activityID,
	).Scan(&rawPath); err != nil {
		http.Error(w, "could not delete activity", http.StatusInternalServerError)
		return
	}
	// Best effort: the rows are gone either way, and a leftover .fit is a cleanup nit, not a failed delete.
	if rawPath != nil {
		if err := os.Remove(*rawPath); err != nil && !os.IsNotExist(err) {
			log.Printf("delete activity %d: could not remove raw file %s: %v", activityID, *rawPath, err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// getActivityBike exists because there is no GET /api/activities/{id} the ride page could read bike_id from.
func (h *Handlers) getActivityBike(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())
	activityID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || !h.ownsActivity(r.Context(), userID, activityID) {
		http.Error(w, "activity not found", http.StatusNotFound)
		return
	}
	var bikeID *int64
	if err := h.pool.QueryRow(r.Context(),
		`SELECT bike_id FROM activities WHERE id = $1`, activityID,
	).Scan(&bikeID); err != nil {
		http.Error(w, "could not load activity", http.StatusInternalServerError)
		return
	}
	writeActivitiesJSON(w, struct {
		BikeID *int64 `json:"bike_id"`
	}{bikeID})
}

// updateActivityBike reassigns one ride; bike_id null clears it, e.g. for a ride on a borrowed bike.
func (h *Handlers) updateActivityBike(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())
	activityID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || !h.ownsActivity(r.Context(), userID, activityID) {
		http.Error(w, "activity not found", http.StatusNotFound)
		return
	}
	var body struct {
		BikeID *int64 `json:"bike_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	if body.BikeID != nil && !bikes.OwnsBike(r.Context(), h.pool, userID, *body.BikeID) {
		http.Error(w, "bike not found", http.StatusNotFound)
		return
	}
	if _, err := h.pool.Exec(r.Context(),
		`UPDATE activities SET bike_id = $1 WHERE id = $2`, body.BikeID, activityID,
	); err != nil {
		http.Error(w, "could not update activity", http.StatusInternalServerError)
		return
	}
	writeActivitiesJSON(w, struct {
		BikeID *int64 `json:"bike_id"`
	}{body.BikeID})
}

// bulkAssignBike deliberately accepts a retired bike: backfilling history often credits a bike since sold.
func (h *Handlers) bulkAssignBike(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())
	var body struct {
		ActivityIDs []int64 `json:"activity_ids"`
		BikeID      int64   `json:"bike_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	if len(body.ActivityIDs) == 0 {
		http.Error(w, "activity_ids is required", http.StatusBadRequest)
		return
	}
	if !bikes.OwnsBike(r.Context(), h.pool, userID, body.BikeID) {
		http.Error(w, "bike not found", http.StatusNotFound)
		return
	}
	if _, err := h.pool.Exec(r.Context(),
		`UPDATE activities SET bike_id = $1 WHERE id = ANY($2) AND user_id = $3`,
		body.BikeID, body.ActivityIDs, userID,
	); err != nil {
		http.Error(w, "could not assign bike", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type sampleDTO struct {
	Time           time.Time `json:"time"`
	Lat            *float64  `json:"lat"`
	Lon            *float64  `json:"lon"`
	AltitudeMeters *float64  `json:"altitude_meters"`
	PowerWatts     *int      `json:"power_watts"`
	HeartRate      *int      `json:"heart_rate"`

	GradePercent                    *float64 `json:"grade_percent"`
	CaloriesKcal                    *int     `json:"calories_kcal"`
	LeftRightBalancePercent         *float64 `json:"left_right_balance_percent"`
	LeftRightBalanceRightLeg        *bool    `json:"left_right_balance_right_leg"`
	LeftTorqueEffectivenessPercent  *float64 `json:"left_torque_effectiveness_percent"`
	RightTorqueEffectivenessPercent *float64 `json:"right_torque_effectiveness_percent"`
	LeftPedalSmoothnessPercent      *float64 `json:"left_pedal_smoothness_percent"`
	RightPedalSmoothnessPercent     *float64 `json:"right_pedal_smoothness_percent"`
	CombinedPedalSmoothnessPercent  *float64 `json:"combined_pedal_smoothness_percent"`
	GpsAccuracyMeters               *int     `json:"gps_accuracy_meters"`
	Resistance                      *int     `json:"resistance"`
}

// samples checks ownership itself: RequireAuth proves who is asking, not that the ride is theirs.
func (h *Handlers) samples(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())

	activityID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid activity id", http.StatusBadRequest)
		return
	}

	var ownerID int64
	err = h.pool.QueryRow(r.Context(), `SELECT user_id FROM activities WHERE id = $1`, activityID).Scan(&ownerID)
	if err != nil || ownerID != userID {
		// One 404 for missing and foreign rides, so the status code does not reveal which ids exist.
		http.Error(w, "activity not found", http.StatusNotFound)
		return
	}

	samples, err := h.loadSamples(r.Context(), activityID)
	if err != nil {
		http.Error(w, "could not load samples", http.StatusInternalServerError)
		return
	}
	writeActivitiesJSON(w, samples)
}

func (h *Handlers) loadSamples(ctx context.Context, activityID int64) ([]sampleDTO, error) {
	rows, err := h.pool.Query(ctx,
		`SELECT time, lat, lon, altitude_meters, power_watts, heart_rate,
		        grade_percent, calories_kcal, left_right_balance_percent, left_right_balance_right_leg,
		        left_torque_effectiveness_percent, right_torque_effectiveness_percent,
		        left_pedal_smoothness_percent, right_pedal_smoothness_percent, combined_pedal_smoothness_percent,
		        gps_accuracy_meters, resistance
		 FROM samples WHERE activity_id = $1 ORDER BY time`,
		activityID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	samples := []sampleDTO{} // never null in the JSON response
	for rows.Next() {
		var s sampleDTO
		if err := rows.Scan(
			&s.Time, &s.Lat, &s.Lon, &s.AltitudeMeters, &s.PowerWatts, &s.HeartRate,
			&s.GradePercent, &s.CaloriesKcal, &s.LeftRightBalancePercent, &s.LeftRightBalanceRightLeg,
			&s.LeftTorqueEffectivenessPercent, &s.RightTorqueEffectivenessPercent,
			&s.LeftPedalSmoothnessPercent, &s.RightPedalSmoothnessPercent, &s.CombinedPedalSmoothnessPercent,
			&s.GpsAccuracyMeters, &s.Resistance,
		); err != nil {
			return nil, err
		}
		samples = append(samples, s)
	}
	return samples, rows.Err()
}

type lapDTO struct {
	LapIndex       int       `json:"lap_index"`
	StartedAt      time.Time `json:"started_at"`
	ElapsedSeconds int       `json:"elapsed_seconds"`
	DistanceMeters *float64  `json:"distance_meters"`
	AvgPowerWatts  *float64  `json:"avg_power_watts"`
	MaxPowerWatts  *float64  `json:"max_power_watts"`
	AvgHeartRate   *float64  `json:"avg_heart_rate"`
	MaxHeartRate   *float64  `json:"max_heart_rate"`
	AvgSpeedMps    *float64  `json:"avg_speed_mps"`
	MaxSpeedMps    *float64  `json:"max_speed_mps"`
}

func (h *Handlers) laps(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())

	activityID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid activity id", http.StatusBadRequest)
		return
	}

	var ownerID int64
	err = h.pool.QueryRow(r.Context(), `SELECT user_id FROM activities WHERE id = $1`, activityID).Scan(&ownerID)
	if err != nil || ownerID != userID {
		http.Error(w, "activity not found", http.StatusNotFound)
		return
	}

	rows, err := h.pool.Query(r.Context(),
		`SELECT lap_index, started_at, elapsed_seconds, distance_meters,
		        avg_power_watts, max_power_watts, avg_heart_rate, max_heart_rate, avg_speed_mps, max_speed_mps
		 FROM laps WHERE activity_id = $1 ORDER BY lap_index`,
		activityID,
	)
	if err != nil {
		http.Error(w, "could not load laps", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	laps := []lapDTO{} // never null in the JSON response
	for rows.Next() {
		var l lapDTO
		if err := rows.Scan(
			&l.LapIndex, &l.StartedAt, &l.ElapsedSeconds, &l.DistanceMeters,
			&l.AvgPowerWatts, &l.MaxPowerWatts, &l.AvgHeartRate, &l.MaxHeartRate, &l.AvgSpeedMps, &l.MaxSpeedMps,
		); err != nil {
			http.Error(w, "could not load laps", http.StatusInternalServerError)
			return
		}
		laps = append(laps, l)
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "could not load laps", http.StatusInternalServerError)
		return
	}

	writeActivitiesJSON(w, laps)
}

type weatherSummaryDTO struct {
	AvgWindSpeedMps       *float64 `json:"avg_wind_speed_mps"`
	AvgHeadwindMps        *float64 `json:"avg_headwind_mps"`
	AvgTemperatureCelsius *float64 `json:"avg_temperature_celsius"`
	BucketsEnriched       int      `json:"buckets_enriched"`
}

// weatherSummary with BucketsEnriched 0 means not enriched yet or no GPS: nothing to show, not an error.
func (h *Handlers) weatherSummary(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())

	activityID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid activity id", http.StatusBadRequest)
		return
	}

	var ownerID int64
	err = h.pool.QueryRow(r.Context(), `SELECT user_id FROM activities WHERE id = $1`, activityID).Scan(&ownerID)
	if err != nil || ownerID != userID {
		http.Error(w, "activity not found", http.StatusNotFound)
		return
	}

	var summary weatherSummaryDTO
	if err := h.pool.QueryRow(r.Context(), `
		SELECT avg(wind_speed_mps), avg(headwind_mps), avg(temperature_celsius), count(*)
		FROM enrichment WHERE activity_id = $1`,
		activityID,
	).Scan(&summary.AvgWindSpeedMps, &summary.AvgHeadwindMps, &summary.AvgTemperatureCelsius, &summary.BucketsEnriched); err != nil {
		http.Error(w, "could not load weather summary", http.StatusInternalServerError)
		return
	}

	writeActivitiesJSON(w, summary)
}

func writeActivitiesJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func (h *Handlers) upload(w http.ResponseWriter, r *http.Request) {
	userID, ok := auth.UserID(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		http.Error(w, "request too large or malformed", http.StatusRequestEntityTooLarge)
		return
	}

	file, _, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "missing \"file\" field", http.StatusBadRequest)
		return
	}
	defer file.Close()

	raw, err := io.ReadAll(file)
	if err != nil {
		http.Error(w, "could not read upload", http.StatusBadRequest)
		return
	}

	activityID, err := h.ingestRide(r.Context(), userID, raw)
	switch {
	case errors.Is(err, ingest.ErrDuplicateActivity):
		http.Error(w, "activity already exists", http.StatusConflict)
		return
	case errors.Is(err, errInvalidFit):
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	case err != nil:
		log.Printf("upload: user %d: %v", userID, err)
		http.Error(w, "could not store activity", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	w.Write([]byte(`{"activity_id":` + strconv.FormatInt(activityID, 10) + `}`))
}

// errInvalidFit tells "not a ride" from "could not store it": each gets its own HTTP answer and share text.
var errInvalidFit = errors.New("invalid .fit file")

// ingestRide is the upload pipeline without HTTP, shared by the upload endpoint and the Android share target.
func (h *Handlers) ingestRide(ctx context.Context, userID int64, raw []byte) (int64, error) {
	act, err := fitparse.Parse(raw)
	if err != nil {
		return 0, fmt.Errorf("%w: %s", errInvalidFit, err)
	}

	externalUID := ingest.ExternalUID(act.FileID, raw)

	rawPath, err := h.saveRawFile(userID, externalUID, raw)
	if err != nil {
		return 0, err
	}

	activityID, err := ingest.Store(ctx, h.pool, userID, act, externalUID)
	if err != nil {
		if errors.Is(err, ingest.ErrDuplicateActivity) {
			// rawPath derives from externalUID, so on a duplicate the file still belongs to the original ride.
			return 0, err
		}
		os.Remove(rawPath) // genuine failure: no activity row references this file
		return 0, err
	}

	// The active bike, never asked at upload, so a rider with one bike never sees the question.
	if _, err := h.pool.Exec(ctx, `
		UPDATE activities SET raw_file_path = $1,
			bike_id = (SELECT active_bike_id FROM users WHERE id = $3)
		WHERE id = $2`,
		rawPath, activityID, userID,
	); err != nil {
		return 0, err
	}

	// Pure CPU over stored samples, so synchronous; a failure only leaves NP/IF/TSS NULL, the upload stands.
	if err := analyze.Activity(ctx, h.pool, activityID); err != nil {
		log.Printf("analyze: activity %d: %v", activityID, err)
	}

	// Latency shortcut only (ERA5 lags ~5 days, the poller is the durable path); it outlives the request.
	go func() {
		if _, err := enrich.Activity(context.Background(), h.pool, h.weather, activityID); err != nil {
			log.Printf("enrich: immediate attempt for activity %d: %v", activityID, err)
		}
	}()

	return activityID, nil
}

// shareTarget redirects even on failure: the browser navigates, so each outcome lands on a readable page.
func (h *Handlers) shareTarget(w http.ResponseWriter, r *http.Request) {
	userID, ok := auth.UserID(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		redirectAfterShare(w, r, "zu-gross")
		return
	}

	file, _, err := r.FormFile("file")
	if err != nil {
		redirectAfterShare(w, r, "keine-datei")
		return
	}
	defer file.Close()

	raw, err := io.ReadAll(file)
	if err != nil {
		redirectAfterShare(w, r, "nicht-lesbar")
		return
	}

	activityID, err := h.ingestRide(r.Context(), userID, raw)
	switch {
	case errors.Is(err, ingest.ErrDuplicateActivity):
		// Sharing a ride twice is a normal slip, not worth an error page.
		redirectAfterShare(w, r, "schon-vorhanden")
		return
	case errors.Is(err, errInvalidFit):
		redirectAfterShare(w, r, "keine-fit-datei")
		return
	case err != nil:
		log.Printf("share-target: user %d: %v", userID, err)
		redirectAfterShare(w, r, "fehlgeschlagen")
		return
	}

	// 303 so that reloading the destination doesn't repost the file.
	http.Redirect(w, r, "/rides/"+strconv.FormatInt(activityID, 10), http.StatusSeeOther)
}

func redirectAfterShare(w http.ResponseWriter, r *http.Request, reason string) {
	http.Redirect(w, r, "/upload?geteilt="+reason, http.StatusSeeOther)
}

func (h *Handlers) saveRawFile(userID int64, externalUID string, raw []byte) (string, error) {
	dir := filepath.Join(h.uploadDir, strconv.FormatInt(userID, 10))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, externalUID+".fit")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func (h *Handlers) enduranceOf(ctx context.Context, activityID int64, intensityFactor, avgPower, normalizedPower *float64) (*analyze.Efficiency, error) {
	samples, err := h.effortSamples(ctx, activityID)
	if err != nil {
		return nil, err
	}
	efficiency, ok := analyze.EfficiencyOf(samples, intensityFactor, variabilityOf(avgPower, normalizedPower))
	if !ok {
		return nil, nil
	}
	return &efficiency, nil
}

// variabilityOf is NP/average power, or a neutral 1.0 without power, so intensity and duration decide.
func variabilityOf(avgPower, normalizedPower *float64) float64 {
	if avgPower != nil && normalizedPower != nil && *avgPower > 0 {
		return *normalizedPower / *avgPower
	}
	return 1.0
}

// effortSamples weighs each sample by the seconds since the one before it.
func (h *Handlers) effortSamples(ctx context.Context, activityID int64) ([]analyze.EffortSample, error) {
	rows, err := h.pool.Query(ctx, `
		SELECT time, power_watts, speed_mps, heart_rate
		FROM samples WHERE activity_id = $1 ORDER BY time`,
		activityID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var (
		samples []analyze.EffortSample
		prev    time.Time
	)
	for rows.Next() {
		var (
			t         time.Time
			power, hr *int
			speed     *float64
		)
		if err := rows.Scan(&t, &power, &speed, &hr); err != nil {
			return nil, err
		}
		seconds := secondsCovered(prev, t)
		prev = t
		if seconds == 0 {
			continue
		}
		samples = append(samples, analyze.EffortSample{
			Seconds:      seconds,
			PowerWatts:   intPtrToFloatPtr(power),
			SpeedMps:     speed,
			HeartRateBpm: intPtrToFloatPtr(hr),
		})
	}
	return samples, rows.Err()
}

// secondsCovered is the gap to the previous sample, or 0 for the first sample and after a stop.
func secondsCovered(prev, t time.Time) float64 {
	if prev.IsZero() {
		return 0
	}
	// A stop must not weigh into either half of the ride.
	gap := t.Sub(prev).Seconds()
	if gap <= 0 || gap > analyze.MaxSampleGapSeconds {
		return 0
	}
	return gap
}

func intPtrToFloatPtr(v *int) *float64 {
	if v == nil {
		return nil
	}
	f := float64(*v)
	return &f
}
