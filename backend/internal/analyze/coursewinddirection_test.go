package analyze

import (
	"testing"
	"time"
)

// courseSamplesEastward are n positions about 100 m apart heading east, 20 s each.
func courseSamplesEastward(n int, from time.Time) []CourseSample {
	samples := make([]CourseSample, n)
	for i := range samples {
		samples[i] = CourseSample{Time: from.Add(time.Duration(i*20) * time.Second),
			Lat: new(50.0), Lon: new(8.0 + 0.0014*float64(i))}
	}
	return samples
}

func TestCourseWithAWindOfUnknownDirectionReportsNoWind(t *testing.T) {
	from := time.Date(2026, 5, 10, 9, 0, 0, 0, time.UTC)
	stats := Course(courseSamplesEastward(10, from), []WindBucket{{Hour: from, SpeedMps: new(5.0)}})

	if stats.DistanceMeters < 800 {
		t.Fatalf("distance %.0f m, want about 900 m of riding", stats.DistanceMeters)
	}
	if stats.HasWind || stats.HeadwindShare != 0 || stats.TailwindShare != 0 || stats.MeanWindSpeedMps != 0 {
		t.Errorf("has wind %v, head %.2f, tail %.2f, mean %.1f m/s; want no wind without a direction",
			stats.HasWind, stats.HeadwindShare, stats.TailwindShare, stats.MeanWindSpeedMps)
	}
}
