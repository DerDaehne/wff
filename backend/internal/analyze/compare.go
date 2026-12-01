package analyze

import (
	"context"
	"sort"

	"github.com/jackc/pgx/v5/pgxpool"
)

// compareWindowDays is the weekly view's block: long enough for a pattern, short enough to be current.
const compareWindowDays = 28

// CompareEntry is a CTL change, never volume: CTL is relative to each rider's own capacity.
type CompareEntry struct {
	DisplayName string `json:"display_name"`
	IsYou       bool   `json:"is_you"`
	// DeltaCTL is nil until the rider has four weeks of TSS history: an absence, not a zero.
	DeltaCTL *float64 `json:"delta_ctl"`
}

// CompareResponse has no entries unless the caller opted in: seeing others requires being seen.
type CompareResponse struct {
	OptedIn bool           `json:"opted_in"`
	Entries []CompareEntry `json:"entries"`
}

func CompareTrainingSuccess(ctx context.Context, pool *pgxpool.Pool, callerID int64) (CompareResponse, error) {
	var callerOptedIn bool
	if err := pool.QueryRow(ctx,
		`SELECT compare_opt_in FROM users WHERE id = $1`, callerID,
	).Scan(&callerOptedIn); err != nil {
		return CompareResponse{}, err
	}
	if !callerOptedIn {
		return CompareResponse{OptedIn: false, Entries: []CompareEntry{}}, nil
	}

	participants, err := compareParticipants(ctx, pool)
	if err != nil {
		return CompareResponse{}, err
	}

	entries := make([]CompareEntry, 0, len(participants))
	for _, p := range participants {
		series, err := TrainingLoad(ctx, pool, p.id)
		if err != nil {
			return CompareResponse{}, err
		}
		entries = append(entries, CompareEntry{
			DisplayName: p.name,
			IsYou:       p.id == callerID,
			DeltaCTL:    ctlDelta(series),
		})
	}
	sortByCTLGain(entries)

	return CompareResponse{OptedIn: true, Entries: entries}, nil
}

type compareParticipant struct {
	id   int64
	name string
}

func compareParticipants(ctx context.Context, pool *pgxpool.Pool) ([]compareParticipant, error) {
	rows, err := pool.Query(ctx, `SELECT id, display_name FROM users WHERE compare_opt_in = true`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var participants []compareParticipant
	for rows.Next() {
		var p compareParticipant
		if err := rows.Scan(&p.id, &p.name); err != nil {
			return nil, err
		}
		participants = append(participants, p)
	}
	return participants, rows.Err()
}

// sortByCTLGain puts the highest gain first and riders without history last: no answer is not a bad one.
func sortByCTLGain(entries []CompareEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].DeltaCTL == nil {
			return false
		}
		if entries[j].DeltaCTL == nil {
			return true
		}
		return *entries[i].DeltaCTL > *entries[j].DeltaCTL
	})
}

// ctlDelta is the CTL change over compareWindowDays, nil until the series spans that window.
func ctlDelta(series []DayLoad) *float64 {
	if len(series) == 0 {
		return nil
	}
	today := series[len(series)-1]
	targetDate := today.Date.AddDate(0, 0, -compareWindowDays)
	if series[0].Date.After(targetDate) {
		return nil
	}

	var before DayLoad
	for _, d := range series {
		if d.Date.After(targetDate) {
			break
		}
		before = d
	}
	delta := today.CTL - before.CTL
	return &delta
}
