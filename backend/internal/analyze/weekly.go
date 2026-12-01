package analyze

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Week is one calendar week of riding, aggregated. Weeks rather than
// individual rides because a single ride says nothing about progress: one
// tailwind evening beats a good week of training on average speed. Over a
// week the conditions average out enough for a direction to show.
type Week struct {
	Start          time.Time `json:"start"`
	Rides          int       `json:"rides"`
	DistanceMeters float64   `json:"distance_meters"`
	MovingSeconds  int       `json:"moving_seconds"`
	// IndoorMovingSeconds is the part of MovingSeconds ridden on a trainer
	// (#1956): training time, but no km and no speed.
	IndoorMovingSeconds int     `json:"indoor_moving_seconds"`
	ElevationGainMeters float64 `json:"elevation_gain_meters"`
	// TSS is the week's training load (#1958), the figure a trainer week is
	// measured by besides its time.
	TSS float64 `json:"tss"`
	// AvgSpeedKmh is distance over the time ridden outside for the whole week,
	// not the mean of the rides' averages — a 10 km spin would otherwise weigh
	// as much as a 100 km tour. Nil for a week without a ride outside: a
	// trainer week has no speed, and 0 would read as standing still (#1956).
	AvgSpeedKmh *float64 `json:"avg_speed_kmh"`
}

// outdoorSeconds is the week's time ridden outside, the only time speed is
// measured over.
func (w Week) outdoorSeconds() int { return w.MovingSeconds - w.IndoorMovingSeconds }

// Progress is the weekly history plus what it means, in the same shape the
// rest of the app uses (#618).
type Progress struct {
	Weeks      []Week      `json:"weeks"`
	Statements []Statement `json:"statements"`
	// Endurance is the same question one level deeper: not "how much did I
	// ride" but "does my heart do less work for it" (#619). Its own series,
	// because it deliberately ignores most rides.
	Endurance EnduranceTrend `json:"endurance"`
	// Zones is how the recent weeks were spread across the effort bands
	// (#621) — the one place where a distribution says more than any average.
	Zones ZoneDistribution `json:"zones"`
	// LifetimeDistanceMeters is every ride ever uploaded, not bounded by
	// progressWeeks — the dashboard's "auf einen Blick" figure (#655).
	LifetimeDistanceMeters float64 `json:"lifetime_distance_meters"`
	// MostlyIndoor: most of the last four weeks' riding time was on a trainer
	// (#1958). The weekly view then opens on time rather than speed.
	MostlyIndoor bool `json:"mostly_indoor"`
	// CurrentStreakWeeks counts consecutive calendar weeks with at least one
	// ride, back from the most recent week that has one. A week with no ride
	// yet (including the current, still-open one) simply isn't in Weeks —
	// see currentStreakWeeks for how a gap ends the streak. Capped at
	// progressWeeks by the query window; a longer streak just reports 16.
	CurrentStreakWeeks int `json:"current_streak_weeks"`
}

const (
	// progressWeeks is how much history to return. A season's worth is enough
	// to see a direction without the chart turning into a hairline.
	progressWeeks = 16
	// trendBlockWeeks compares the last four weeks against the four before
	// them. Fewer would be noise; more would react too slowly to matter.
	trendBlockWeeks = 4
)

// WeeklyProgress aggregates the rider's last weeks and derives the plain
// statements that go with them.
//
// The weeks come from the database (date_trunc does the calendar work), the
// wording from here — same split as everywhere else in this package.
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
		if err := rows.Scan(&w.Start, &w.Rides, &w.DistanceMeters, &w.MovingSeconds,
			&w.IndoorMovingSeconds, &w.ElevationGainMeters, &w.TSS); err != nil {
			return nil, err
		}
		if s := w.outdoorSeconds(); s > 0 {
			speed := w.DistanceMeters / float64(s) * 3.6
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

// mondayOfWeek is the ISO week start (Monday, 00:00 UTC) containing t —
// matching the database's own `date_trunc('week', started_at)`, so a week
// computed here and one computed there always agree on where a week begins.
func mondayOfWeek(t time.Time) time.Time {
	t = t.UTC()
	daysSinceMonday := (int(t.Weekday()) + 6) % 7 // Sunday=0 in Go, ISO wants Monday=0
	d := t.AddDate(0, 0, -daysSinceMonday)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
}

// currentStreakWeeks counts consecutive calendar weeks with at least one
// ride, walking backward from the most recent week present. Weeks are only
// in the slice at all when they had a ride (the query's GROUP BY drops
// empty ones) — so a gap shows up as a jump bigger than 7 days between
// neighbouring entries, not as a zero-ride row to skip over.
//
// Deliberately "consecutive weeks", not days: a streak defined per day fits
// someone training daily, not the 3-5 h/week hobbyist WFF is built for
// (#600) — one ride most weeks is already the realistic, motivating pattern
// to reward.
//
// now decides whether the streak found in the data is still open. Without
// this, a rider whose last ride was 2 months ago (but still inside the
// progressWeeks window) kept seeing their old streak forever — the data was
// real, but "current" never got checked against the calendar. A streak
// survives through the week it was set in and the one right after (so it
// doesn't vanish the instant a new week starts before today's ride), and
// ends once a full week has passed with nothing logged.
func currentStreakWeeks(weeks []Week, now time.Time) int {
	if len(weeks) == 0 {
		return 0
	}
	last := weeks[len(weeks)-1].Start
	if gap := mondayOfWeek(now).Sub(last); gap < 0 || gap > 7*24*time.Hour {
		return 0
	}
	streak := 1
	for i := len(weeks) - 1; i > 0; i-- {
		if weeks[i].Start.Sub(weeks[i-1].Start) != 7*24*time.Hour {
			break
		}
		streak++
	}
	return streak
}

// progressStatements says which way things are going, in words.
//
// Split out from the query so it can be tested without a database — the
// thresholds and the honesty rules are the part worth pinning down.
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

// Weeks mostly on the trainer (#1958): the training is in the time, not
// in km, so the time is what gets compared, and the km say nothing about
// how much was trained.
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

// Speed (first, outside a trainer winter): it is the number riders actually
// feel, and the reason this view exists at all. Outside only, see blockSpeed.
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
	// The caveat is not optional politeness: without it the app would sell
	// a run of tailwind or a flatter route as fitness.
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
	// Fewer km are less riding only if the time went down too: km lost to
	// the trainer are not training lost (#1956).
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

// blockSpeed is distance over the time ridden outside: minutes on a trainer
// went no km, and counting them would slow every winter down (#1956). Zero
// when the block has no ride outside.
func blockSpeed(weeks []Week) float64 {
	var meters float64
	var seconds int
	for _, w := range weeks {
		meters += w.DistanceMeters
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

// mostlyIndoor: more than half of the riding time in the last four calendar
// weeks (this one included) was on a trainer.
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
