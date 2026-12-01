package analyze_test

import (
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/analyze"
)

func TestTrainingLoadSumsMultipleRidesPerDay(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	userID := insertTestRider(t, ctx, pool, "load-rider", testRider{})

	// The rider's first ride day, so it is series[0] however many rest days follow up to today.
	day := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	insertTestRide(t, ctx, pool, userID, testRide{start: day.Add(7 * time.Hour), movingSeconds: 3600, tss: new(40.0)})
	insertTestRide(t, ctx, pool, userID, testRide{start: day.Add(18 * time.Hour), movingSeconds: 3600, tss: new(60.0)})

	series, err := analyze.TrainingLoad(ctx, pool, userID)
	if err != nil {
		t.Fatalf("TrainingLoad: %v", err)
	}
	if len(series) == 0 {
		t.Fatal("TrainingLoad returned an empty series")
	}
	if !series[0].Date.Equal(day) {
		t.Fatalf("series[0].Date = %v, want %v (the first ride day)", series[0].Date, day)
	}
	if series[0].TSS != 100 {
		t.Fatalf("series[0].TSS = %v, want 100 (40+60 summed)", series[0].TSS)
	}
}
