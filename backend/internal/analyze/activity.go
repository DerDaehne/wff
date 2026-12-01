package analyze

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Activity computes and persists TSS (and NP/IF where the power path
// applies) for one activity, writing into the existing
// activities.normalized_power_watts/intensity_factor/training_stress_score
// columns (from #547). Power is authoritative whenever it's present: the HR
// fallback only ever runs for a ride with zero power samples, never as a
// "better safe than sorry" double-check, and never to paper over a missing
// FTP (that stays NULL on purpose — see arch-wff-analyze) — a rider with a
// power meter but no FTP configured should fix that, not silently get a
// worse HR-based number instead.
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
	// Independent of FTP: a power curve is raw sustained output, and
	// #594 means to estimate FTP FROM it — it can't itself wait on one
	// already being configured (#592).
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
	// The same threshold the zones use (#1955): the rider's own, else the
	// stand-in from the hardest plausible pulse, so a ride on a trainer counts
	// towards fitness before anyone entered a threshold. Assumed marks it, and
	// the pages say "geschätzt".
	// ponytail: an assumed load follows a new hardest pulse only at the next
	// start (RecomputeHeartRateLoad) or profile save; recompute the rider's
	// assumed rides on upload if that gap ever shows.
	observedMax, err := ObservedMax(ctx, pool, userID)
	if err != nil {
		return err
	}
	lthr, assumed := EffectiveLTHR(lthrBpm, observedMax, birthYear)
	if lthr == nil {
		// No threshold any more to assume one from: an earlier assumed load
		// would be a number nothing stands behind.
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

// loadHeartRateTrace reads the pulse readings with the stretch of time each one
// stands for — the gap to the previous sample, with stops dropped. The first
// reading of a ride covers nothing, because n samples describe n-1 intervals.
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

// RecomputeHeartRateLoad rewrites the training load of every ride that was
// scored from heart rate. It exists because the formula behind those numbers
// changed (#622): leaving old rides on the old one would put an invisible step
// in the fitness curve at the day of the upgrade, which reads as a training
// event that never happened. Power-based rides are left alone — their formula
// is unchanged, and recomputing them would be work for an identical result.
//
// ponytail: runs on every start and rescans the samples of every HR ride. One
// aggregate query per ride, a few hundred rides for a rider with years of
// history. Add a marker column if boot time ever becomes noticeable.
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

	for _, id := range ids {
		if err := Activity(ctx, pool, id); err != nil {
			return fmt.Errorf("activity %d: %w", id, err)
		}
	}
	return nil
}

// loadSampleFloats reads a single non-null numeric column from samples,
// ordered by time. column is always a fixed internal string (power_watts or
// heart_rate), never user input.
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
