package analyze

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestYearReviewSumsOnlyItsYearAndPicksItsHighlights(t *testing.T) {
	ctx, pool := openTestDatabase(t)
	userID := insertTestRider(t, ctx, pool, "year-review-rider", testRider{})

	longestID := insertRideIn2026(t, ctx, pool, userID, 3, 150_000, 500, 80)
	hardestID := insertRideIn2026(t, ctx, pool, userID, 7, 50_000, 200, 250)
	insertRideIn2026(t, ctx, pool, userID, 1, 30_000, 100, 50)
	// A ride the year before must not leak into 2026's sums.
	insertTestRide(t, ctx, pool, userID, testRide{
		start:          time.Date(2025, 6, 15, 10, 0, 0, 0, time.UTC),
		movingSeconds:  3600,
		distanceMeters: new(999999.0),
	})

	review, err := YearReviewFor(ctx, pool, userID, 2026)
	if err != nil {
		t.Fatalf("YearReviewFor: %v", err)
	}
	checkYearReview2026(t, review, longestID, hardestID)

	empty, err := YearReviewFor(ctx, pool, userID, 2020)
	if err != nil {
		t.Fatalf("YearReviewFor empty year: %v", err)
	}
	if empty.RideCount != 0 || empty.HardestRide != nil || empty.LongestRide != nil {
		t.Errorf("empty year = %+v, want zero rides and no highlights", empty)
	}
}

// checkYearReview2026 checks the sums and highlights of the three 2026 rides insertRideIn2026 stored.
func checkYearReview2026(t *testing.T, review YearReview, longestID, hardestID int64) {
	t.Helper()
	if review.RideCount != 3 {
		t.Errorf("RideCount = %d, want 3 (the 2025 ride must not be counted)", review.RideCount)
	}
	wantDistance := 150_000.0 + 50_000.0 + 30_000.0
	if review.DistanceMeters != wantDistance {
		t.Errorf("DistanceMeters = %v, want %v", review.DistanceMeters, wantDistance)
	}
	wantGain := 500.0 + 200.0 + 100.0
	if review.ElevationGainMeters != wantGain {
		t.Errorf("ElevationGainMeters = %v, want %v", review.ElevationGainMeters, wantGain)
	}

	if review.LongestRide == nil || review.LongestRide.ActivityID != longestID {
		t.Errorf("LongestRide = %+v, want activity %d", review.LongestRide, longestID)
	}
	if review.HardestRide == nil || review.HardestRide.ActivityID != hardestID {
		t.Errorf("HardestRide = %+v, want activity %d", review.HardestRide, hardestID)
	}
}

// insertRideIn2026 stores an hour's ride on the 15th of month with the given distance, climbing and load.
func insertRideIn2026(t *testing.T, ctx context.Context, pool *pgxpool.Pool, userID int64, month int, distance, gain, tss float64) int64 {
	t.Helper()
	return insertTestRide(t, ctx, pool, userID, testRide{
		start:               time.Date(2026, time.Month(month), 15, 10, 0, 0, 0, time.UTC),
		movingSeconds:       3600,
		distanceMeters:      &distance,
		elevationGainMeters: &gain,
		tss:                 &tss,
	})
}
