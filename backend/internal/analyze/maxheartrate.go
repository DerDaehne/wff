package analyze

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ObservedMaxHR is the hardest pulse seen so far, not a test result, and must be labelled as such.
type ObservedMaxHR struct {
	Bpm        int       `json:"bpm"`
	ActivityID int64     `json:"activity_id"`
	RiddenAt   time.Time `json:"ridden_at"`
}

const (
	// observedMaxPlausibleShare: below it of the age-predicted max the rider never went hard enough to count.
	observedMaxPlausibleShare = 0.80
	// observedMaxCeilingShare: above it a reading is likely a sensor glitch that would inflate every zone.
	observedMaxCeilingShare = 1.10
	// absoluteMaxPlausibleBpm catches instrument noise when no birth year allows a prediction.
	absoluteMaxPlausibleBpm = 230
	// assumedLTHRShareOfMax: the common rule of thumb for threshold vs. max, looser than a 20-minute test.
	assumedLTHRShareOfMax = 0.92
)

// ageMaxHeartRate is Tanaka (208 − 0.7 × age), closer than "220 − age"; a sanity check, never shown.
func ageMaxHeartRate(age int) float64 {
	return 208 - 0.7*float64(age)
}

// ObservedMax is nil, without an error, when no ride recorded a pulse.
func ObservedMax(ctx context.Context, pool *pgxpool.Pool, userID int64) (*ObservedMaxHR, error) {
	var m ObservedMaxHR
	err := pool.QueryRow(ctx, `
		SELECT max_heart_rate, id, started_at FROM activities
		WHERE user_id = $1 AND max_heart_rate IS NOT NULL
		ORDER BY max_heart_rate DESC, started_at DESC
		LIMIT 1`,
		userID,
	).Scan(&m.Bpm, &m.ActivityID, &m.RiddenAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &m, nil
}

// plausible: hard enough to count and short of a likely sensor glitch, judged at the rider's age on that day.
func (m ObservedMaxHR) plausible(birthYear *int) bool {
	if m.Bpm > absoluteMaxPlausibleBpm {
		return false
	}
	age, ok := ageAt(m.RiddenAt, birthYear)
	if !ok {
		return true
	}
	predicted := ageMaxHeartRate(age)
	return float64(m.Bpm) >= observedMaxPlausibleShare*predicted &&
		float64(m.Bpm) <= observedMaxCeilingShare*predicted
}

// AssumedLTHR is false for an implausible max: zones off a lazy day's ceiling would call an easy ride hard.
func AssumedLTHR(m *ObservedMaxHR, birthYear *int) (bpm int, ok bool) {
	if m == nil || !m.plausible(birthYear) {
		return 0, false
	}
	return int(float64(m.Bpm)*assumedLTHRShareOfMax + 0.5), true
}

// EffectiveLTHR prefers the rider's own threshold; assumed marks the stand-in from a plausible max pulse.
func EffectiveLTHR(lthrBpm *int, observedMax *ObservedMaxHR, birthYear *int) (bpm *int, assumed bool) {
	if lthrBpm != nil {
		return lthrBpm, false
	}
	if v, ok := AssumedLTHR(observedMax, birthYear); ok {
		return &v, true
	}
	return nil, false
}
