package analyze

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Week is a calendar week of riding: one tailwind ride says nothing about progress, a week's average does.
type Week struct {
	Start          time.Time `json:"start"`
	Rides          int       `json:"rides"`
	DistanceMeters float64   `json:"distance_meters"`
	MovingSeconds  int       `json:"moving_seconds"`
	// IndoorMovingSeconds is the trainer part of MovingSeconds: training time, but no km and no speed.
	IndoorMovingSeconds int     `json:"indoor_moving_seconds"`
	ElevationGainMeters float64 `json:"elevation_gain_meters"`
	// TSS is the week's load, what a trainer week is measured by besides its time.
	TSS float64 `json:"tss"`
	// AvgSpeedKmh: outdoor km over outdoor time, not a ride mean; nil without outdoor time, as 0 reads as standing.
	AvgSpeedKmh *float64 `json:"avg_speed_kmh"`
	// indoorMeters is the trainer part of DistanceMeters: a virtual ride has km, but none ridden outside.
	indoorMeters float64
}

// outdoorSeconds is the only time speed is measured over.
func (w Week) outdoorSeconds() int { return w.MovingSeconds - w.IndoorMovingSeconds }

// outdoorMeters is the only distance speed is measured over.
func (w Week) outdoorMeters() float64 { return w.DistanceMeters - w.indoorMeters }

type Progress struct {
	Weeks      []Week      `json:"weeks"`
	Statements []Statement `json:"statements"`
	// Endurance has its own series: it deliberately ignores most rides.
	Endurance EnduranceTrend   `json:"endurance"`
	Zones     ZoneDistribution `json:"zones"`
	// LifetimeDistanceMeters covers every ride ever, not just progressWeeks.
	LifetimeDistanceMeters float64 `json:"lifetime_distance_meters"`
	// MostlyIndoor: most of the last four weeks' riding was indoors, so the view opens on time, not speed.
	MostlyIndoor bool `json:"mostly_indoor"`
	// CurrentStreakWeeks counts back from the latest week with a ride, capped at progressWeeks by the query.
	CurrentStreakWeeks int `json:"current_streak_weeks"`
}

const (
	// progressWeeks: a season shows a direction before the chart turns into a hairline.
	progressWeeks = 16
	// trendBlockWeeks: fewer would be noise, more would react too slowly to matter.
	trendBlockWeeks = 4
)

func WeeklyProgress(ctx context.Context, pool *pgxpool.Pool, userID int64) (Progress, error) {
	weeks, err := loadProgressWeeks(ctx, pool, userID)
	if err != nil {
		return Progress{}, err
	}
	progress := Progress{Weeks: weeks}
	progress.CurrentStreakWeeks = currentStreakWeeks(progress.Weeks, time.Now())
	progress.MostlyIndoor = mostlyIndoor(progress.Weeks, time.Now())

	if err := pool.QueryRow(ctx,
		`SELECT coalesce(sum(distance_meters), 0) FROM activities WHERE user_id = $1`,
		userID,
	).Scan(&progress.LifetimeDistanceMeters); err != nil {
		return Progress{}, err
	}

	progress.Statements = progressStatements(progress.Weeks)

	progress.Endurance, err = WeeklyEnduranceTrend(ctx, pool, userID)
	if err != nil {
		return Progress{}, err
	}
	progress.Zones, err = recentZonesOnEffectiveThreshold(ctx, pool, userID)
	if err != nil {
		return Progress{}, err
	}
	return progress, nil
}

