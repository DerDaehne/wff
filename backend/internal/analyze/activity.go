package analyze

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Activity stores the load: from power if the ride has any (no FTP: NULL on purpose), else from the pulse.
func Activity(ctx context.Context, pool *pgxpool.Pool, activityID int64) error {
	var userID int64
	var movingSeconds int
	if err := pool.QueryRow(ctx,
		`SELECT user_id, moving_seconds FROM activities WHERE id = $1`, activityID,
	).Scan(&userID, &movingSeconds); err != nil {
		return err
	}

	var ftpWatts, lthrBpm, birthYear *int
	if err := pool.QueryRow(ctx,
		`SELECT ftp_watts, lthr_bpm, birth_year FROM users WHERE id = $1`, userID,
	).Scan(&ftpWatts, &lthrBpm, &birthYear); err != nil {
		return err
	}

	powerWatts, err := loadSampleFloats(ctx, pool, activityID, "power_watts")
	if err != nil {
		return err
	}

	if len(powerWatts) > 0 {
		return storePowerLoad(ctx, pool, activityID, powerWatts, movingSeconds, ftpWatts)
	}
	return storeHeartRateLoad(ctx, pool, activityID, userID, lthrBpm, birthYear)
}

// storePowerLoad writes the ride's power curve and, with an FTP, its NP, IF and TSS.
func storePowerLoad(ctx context.Context, pool *pgxpool.Pool, activityID int64, powerWatts []float64, movingSeconds int, ftpWatts *int) error {
	// Before the FTP check: the curve is raw output, and FTP estimates are derived from it.
	if err := ComputePowerCurve(ctx, pool, activityID); err != nil {
		return err
	}

	if ftpWatts == nil {
		return nil
	}
	metrics := ComputePowerMetrics(powerWatts, movingSeconds, *ftpWatts)
	if metrics == nil {
		return nil
	}
	_, err := pool.Exec(ctx, `
		UPDATE activities SET
			normalized_power_watts = $2,
			intensity_factor = $3,
			training_stress_score = $4
		WHERE id = $1`,
		activityID, metrics.NormalizedPowerWatts, metrics.IntensityFactor, metrics.TSS,
	)
	return err
}

// storeHeartRateLoad writes IF and TSS from the pulse trace, on the rider's own or an assumed threshold.
func storeHeartRateLoad(ctx context.Context, pool *pgxpool.Pool, activityID, userID int64, lthrBpm, birthYear *int) error {
	// ponytail: assumed loads see a new max pulse only at start or profile save; else recompute on upload.
	observedMax, err := ObservedMax(ctx, pool, userID)
	if err != nil {
		return err
	}
	// The zones' threshold, so a trainer ride counts towards fitness before the rider entered one.
	lthr, assumed := EffectiveLTHR(lthrBpm, observedMax, birthYear)
	if lthr == nil {
		// Without a threshold to assume, an earlier assumed load would have nothing behind it.
		_, err := pool.Exec(ctx, `
			UPDATE activities SET intensity_factor = NULL, training_stress_score = NULL, tss_assumed = false
			WHERE id = $1 AND tss_assumed`, activityID)
		return err
	}
	trace, err := loadHeartRateTrace(ctx, pool, activityID)
	if err != nil {
		return err
	}
	if len(trace) == 0 {
		return nil
	}

	hrMetrics := ComputeHRMetrics(trace, *lthr)
	if hrMetrics == nil {
		return nil
	}
	_, err = pool.Exec(ctx, `
		UPDATE activities SET
			intensity_factor = $2,
			training_stress_score = $3,
			tss_assumed = $4
		WHERE id = $1`,
		activityID, hrMetrics.IntensityFactor, hrMetrics.TSS, assumed,
	)
	return err
}

// loadHeartRateTrace pairs readings with the gap since the previous one; stops and the first are dropped.
func loadHeartRateTrace(ctx context.Context, pool *pgxpool.Pool, activityID int64) ([]HRPoint, error) {
	rows, err := pool.Query(ctx, `
		SELECT heart_rate, extract(epoch FROM time - lag(time) OVER (ORDER BY time))
		FROM samples
		WHERE activity_id = $1 AND heart_rate IS NOT NULL
		ORDER BY time`,
		activityID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var trace []HRPoint
	for rows.Next() {
		var bpm int
		var gap *float64
		if err := rows.Scan(&bpm, &gap); err != nil {
			return nil, err
		}
		if gap == nil || *gap <= 0 || *gap > MaxSampleGapSeconds {
			continue
		}
		trace = append(trace, HRPoint{Bpm: float64(bpm), Seconds: *gap})
	}
	return trace, rows.Err()
}

// RecomputeHeartRateLoad rescores every heart-rate ride, so a formula change leaves no step in fitness.
func RecomputeHeartRateLoad(ctx context.Context, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, `
		SELECT id FROM activities
		WHERE normalized_power_watts IS NULL AND avg_heart_rate IS NOT NULL`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	return rescoreHeartRateRides(ctx, pool, ids)
}

// rescoreHeartRateRides skips a ride deleted since it was listed: nothing is left to rescore.
func rescoreHeartRateRides(ctx context.Context, pool *pgxpool.Pool, ids []int64) error {
	// ponytail: rescans every heart-rate ride on each start; add a marker column if boot time shows.
	for _, id := range ids {
		err := Activity(ctx, pool, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("activity %d: %w", id, err)
		}
	}
	return nil
}

// loadSampleFloats reads one non-null sample column by time; column is a fixed name, never user input.
func loadSampleFloats(ctx context.Context, pool *pgxpool.Pool, activityID int64, column string) ([]float64, error) {
	rows, err := pool.Query(ctx,
		`SELECT `+column+` FROM samples WHERE activity_id = $1 AND `+column+` IS NOT NULL ORDER BY time`,
		activityID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var values []float64
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		values = append(values, float64(v))
	}
	return values, rows.Err()
}
