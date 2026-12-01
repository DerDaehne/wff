package analyze

import (
	"testing"
	"time"
)

func TestCompareTrainingSuccessOrdersByGainWithRidersWithoutHistoryLast(t *testing.T) {
	c := openCharacterizationDB(t)
	now := time.Now().UTC()
	withoutHistory := c.user("rider-none")
	smallGain := c.user("rider-small")
	bigGain := c.user("rider-big")
	c.exec(`UPDATE users SET compare_opt_in = true WHERE id = ANY($1)`, []int64{withoutHistory, smallGain, bigGain})
	for userID, recentTSS := range map[int64]float64{smallGain: 80, bigGain: 160} {
		c.ride(userID, characterizationRide{startedAt: now.AddDate(0, 0, -35), movingSeconds: 3600, tss: new(60.0)})
		c.ride(userID, characterizationRide{startedAt: now.AddDate(0, 0, -1), movingSeconds: 3600, tss: new(recentTSS)})
	}

	result, err := CompareTrainingSuccess(c.ctx, c.pool, smallGain)
	if err != nil {
		t.Fatalf("CompareTrainingSuccess: %v", err)
	}
	var order []string
	for _, e := range result.Entries {
		order = append(order, e.DisplayName)
		if e.IsYou != (e.DisplayName == "rider-small") || (e.DeltaCTL == nil) != (e.DisplayName == "rider-none") {
			t.Errorf("entry %+v: IsYou only for rider-small, no delta only for rider-none", e)
		}
	}
	if !result.OptedIn || len(order) != 3 || order[0] != "rider-big" || order[1] != "rider-small" || order[2] != "rider-none" {
		t.Errorf("opted in %v, order %v, want true and [rider-big rider-small rider-none]", result.OptedIn, order)
	}
}