// loadProgressWeeks sums the rides of the last progressWeeks per calendar week, oldest first.
func loadProgressWeeks(ctx context.Context, pool *pgxpool.Pool, userID int64) ([]Week, error) {
	rows, err := pool.Query(ctx, `
		SELECT date_trunc('week', started_at)::date AS week_start,
		       count(*),
		       coalesce(sum(distance_meters), 0),
		       coalesce(sum(distance_meters) FILTER (WHERE indoor), 0),
		       coalesce(sum(moving_seconds), 0),
		       coalesce(sum(moving_seconds) FILTER (WHERE indoor), 0),
		       coalesce(sum(elevation_gain_meters), 0),
		       coalesce(sum(training_stress_score), 0)
		FROM activities
		WHERE user_id = $1 AND started_at > now() - make_interval(weeks => $2)
		GROUP BY week_start
		ORDER BY week_start`,
		userID, progressWeeks,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var weeks []Week
	for rows.Next() {
		var w Week
		if err := rows.Scan(&w.Start, &w.Rides, &w.DistanceMeters, &w.indoorMeters, &w.MovingSeconds,
			&w.IndoorMovingSeconds, &w.ElevationGainMeters, &w.TSS); err != nil {
			return nil, err
		}
		if s := w.outdoorSeconds(); s > 0 {
			speed := w.outdoorMeters() / float64(s) * 3.6
			w.AvgSpeedKmh = &speed
		}
		weeks = append(weeks, w)
	}
	return weeks, rows.Err()
}

// recentZonesOnEffectiveThreshold judges the recent weeks' zones on the rider's own or assumed threshold.
func recentZonesOnEffectiveThreshold(ctx context.Context, pool *pgxpool.Pool, userID int64) (ZoneDistribution, error) {
	var lthrBpm *int
	var birthYear *int
	if err := pool.QueryRow(ctx, `SELECT lthr_bpm, birth_year FROM users WHERE id = $1`, userID).
		Scan(&lthrBpm, &birthYear); err != nil {
		return ZoneDistribution{}, err
	}
	observedMax, err := ObservedMax(ctx, pool, userID)
	if err != nil {
		return ZoneDistribution{}, err
	}
	effectiveLthr, assumed := EffectiveLTHR(lthrBpm, observedMax, birthYear)
	return RecentZones(ctx, pool, userID, effectiveLthr, assumed)
}

// mondayOfWeek is t's Monday, 00:00 UTC, the same day as date_trunc('week') in the database.
func mondayOfWeek(t time.Time) time.Time {
	t = t.UTC()
	daysSinceMonday := (int(t.Weekday()) + 6) % 7 // Sunday=0 in Go, ISO wants Monday=0
	d := t.AddDate(0, 0, -daysSinceMonday)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
}

// currentStreakWeeks counts weeks, not days, for hobby riders; it holds through the week after the last ride.
func currentStreakWeeks(weeks []Week, now time.Time) int {
	if len(weeks) == 0 {
		return 0
	}
	last := weeks[len(weeks)-1].Start
	if gap := mondayOfWeek(now).Sub(last); gap < 0 || gap > 7*24*time.Hour {
		return 0
	}
	streak := 1
	// Weeks without a ride are absent, so a gap shows as a jump of more than 7 days.
	for i := len(weeks) - 1; i > 0; i-- {
		if weeks[i].Start.Sub(weeks[i-1].Start) != 7*24*time.Hour {
			break
		}
		streak++
	}
	return streak
}

func progressStatements(weeks []Week) []Statement {
	if len(weeks) < trendBlockWeeks*2 {
		return []Statement{{
			Kind: "hint_history",
			Text: fmt.Sprintf(
				"Für einen Vergleich über die Zeit brauchst du mindestens %d Wochen mit Fahrten, "+
					"bisher sind es %d. Das kommt von allein — fahr einfach weiter.",
				trendBlockWeeks*2, len(weeks)),
		}}
	}

	recent := weeks[len(weeks)-trendBlockWeeks:]
	earlier := weeks[len(weeks)-trendBlockWeeks*2 : len(weeks)-trendBlockWeeks]

	var out []Statement
	for _, trend := range []func(recent, earlier []Week) (Statement, bool){
		trainerWinterStatement, speedTrendStatement, distanceTrendStatement,
	} {
		if s, ok := trend(recent, earlier); ok {
			out = append(out, s)
		}
	}

	if len(out) == 0 {
		out = append(out, Statement{
			Text: "Umfang und Tempo bewegen sich seit Wochen im selben Rahmen. Für einen Sprung nach " +
				"oben braucht es entweder mehr Kilometer oder härtere Einheiten.",
			Kind: "trend",
		})
	}
	return out
}

// isTrainerWinter: more than half of the block's riding time was on a trainer.
func isTrainerWinter(recent []Week) bool {
	return blockIndoorHours(recent)*2 > blockHours(recent)
}

// trainerWinterStatement compares time, not km: on a trainer the training is in the hours.
func trainerWinterStatement(recent, earlier []Week) (Statement, bool) {
	recentHours, earlierHours := blockHours(recent), blockHours(earlier)
	if !isTrainerWinter(recent) || earlierHours <= 0 {
		return Statement{}, false
	}
	lead := "Du trainierst gerade vor allem drinnen"
	switch ratio := recentHours / earlierHours; {
	case ratio >= 1.15:
		lead += " — und mehr als vor zwei Monaten. Genau so bleibt die Form über den Winter."
	case ratio <= 0.85:
		lead += ", insgesamt etwas weniger als vor zwei Monaten. Auch kürzere Einheiten auf " +
			"dem Trainer halten die Form, wenn sie regelmäßig sind."
	default:
		lead += ", etwa so viel wie vor zwei Monaten."
	}
	return Statement{
		Text: lead + " Drinnen zählen Zeit und Puls, nicht Kilometer.",
		Metric: fmt.Sprintf("%s h in 4 Wochen · davor %s h, davon drinnen %s h",
			decimal(recentHours, 1), decimal(earlierHours, 1), decimal(blockIndoorHours(recent), 1)),
		Metrics: []Stat{
			{Value: decimal(recentHours, 1), Unit: "h", Label: "Letzte 4 Wochen"},
			{Value: decimal(earlierHours, 1), Unit: "h", Label: "Davor"},
		},
		Kind: "trend",
	}, true
}

// speedTrendStatement uses outdoor speed only, see blockSpeed: it is the number riders actually feel.
func speedTrendStatement(recent, earlier []Week) (Statement, bool) {
	recentSpeed, earlierSpeed := blockSpeed(recent), blockSpeed(earlier)
	if recentSpeed <= 0 || earlierSpeed <= 0 {
		return Statement{}, false
	}
	delta := recentSpeed - earlierSpeed
	text := ""
	switch {
	case delta >= 0.5:
		text = fmt.Sprintf(
			"Du fährst inzwischen im Schnitt %s km/h schneller als vor zwei Monaten.",
			decimal(delta, 1))
	case delta <= -0.5:
		text = fmt.Sprintf(
			"Dein Schnitt liegt aktuell %s km/h unter dem von vor zwei Monaten.",
			decimal(-delta, 1))
	default:
		text = "Dein Tempo ist über die letzten Wochen etwa gleich geblieben."
	}
	// Not politeness: without it a run of tailwind or a flatter route would sell as fitness.
	text += " Tempo hängt allerdings auch an Wind, Steigung und Strecke — über mehrere Wochen " +
		"gemittelt ist es ein guter Hinweis, aber kein Beweis."
	return Statement{
		Text:   text,
		Metric: fmt.Sprintf("⌀ %s km/h zuletzt · %s km/h davor", decimal(recentSpeed, 1), decimal(earlierSpeed, 1)),
		Metrics: []Stat{
			{Value: decimal(recentSpeed, 1), Unit: "km/h", Label: "Zuletzt"},
			{Value: decimal(earlierSpeed, 1), Unit: "km/h", Label: "Davor"},
		},
		Kind: "trend",
	}, true
}

func distanceTrendStatement(recent, earlier []Week) (Statement, bool) {
	recentKm, earlierKm := blockDistanceKm(recent), blockDistanceKm(earlier)
	if earlierKm <= 0 || isTrainerWinter(recent) {
		return Statement{}, false
	}
	recentHours, earlierHours := blockHours(recent), blockHours(earlier)
	var text string
	switch ratio := recentKm / earlierKm; {
	case ratio >= 1.15:
		text = "Du fährst deutlich mehr Kilometer als vor zwei Monaten — genau so wächst " +
			"Ausdauer."
	// Fewer km count as less riding only if the time fell too: km lost to the trainer are not training lost.
	case ratio <= 0.85 && earlierHours > 0 && recentHours/earlierHours <= 0.85:
		text = "Du bist zuletzt weniger unterwegs gewesen als davor. Kein Drama — aber wenn du " +
			"aufbauen willst, ist regelmäßiges Fahren der wirksamste Hebel."
	default:
		return Statement{}, false
	}
	return Statement{
		Text:   text,
		Metric: fmt.Sprintf("%d km in 4 Wochen · davor %d km", int(recentKm+0.5), int(earlierKm+0.5)),
		Metrics: []Stat{
			{Value: fmt.Sprintf("%d", int(recentKm+0.5)), Unit: "km", Label: "Letzte 4 Wochen"},
			{Value: fmt.Sprintf("%d", int(earlierKm+0.5)), Unit: "km", Label: "Davor"},
		},
		Kind: "trend",
	}, true
}

// blockSpeed counts outdoor time only, or every winter would slow down; zero without an outdoor ride.
func blockSpeed(weeks []Week) float64 {
	var meters float64
	var seconds int
	for _, w := range weeks {
		meters += w.outdoorMeters()
		seconds += w.outdoorSeconds()
	}
	if seconds == 0 {
		return 0
	}
	return meters / float64(seconds) * 3.6
}

func blockHours(weeks []Week) float64 {
	var seconds int
	for _, w := range weeks {
		seconds += w.MovingSeconds
	}
	return float64(seconds) / 3600
}

func blockIndoorHours(weeks []Week) float64 {
	var seconds int
	for _, w := range weeks {
		seconds += w.IndoorMovingSeconds
	}
	return float64(seconds) / 3600
}

// mostlyIndoor: over half the riding time of the last four calendar weeks, this one included, was indoors.
func mostlyIndoor(weeks []Week, now time.Time) bool {
	from := mondayOfWeek(now).AddDate(0, 0, -7*(trendBlockWeeks-1))
	var all, indoor int
	for _, w := range weeks {
		if !w.Start.Before(from) {
			all += w.MovingSeconds
			indoor += w.IndoorMovingSeconds
		}
	}
	return all > 0 && indoor*2 > all
}

func blockDistanceKm(weeks []Week) float64 {
	var meters float64
	for _, w := range weeks {
		meters += w.DistanceMeters
	}
	return meters / 1000
}
