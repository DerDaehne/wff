package analyze

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// MilestoneFacts are the rider's own bests before this ride; nil means no earlier value, so no record yet.
type MilestoneFacts struct {
	LongestPriorMeters      *float64
	MostClimbingPriorMeters *float64
}

// PriorBests spans the whole history, not the comparisons' last-30-rides window: records can be old.
func PriorBests(ctx context.Context, pool *pgxpool.Pool, userID int64, beforeStartedAt time.Time) (MilestoneFacts, error) {
	var f MilestoneFacts
	err := pool.QueryRow(ctx, `
		SELECT max(distance_meters), max(elevation_gain_meters)
		FROM activities
		WHERE user_id = $1 AND started_at < $2`,
		userID, beforeStartedAt,
	).Scan(&f.LongestPriorMeters, &f.MostClimbingPriorMeters)
	return f, err
}

// ponytail: distance and climbing records only; VAM or weekly volume would need derived history.
func milestoneStatements(f RideFacts) []Statement {
	var out []Statement
	if s, ok := distanceMilestone(f); ok {
		out = append(out, s)
	}
	if s, ok := climbMilestone(f); ok {
		out = append(out, s)
	}
	return out
}

func distanceMilestone(f RideFacts) (Statement, bool) {
	meters := f.distanceMeters()
	prior := f.Milestones.LongestPriorMeters
	if meters <= 0 || prior == nil || meters <= *prior {
		return Statement{}, false
	}
	return Statement{
		Text: fmt.Sprintf(
			"Das war deine bisher längste Fahrt — %s km mehr als deine bisherige weiteste.",
			decimal((meters-*prior)/1000, 1)),
		Metric: fmt.Sprintf("%s km · bisher %s km", decimal(meters/1000, 1), decimal(*prior/1000, 1)),
		Metrics: []Stat{
			{Value: decimal(meters/1000, 1), Unit: "km", Label: "Neuer Rekord"},
			{Value: decimal(*prior/1000, 1), Unit: "km", Label: "Bisher"},
		},
		Kind: "milestone",
	}, true
}

func climbMilestone(f RideFacts) (Statement, bool) {
	if f.ElevationGainMeters == nil {
		return Statement{}, false
	}
	gain := *f.ElevationGainMeters
	prior := f.Milestones.MostClimbingPriorMeters
	if gain <= 0 || prior == nil || gain <= *prior {
		return Statement{}, false
	}
	return Statement{
		Text: fmt.Sprintf(
			"So viele Höhenmeter wie heute hast du an einem Stück noch nie gesammelt — %d mehr als bisher.",
			int(gain-*prior+0.5)),
		Metric: fmt.Sprintf("%d Höhenmeter · bisher %d", int(gain+0.5), int(*prior+0.5)),
		Metrics: []Stat{
			{Value: fmt.Sprintf("%d", int(gain+0.5)), Unit: "Höhenmeter", Label: "Neuer Rekord"},
			{Value: fmt.Sprintf("%d", int(*prior+0.5)), Unit: "Höhenmeter", Label: "Bisher"},
		},
		Kind: "milestone",
	}, true
}
