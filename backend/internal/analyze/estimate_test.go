package analyze

import (
	"testing"
	"time"
)

// series stamps values intervalSeconds apart from start; a nil value is a moment without a reading.
func series(start time.Time, intervalSeconds int, values ...*float64) ([]*float64, []time.Time) {
	times := make([]time.Time, len(values))
	for i := range values {
		times[i] = start.Add(time.Duration(i*intervalSeconds) * time.Second)
	}
	return values, times
}

func repeat(v float64, n int) []*float64 {
	out := make([]*float64, n)
	for i := range out {
		f := v
		out[i] = &f
	}
	return out
}

var testStart = time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)

func TestBestWindowAverageFindsTheHardStretch(t *testing.T) {
	// 10 min easy, 20 min hard, 10 min easy — at 1 Hz.
	var vals []*float64
	vals = append(vals, repeat(150, 600)...)
	vals = append(vals, repeat(280, 1200)...)
	vals = append(vals, repeat(150, 600)...)
	values, times := series(testStart, 1, vals...)

	got, ok := bestWindowAverage(values, times, 20*time.Minute)
	if !ok {
		t.Fatal("no 20-minute window found in a 40-minute ride")
	}
	if got < 275 || got > 281 {
		t.Errorf("best 20 min = %.1f W, want ~280", got)
	}
}

func TestBestWindowAverageNeedsTwentyMinutes(t *testing.T) {
	values, times := series(testStart, 1, repeat(300, 900)...)
	if _, ok := bestWindowAverage(values, times, 20*time.Minute); ok {
		t.Error("20-minute estimate produced from a 15-minute ride")
	}
}

// Counting a stop as window time would turn five hard minutes and a long stop into a 20-minute effort.
func TestBestWindowAverageIgnoresStops(t *testing.T) {
	hard := repeat(320, 300) // 5 minutes at 1 Hz
	values := append([]*float64{}, hard...)
	times := make([]time.Time, len(values))
	for i := range values {
		times[i] = testStart.Add(time.Duration(i) * time.Second)
	}
	// Five more minutes from 35:00 on: the rider stood still for 30 minutes in between.
	tail := repeat(320, 300)
	for i, v := range tail {
		values = append(values, v)
		times = append(times, testStart.Add(35*time.Minute+time.Duration(i)*time.Second))
	}

	if _, ok := bestWindowAverage(values, times, 20*time.Minute); ok {
		t.Error("a 30-minute stop was counted as riding time")
	}
}

// 20 minutes is rarely a whole multiple of a device's interval: at 18 s every candidate span fell just short.
func TestBestWindowAverageWithUnevenSampleInterval(t *testing.T) {
	for _, interval := range []int{7, 11, 18, 23} {
		// 40 minutes of riding at a steady 250 W.
		count := (40 * 60) / interval
		values, times := series(testStart, interval, repeat(250, count)...)

		got, ok := bestWindowAverage(values, times, 20*time.Minute)
		if !ok {
			t.Errorf("%ds interval: no 20-minute window in a 40-minute ride", interval)
			continue
		}
		if got < 249 || got > 251 {
			t.Errorf("%ds interval: best 20 min = %.1f W, want ~250", interval, got)
		}
	}
}

func TestBestWindowAverageWeightsBySampleInterval(t *testing.T) {
	// The same effort recorded every 5 s instead of every second must average the same.
	values, times := series(testStart, 5, repeat(240, 300)...) // 25 minutes
	got, ok := bestWindowAverage(values, times, 20*time.Minute)
	if !ok {
		t.Fatal("no window found at a 5-second sampling rate")
	}
	if got < 239 || got > 241 {
		t.Errorf("best 20 min = %.1f W, want 240 regardless of sample rate", got)
	}
}

// A power meter that drops out mid-ride must not average across the gap.
func TestBestWindowAverageHandlesSensorDropout(t *testing.T) {
	var vals []*float64
	vals = append(vals, repeat(200, 600)...) // 10 min with data
	vals = append(vals, make([]*float64, 300)...)
	vals = append(vals, repeat(300, 1500)...) // 25 min with data
	values, times := series(testStart, 1, vals...)

	got, ok := bestWindowAverage(values, times, 20*time.Minute)
	if !ok {
		t.Fatal("no window found despite a 25-minute stretch of real data")
	}
	// Only the second stretch is long enough, undiluted by the gap or the easier riding before it.
	if got < 295 || got > 305 {
		t.Errorf("best 20 min = %.1f W, want ~300 (second stretch only)", got)
	}
}

func TestEstimateDerivation(t *testing.T) {
	// The derivation itself: 95 % of the 20-minute best.
	best20 := 280.0
	if got := int(best20*ftpFromTwentyMin + 0.5); got != 266 {
		t.Errorf("FTP from 280 W = %d, want 266", got)
	}
	bestHR := 175.0
	if got := int(bestHR*lthrFromTwentyMin + 0.5); got != 166 {
		t.Errorf("LTHR from 175 bpm = %d, want 166", got)
	}
}
