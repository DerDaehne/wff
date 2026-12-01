package analyze

import (
	"testing"
	"time"
)

// Neither a power ride without moving time nor a pulse trace of zeros yields a load: the stored one stays.
func TestActivityLeavesTheLoadAloneWhenNothingCanBeComputed(t *testing.T) {
	c := openCharacterizationDB(t)
	userID := c.user("rider-a")
	c.exec(`UPDATE users SET ftp_watts = 250, lthr_bpm = 165 WHERE id = $1`, userID)
	start := time.Now().UTC().AddDate(0, 0, -1)
	powerRide := c.ride(userID, characterizationRide{startedAt: start, movingSeconds: 0})
	c.samples(powerRide, start, 1, characterizationSamples{count: 600, power: new(200)})
	pulseRide := c.ride(userID, characterizationRide{startedAt: start.Add(time.Hour), movingSeconds: 3600})
	c.samples(pulseRide, start.Add(time.Hour), 1, characterizationSamples{count: 600, heartRate: new(0)})

	for _, id := range []int64{powerRide, pulseRide} {
		c.exec(`UPDATE activities SET intensity_factor = 0.5, training_stress_score = 50 WHERE id = $1`, id)
		if err := Activity(c.ctx, c.pool, id); err != nil {
			t.Fatalf("Activity(%d): %v", id, err)
		}
		var np, ifactor, tss *float64
		if err := c.pool.QueryRow(c.ctx, `SELECT normalized_power_watts, intensity_factor, training_stress_score
			FROM activities WHERE id = $1`, id).Scan(&np, &ifactor, &tss); err != nil {
			t.Fatalf("read load: %v", err)
		}
		if np != nil || ifactor == nil || *ifactor != 0.5 || tss == nil || *tss != 50 {
			t.Errorf("ride %d: NP %v, IF %v, TSS %v; want NP NULL and the stored 0.5 / 50 kept", id, np, ifactor, tss)
		}
	}
}
