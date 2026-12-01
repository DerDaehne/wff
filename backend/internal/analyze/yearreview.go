package analyze

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// YearReview only sums stored figures: a year in review is no place to introduce a new metric.
type YearReview struct {
	Year                int     `json:"year"`
	RideCount           int     `json:"ride_count"`
	DistanceMeters      float64 `json:"distance_meters"`
	ElevationGainMeters float64 `json:"elevation_gain_meters"`
	MovingSeconds       int     `json:"moving_seconds"`
	// IndoorMovingSeconds is the trainer part of MovingSeconds, so the winter isn't hidden.
	IndoorMovingSeconds int `json:"indoor_moving_seconds"`
	// Nil when no ride of the year has the figure, e.g. no TSS without FTP or LTHR.
	HardestRide *RideHighlight `json:"hardest_ride,omitempty"`
	LongestRide *RideHighlight `json:"longest_ride,omitempty"`
}

// RideHighlight.Value is the TSS for the hardest ride, the metres for the longest.
type RideHighlight struct {
	ActivityID int64     `json:"activity_id"`
	StartedAt  time.Time `json:"started_at"`
	Value      float64   `json:"value"`
}

// YearReviewFor returns RideCount 0 and nil highlights for a year without rides, not an error.
func YearReviewFor(ctx context.Context, pool *pgxpool.Pool, userID int64, year int) (YearReview, error) {
	review := YearReview{Year: year}
	start := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(1, 0, 0)

	if err := pool.QueryRow(ctx, `
		SELECT count(*), coalesce(sum(distance_meters), 0), coalesce(sum(elevation_gain_meters), 0),
		       coalesce(sum(moving_seconds), 0), coalesce(sum(moving_seconds) FILTER (WHERE indoor), 0)
		FROM activities
		WHERE user_id = $1 AND started_at >= $2 AND started_at < $3`,
		userID, start, end,
	).Scan(&review.RideCount, &review.DistanceMeters, &review.ElevationGainMeters, &review.MovingSeconds,
		&review.IndoorMovingSeconds); err != nil {
		return YearReview{}, err
	}
	if review.RideCount == 0 {
		return review, nil
	}

	var err error
	review.HardestRide, err = rideHighlight(ctx, pool, userID, start, end, "training_stress_score")
	if err != nil {
		return YearReview{}, err
	}
	review.LongestRide, err = rideHighlight(ctx, pool, userID, start, end, "distance_meters")
	if err != nil {
		return YearReview{}, err
	}
	return review, nil
}

// rideHighlight's column is a fixed internal name, never user input.
func rideHighlight(ctx context.Context, pool *pgxpool.Pool, userID int64, start, end time.Time, column string) (*RideHighlight, error) {
	var h RideHighlight
	err := pool.QueryRow(ctx, `
		SELECT id, started_at, `+column+`
		FROM activities
		WHERE user_id = $1 AND started_at >= $2 AND started_at < $3 AND `+column+` IS NOT NULL
		ORDER BY `+column+` DESC LIMIT 1`,
		userID, start, end,
	).Scan(&h.ActivityID, &h.StartedAt, &h.Value)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &h, nil
}
