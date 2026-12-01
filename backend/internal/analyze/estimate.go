package analyze

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Any hard 20 minutes serve as the classic FTP test: 95 % of their power, and their pulse for LTHR.
const (
	estimateWindow    = 20 * time.Minute
	ftpFromTwentyMin  = 0.95
	lthrFromTwentyMin = 0.95
	// estimateHistoryDays: older rides say more about who the rider was than who they are.
	estimateHistoryDays = 90
)

// Estimate names its ride: an FTP the rider cannot trace back to a ride looks made up.
type Estimate struct {
	// Value is the threshold (95 % applied), not the raw 20-minute average.
	Value      int       `json:"value"`
	Best20Min  int       `json:"best_20min"`
	ActivityID int64     `json:"activity_id"`
	RiddenAt   time.Time `json:"ridden_at"`
}

// Estimates fields are nil when the history supports no estimate, never zero.
type Estimates struct {
	FTPWatts *Estimate `json:"ftp_watts"`
	LTHRBpm  *Estimate `json:"lthr_bpm"`
}

// ponytail: rescans 90 days of samples per call, so edited or deleted rides count at once; cache if slow.
func EstimateThresholds(ctx context.Context, pool *pgxpool.Pool, userID int64) (Estimates, error) {
	rides, err := recentEstimateRides(ctx, pool, userID)
	if err != nil {
		return Estimates{}, err
	}

	var out Estimates
	for _, r := range rides {
		powers, heartRates, times, err := loadEffortSamples(ctx, pool, r.id)
		if err != nil {
			return Estimates{}, err
		}
		out.FTPWatts = betterEstimate(out.FTPWatts, r, powers, times, ftpFromTwentyMin)
		out.LTHRBpm = betterEstimate(out.LTHRBpm, r, heartRates, times, lthrFromTwentyMin)
	}
	return out, nil
}

type estimateRide struct {
	id        int64
	startedAt time.Time
}

// recentEstimateRides are the rider's rides of the last estimateHistoryDays, newest first.
func recentEstimateRides(ctx context.Context, pool *pgxpool.Pool, userID int64) ([]estimateRide, error) {
	rows, err := pool.Query(ctx, `
		SELECT id, started_at FROM activities
		WHERE user_id = $1 AND started_at > now() - make_interval(days => $2)
		ORDER BY started_at DESC`,
		userID, estimateHistoryDays,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rides []estimateRide
	for rows.Next() {
		var r estimateRide
		if err := rows.Scan(&r.id, &r.startedAt); err != nil {
			return nil, err
		}
		rides = append(rides, r)
	}
	return rides, rows.Err()
}

// betterEstimate keeps current unless the ride's best 20 minutes beat it; on a tie the newer ride stays.
func betterEstimate(current *Estimate, r estimateRide, values []*float64, times []time.Time, share float64) *Estimate {
	best, ok := bestWindowAverage(values, times, estimateWindow)
	if !ok {
		return current
	}
	if current != nil && int(best+0.5) <= current.Best20Min {
		return current
	}
	return &Estimate{
		Value:      int(best*share + 0.5),
		Best20Min:  int(best + 0.5),
		ActivityID: r.id,
		RiddenAt:   r.startedAt,
	}
}

func loadEffortSamples(ctx context.Context, pool *pgxpool.Pool, activityID int64) (powers, heartRates []*float64, times []time.Time, err error) {
	rows, err := pool.Query(ctx, `
		SELECT time, power_watts, heart_rate FROM samples
		WHERE activity_id = $1 ORDER BY time`,
		activityID,
	)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var t time.Time
		var p, hr *int
		if err := rows.Scan(&t, &p, &hr); err != nil {
			return nil, nil, nil, err
		}
		times = append(times, t)
		powers = append(powers, intPtrToFloat(p))
		heartRates = append(heartRates, intPtrToFloat(hr))
	}
	return powers, heartRates, times, rows.Err()
}

func intPtrToFloat(v *int) *float64 {
	if v == nil {
		return nil
	}
	f := float64(*v)
	return &f
}

// bestWindowAverage is the best time-weighted average over any span of at least window, at any sample rate.
func bestWindowAverage(values []*float64, times []time.Time, window time.Duration) (float64, bool) {
	if len(values) != len(times) || len(values) < 2 {
		return 0, false
	}
	weighted, elapsed, unbroken := weightedPrefixSums(values, times)
	if !unbroken {
		return bestWindowAverageSplit(values, times, window)
	}
	return bestSpanAverage(weighted, elapsed, window.Seconds())
}

// weightedPrefixSums sums value*seconds and seconds per sample; false if a reading in counted time is missing.
func weightedPrefixSums(values []*float64, times []time.Time) (weighted, elapsed []float64, unbroken bool) {
	n := len(values)
	weighted = make([]float64, n)
	elapsed = make([]float64, n)
	for i := 1; i < n; i++ {
		seconds := times[i].Sub(times[i-1]).Seconds()
		// A gap over a minute is a stop: counted, a traffic light would stretch 5 hard minutes into 20.
		if seconds <= 0 || seconds > 60 {
			seconds = 0
		}
		weighted[i] = weighted[i-1]
		elapsed[i] = elapsed[i-1] + seconds
		if values[i] != nil {
			weighted[i] += *values[i] * seconds
		} else if seconds > 0 {
			// A missing reading breaks the window: averaging over a dropout would overstate the effort.
			return nil, nil, false
		}
	}
	return weighted, elapsed, true
}

// bestSpanAverage is the highest weighted average over any span of at least wantSeconds.
func bestSpanAverage(weighted, elapsed []float64, wantSeconds float64) (float64, bool) {
	best, found := 0.0, false
	start := 0
	for end := 1; end < len(elapsed); end++ {
		// Shrink only while still long enough, or at 18 s steps every span lands just short of 20 minutes.
		for start+1 < end && elapsed[end]-elapsed[start+1] >= wantSeconds {
			start++
		}
		span := elapsed[end] - elapsed[start]
		if span < wantSeconds {
			continue
		}
		if avg := (weighted[end] - weighted[start]) / span; !found || avg > best {
			best, found = avg, true
		}
	}
	return best, found
}

// bestWindowAverageSplit searches each stretch between sensor dropouts on its own.
func bestWindowAverageSplit(values []*float64, times []time.Time, window time.Duration) (float64, bool) {
	best, found := 0.0, false
	start := 0
	for i := 0; i <= len(values); i++ {
		if i < len(values) && values[i] != nil {
			continue
		}
		stretchStart := start
		start = i + 1
		if i-stretchStart < 2 {
			continue
		}
		avg, ok := bestWindowAverage(values[stretchStart:i], times[stretchStart:i], window)
		if ok && (!found || avg > best) {
			best, found = avg, true
		}
	}
	return best, found
}
