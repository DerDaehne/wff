// Package bikes tracks a rider's bikes and chain wear, with odometers summed from the rides on every read.
package bikes

import "time"

// Bike's DistanceKm, ChainDueKm and totals are derived from its rides on every read, never stored.
type Bike struct {
	ID              int64      `json:"id"`
	Name            string     `json:"name"`
	Active          bool       `json:"active"`
	RetiredAt       *time.Time `json:"retired_at"`
	DistanceKm      float64    `json:"distance_km"`
	ChainIntervalKm float64    `json:"chain_interval_km"`
	// ChainDueKm turns negative once overdue, so one signed number renders "in 400 km" and "400 km overdue".
	ChainDueKm float64 `json:"chain_due_km"`
	// Plain cumulative totals, no "faster bike" score, which would mix up bike with route and wind.
	RideCount           int     `json:"ride_count"`
	MovingSeconds       int64   `json:"moving_seconds"`
	ElevationGainMeters float64 `json:"elevation_gain_meters"`
	AvgSpeedKmh         float64 `json:"avg_speed_kmh"`
}

// chainDueKm counts from the odometer at the last chain change, not a date, because wear follows distance.
func chainDueKm(totalKm, intervalKm, replacedAtKm float64) float64 {
	return replacedAtKm + intervalKm - totalKm
}

// avgSpeedKmh is 0, not NaN, without moving time; the frontend shows "–" for unknown and zero alike.
func avgSpeedKmh(distanceKm float64, movingSeconds int64) float64 {
	if movingSeconds <= 0 {
		return 0
	}
	return distanceKm / (float64(movingSeconds) / 3600.0)
}
