package analyze

import (
	"math"
	"testing"
	"time"
)

// A virtual ride is indoor yet has km; speed is measured over the time outside, so those km stay out of it.
func TestWeeklySpeedLeavesOutTheKmRiddenIndoors(t *testing.T) {
	c := openCharacterizationDB(t)
	rider := c.user("Rider Virtual")
	lastWednesdayNoon := mondayOfWeek(time.Now()).AddDate(0, 0, -5).Add(12 * time.Hour)
	c.ride(rider, characterizationRide{startedAt: lastWednesdayNoon, movingSeconds: 3600, distanceMeters: new(30000.0)})
	c.ride(rider, characterizationRide{startedAt: lastWednesdayNoon.Add(3 * time.Hour), movingSeconds: 3600,
		distanceMeters: new(30000.0), indoor: true})

	progress, err := WeeklyProgress(c.ctx, c.pool, rider)
	if err != nil {
		t.Fatalf("WeeklyProgress: %v", err)
	}
	if len(progress.Weeks) != 1 {
		t.Fatalf("weeks = %+v, want the one week holding both rides", progress.Weeks)
	}
	week := progress.Weeks[0]
	if week.DistanceMeters != 60000 {
		t.Errorf("distance = %v m, want 60000: the week's distance still counts every km", week.DistanceMeters)
	}
	if week.AvgSpeedKmh == nil {
		t.Fatalf("avg speed = nil, want 30 km/h: the week has an hour outside")
	}
	if math.Abs(*week.AvgSpeedKmh-30) > 1e-9 {
		t.Errorf("avg speed = %v km/h, want 30: 30 km outside in one hour", *week.AvgSpeedKmh)
	}
}

func TestBlockSpeedLeavesOutTheKmRiddenIndoors(t *testing.T) {
	block := []Week{{DistanceMeters: 60_000, indoorMeters: 30_000, MovingSeconds: 7200, IndoorMovingSeconds: 3600}}
	if got := blockSpeed(block); math.Abs(got-30) > 1e-9 {
		t.Errorf("blockSpeed = %v km/h, want 30: 30 km outside in one hour", got)
	}
}
