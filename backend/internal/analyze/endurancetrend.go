package analyze

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ComparableRide comes from the activities row: a weekly trend needs no per-second samples.
type ComparableRide struct {
	Start               time.Time
	MovingSeconds       int
	DistanceMeters      float64
	ElevationGainMeters float64
	AvgHeartRate        float64
	AvgPower            *float64
	NormalizedPower     *float64
	IntensityFactor     *float64
}

// EnduranceWeek is one week's output per 100 heartbeats, in the trend's Unit.
type EnduranceWeek struct {
	Start time.Time `json:"start"`
	Rides int       `json:"rides"`
	Value float64   `json:"value"`
}

// EnduranceTrend carries its Unit: power and speed series differ in scale and must never share an axis.
type EnduranceTrend struct {
	Weeks      []EnduranceWeek `json:"weeks"`
	FromPower  bool            `json:"from_power"`
	Unit       string          `json:"unit"`
	Statements []Statement     `json:"statements"`
}

const (
	// comparableBand: half to twice the rider's median, as a normal ride is 45 min for one, 3 h for another.
	comparableBand = 2.0
	// enduranceBlockDays matches the weekly view's four-week blocks.
	enduranceBlockDays = 28
	// enduranceMinRidesPerBlock: with fewer, a single good day decides the verdict.
	enduranceMinRidesPerBlock = 3
	// enduranceMeaningfulPct: rides vary a percent or two on their own; less than this is noise.
	enduranceMeaningfulPct = 3.0
	// beatsReference gives the ratio per 100 beats: the same trend, as a number a person can picture.
	beatsReference = 100
)

func WeeklyEnduranceTrend(ctx context.Context, pool *pgxpool.Pool, userID int64) (EnduranceTrend, error) {
	rows, err := pool.Query(ctx, `
		SELECT started_at, moving_seconds, coalesce(distance_meters, 0),
		       coalesce(elevation_gain_meters, 0), coalesce(avg_heart_rate, 0),
		       avg_power_watts, normalized_power_watts, intensity_factor
		FROM activities
		WHERE user_id = $1 AND started_at > now() - make_interval(weeks => $2)
		ORDER BY started_at`,
		userID, progressWeeks,
	)
	if err != nil {
		return EnduranceTrend{}, err
	}
	defer rows.Close()

	var rides []ComparableRide
	for rows.Next() {
		var r ComparableRide
		if err := rows.Scan(&r.Start, &r.MovingSeconds, &r.DistanceMeters, &r.ElevationGainMeters,
			&r.AvgHeartRate, &r.AvgPower, &r.NormalizedPower, &r.IntensityFactor); err != nil {
			return EnduranceTrend{}, err
		}
		rides = append(rides, r)
	}
	if err := rows.Err(); err != nil {
		return EnduranceTrend{}, err
	}

	return EnduranceTrendOf(rides, time.Now()), nil
}

// EnduranceTrendOf compares like rides only: shorter, flatter or tailwind rides raise efficiency anyway.
func EnduranceTrendOf(rides []ComparableRide, now time.Time) EnduranceTrend {
	steady := filterSteadyAerobic(rides)

	// One source per series, or fitting a power meter shows as a step: the majority wins, the rest drop.
	withPower := 0
	for _, r := range steady {
		if r.NormalizedPower != nil || r.AvgPower != nil {
			withPower++
		}
	}
	fromPower := withPower*2 >= len(steady) && withPower > 0

	var sameSource []ComparableRide
	for _, r := range steady {
		if hasPower(r) == fromPower {
			sameSource = append(sameSource, r)
		}
	}

	comparable := filterComparableShape(sameSource, fromPower)

	trend := EnduranceTrend{FromPower: fromPower, Unit: "km/h je 100 Schläge"}
	if fromPower {
		trend.Unit = "Watt je 100 Schläge"
	}
	trend.Weeks = weeklyEfficiency(comparable, fromPower)
	trend.Statements = enduranceStatements(comparable, fromPower, now)
	return trend
}

func hasPower(r ComparableRide) bool {
	return r.NormalizedPower != nil || r.AvgPower != nil
}

