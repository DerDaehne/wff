package analyze

import (
	"testing"
	"time"
)

var weightGapCases = []struct {
	name        string
	weightKg    *float64
	indoor      bool
	heartRate   *float64
	wantUnlocks string
}{
	{"an entered weight closes the gap", new(70.0), false, new(140.0), ""},
	{"an outdoor rider is asked for the weight for climbing watts", nil, false, nil,
		"Wie viel Kraft du am Berg trittst — in Watt, ohne Leistungsmesser."},
	{"a trainer rider with a pulse is asked for the weight for calories", nil, true, new(140.0),
		"Wie viele Kalorien eine Fahrt gekostet hat."},
	{"a trainer rider without a pulse is not asked for the weight", nil, true, nil, ""},
}

func TestDataGapsAskForTheWeightOnlyWhereItUnlocksSomething(t *testing.T) {
	for _, tc := range weightGapCases {
		t.Run(tc.name, func(t *testing.T) {
			c := openCharacterizationDB(t)
			userID := c.user("rider-a")
			c.exec(`UPDATE users SET weight_kg = $2 WHERE id = $1`, userID, tc.weightKg)
			c.ride(userID, characterizationRide{startedAt: time.Now().UTC().AddDate(0, 0, -5), movingSeconds: 3600,
				avgHeartRate: tc.heartRate, indoor: tc.indoor})

			gaps, err := DataGaps(c.ctx, c.pool, userID, Estimates{})
			if err != nil {
				t.Fatalf("DataGaps: %v", err)
			}
			if got := weightGapUnlocks(gaps); got != tc.wantUnlocks {
				t.Errorf("weight gap unlocks %q, want %q (empty: no weight gap)", got, tc.wantUnlocks)
			}
		})
	}
}

func weightGapUnlocks(gaps []Gap) string {
	for _, g := range gaps {
		if g.Key == GapWeight {
			return g.Unlocks
		}
	}
	return ""
}
