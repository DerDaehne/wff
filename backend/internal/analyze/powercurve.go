package analyze

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// powerCurveDurations are the few windows riders and coaches compare; 20 min feeds the FTP estimate.
var powerCurveDurations = []int{5, 30, 60, 300, 600, 1200, 3600}

// ComputePowerCurve stores the best average per duration the ride covers, FTP or not; no power, no rows.
func ComputePowerCurve(ctx context.Context, pool *pgxpool.Pool, activityID int64) error {
	powers, _, times, err := loadEffortSamples(ctx, pool, activityID)
	if err != nil {
		return err
	}

	hasPower := false
	for _, p := range powers {
		if p != nil {
			hasPower = true
			break
		}
	}
	if !hasPower {
		return nil
	}

	for _, duration := range powerCurveDurations {
		best, ok := bestWindowAverage(powers, times, time.Duration(duration)*time.Second)
		if !ok {
			continue
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO power_curve_points (activity_id, duration_seconds, watts)
			VALUES ($1, $2, $3)
			ON CONFLICT (activity_id, duration_seconds) DO UPDATE SET watts = EXCLUDED.watts`,
			activityID, duration, int(best+0.5),
		); err != nil {
			return err
		}
	}
	return nil
}

// DefaultPowerCurveDuration is 20 minutes, the window the FTP estimate reads.
const DefaultPowerCurveDuration = 1200

// ValidPowerCurveDuration: any other duration has no rows, so the handler falls back instead of querying.
func ValidPowerCurveDuration(seconds int) bool {
	for _, d := range powerCurveDurations {
		if d == seconds {
			return true
		}
	}
	return false
}

type PowerCurveHistory struct {
	ActivityID int64     `json:"activity_id"`
	StartedAt  time.Time `json:"started_at"`
	Watts      int       `json:"watts"`
}

// PowerCurveOverTime is each ride's own figure, oldest first, not a best-ever ratchet that hides a decline.
func PowerCurveOverTime(ctx context.Context, pool *pgxpool.Pool, userID int64, durationSeconds int) ([]PowerCurveHistory, error) {
	rows, err := pool.Query(ctx, `
		SELECT a.id, a.started_at, p.watts
		FROM power_curve_points p
		JOIN activities a ON a.id = p.activity_id
		WHERE a.user_id = $1 AND p.duration_seconds = $2
		ORDER BY a.started_at`,
		userID, durationSeconds,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []PowerCurveHistory{}
	for rows.Next() {
		var h PowerCurveHistory
		if err := rows.Scan(&h.ActivityID, &h.StartedAt, &h.Watts); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