// filterSteadyAerobic applies efficiency.go's single-ride rules: long enough, below threshold, steady.
func filterSteadyAerobic(rides []ComparableRide) []ComparableRide {
	var out []ComparableRide
	for _, r := range rides {
		if r.AvgHeartRate <= 0 || r.MovingSeconds < efficiencyMinSeconds {
			continue
		}
		if r.IntensityFactor != nil && *r.IntensityFactor > aerobicMaxIF(hasPower(r)) {
			continue
		}
		if r.NormalizedPower != nil && r.AvgPower != nil && *r.AvgPower > 0 &&
			*r.NormalizedPower / *r.AvgPower > efficiencyMaxVariability {
			continue
		}
		if efficiencyOf(r, hasPower(r)) <= 0 {
			continue
		}
		out = append(out, r)
	}
	return out
}

// filterComparableShape: pulse drifts over hours, so duration always counts; climbing only without power.
func filterComparableShape(rides []ComparableRide, fromPower bool) []ComparableRide {
	if len(rides) == 0 {
		return nil
	}

	durations := make([]float64, 0, len(rides))
	climbRates := make([]float64, 0, len(rides))
	for _, r := range rides {
		durations = append(durations, float64(r.MovingSeconds))
		climbRates = append(climbRates, climbRateOf(r))
	}
	medianDuration := medianOf(durations)
	medianClimb := medianOf(climbRates)

	var out []ComparableRide
	for _, r := range rides {
		if !withinBand(float64(r.MovingSeconds), medianDuration) {
			continue
		}
		// A flat median makes every climb twice as hilly, so this needs some climbing to compare to.
		if !fromPower && medianClimb > 1 && !withinBand(climbRateOf(r), medianClimb) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// climbRateOf is metres climbed per kilometre.
func climbRateOf(r ComparableRide) float64 {
	if r.DistanceMeters <= 0 {
		return 0
	}
	return r.ElevationGainMeters / (r.DistanceMeters / 1000)
}

func withinBand(value, median float64) bool {
	if median <= 0 {
		return true
	}
	return value >= median/comparableBand && value <= median*comparableBand
}

// efficiencyOf is output per 100 heartbeats: km/h with speed, watts with power.
func efficiencyOf(r ComparableRide, fromPower bool) float64 {
	if r.AvgHeartRate <= 0 {
		return 0
	}
	var output float64
	if fromPower {
		switch {
		case r.NormalizedPower != nil:
			output = *r.NormalizedPower
		case r.AvgPower != nil:
			output = *r.AvgPower
		}
	} else if r.MovingSeconds > 0 {
		output = r.DistanceMeters / float64(r.MovingSeconds) * 3.6
	}
	if output <= 0 {
		return 0
	}
	return output / r.AvgHeartRate * beatsReference
}

// weeklyEfficiency weights by riding time: a two-hour ride says more about endurance than a half-hour one.
func weeklyEfficiency(rides []ComparableRide, fromPower bool) []EnduranceWeek {
	type bucket struct {
		valueSum, secondsSum float64
		rides                int
	}
	buckets := map[time.Time]*bucket{}
	for _, r := range rides {
		start := weekStart(r.Start)
		b := buckets[start]
		if b == nil {
			b = &bucket{}
			buckets[start] = b
		}
		seconds := float64(r.MovingSeconds)
		b.valueSum += efficiencyOf(r, fromPower) * seconds
		b.secondsSum += seconds
		b.rides++
	}

	out := make([]EnduranceWeek, 0, len(buckets))
	for start, b := range buckets {
		if b.secondsSum == 0 {
			continue
		}
		out = append(out, EnduranceWeek{Start: start, Rides: b.rides, Value: b.valueSum / b.secondsSum})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out
}

// weekStart is Monday, like date_trunc('week') in the weekly view, so both charts break on the same days.
func weekStart(t time.Time) time.Time {
	t = t.UTC()
	offset := (int(t.Weekday()) + 6) % 7 // Monday = 0
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -offset)
}

// enduranceStatements compares the last four weeks with the four before, or says why it can't.
func enduranceStatements(rides []ComparableRide, fromPower bool, now time.Time) []Statement {
	recent, earlier := enduranceBlocks(rides, now)
	if len(recent) < enduranceMinRidesPerBlock || len(earlier) < enduranceMinRidesPerBlock {
		return []Statement{{
			Kind: "hint_history",
			Text: fmt.Sprintf(
				"Für einen Ausdauer-Vergleich zählen nur Fahrten, die untereinander vergleichbar sind: "+
					"ruhig gefahren, mindestens eine halbe Stunde, mit Puls aufgezeichnet und von "+
					"ähnlicher Länge. Davon liegen aus den letzten vier Wochen %d vor und aus den vier "+
					"davor %d — nötig sind je %d. Mehr ruhige Grundlagenfahrten in ähnlichem Umfang "+
					"füllen das von allein.",
				len(recent), len(earlier), enduranceMinRidesPerBlock),
		}}
	}

	recentValue := timeWeightedEfficiency(recent, fromPower)
	earlierValue := timeWeightedEfficiency(earlier, fromPower)
	if recentValue <= 0 || earlierValue <= 0 {
		return nil
	}

	unit := "km/h"
	if fromPower {
		unit = "W"
	}
	return []Statement{{
		Text: enduranceChangeText(recentValue, earlierValue, fromPower),
		Metric: fmt.Sprintf("%s %s je 100 Schläge · davor %s · %d vergleichbare Fahrten",
			decimal(recentValue, 1), unit, decimal(earlierValue, 1), len(recent)+len(earlier)),
		Metrics: []Stat{
			{Value: decimal(recentValue, 1), Unit: unit + "/100 Schläge", Label: "Jetzt"},
			{Value: decimal(earlierValue, 1), Unit: unit + "/100 Schläge", Label: "Davor"},
		},
		// Not "trend": whether the aerobic base grows is another question than the weekly figures beside it.
		Kind: "endurance_trend",
	}}
}

// enduranceBlocks splits the rides into the last enduranceBlockDays and the same span before them.
func enduranceBlocks(rides []ComparableRide, now time.Time) (recent, earlier []ComparableRide) {
	recentFrom := now.AddDate(0, 0, -enduranceBlockDays)
	earlierFrom := now.AddDate(0, 0, -enduranceBlockDays*2)
	for _, r := range rides {
		switch {
		case r.Start.After(recentFrom):
			recent = append(recent, r)
		case r.Start.After(earlierFrom):
			earlier = append(earlier, r)
		}
	}
	return recent, earlier
}

func enduranceChangeText(recentValue, earlierValue float64, fromPower bool) string {
	changePct := (recentValue - earlierValue) / earlierValue * 100
	output := "Tempo"
	if fromPower {
		output = "Leistung"
	}
	switch {
	case changePct >= enduranceMeaningfulPct:
		return fmt.Sprintf(
			"Dein Herz leistet für dasselbe %s weniger Arbeit als vor zwei Monaten — bei gleichem Puls "+
				"kommen jetzt rund %s %% mehr heraus. Das ist genau das, was Grundlagentraining bewirkt, "+
				"und es zeigt sich nur an vergleichbaren Fahrten.",
			output, decimal(changePct, 0))
	case changePct <= -enduranceMeaningfulPct:
		return fmt.Sprintf(
			"Bei gleichem Puls kommt zurzeit rund %s %% weniger %s heraus als vor zwei Monaten. Das "+
				"passiert nach einer Pause, in einer harten Trainingsphase oder wenn du müde fährst — "+
				"und es geht mit ruhigen, regelmäßigen Fahrten wieder zurück.",
			decimal(-changePct, 0), output)
	default:
		return fmt.Sprintf(
			"Dein Verhältnis von %s zu Puls ist seit zwei Monaten praktisch unverändert. Für einen "+
				"Sprung braucht es entweder mehr ruhige Kilometer oder gezielt härtere Einheiten.",
			output)
	}
}

func timeWeightedEfficiency(rides []ComparableRide, fromPower bool) float64 {
	var valueSum, secondsSum float64
	for _, r := range rides {
		seconds := float64(r.MovingSeconds)
		valueSum += efficiencyOf(r, fromPower) * seconds
		secondsSum += seconds
	}
	if secondsSum == 0 {
		return 0
	}
	return valueSum / secondsSum
}
